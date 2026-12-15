// Package onebot 实现 OneBot 11 反向 WebSocket 接入。
//
// 协议端（LLOneBot / Lagrange.OneBot 等）作客户端连入本服务。
//
// 能力红线（写死在代码里，是本项目安全模型的一部分）：
//   - 只收群消息：私聊事件一律忽略，代码里不存在任何私聊应答能力；
//   - 只向唯一目标群发送：SendGroupText 强制校验 Server.OnlyGroup；
//   - OneBot 动作白名单：只允许 send_group_msg / get_group_info / get_group_list，
//     私聊、加好友、踢人、禁言等动作在 Call 层直接拒绝。
package onebot

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/watsonagenda/groupsentinel/internal/model"
)

// Segment 是 OneBot 11 消息段。
type Segment struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

// Event 只解析本服务用得到的字段。
type Event struct {
	PostType    string          `json:"post_type"`
	MessageType string          `json:"message_type"`
	Message     json.RawMessage `json:"message"`
	RawMessage  string          `json:"raw_message"`
	UserID      json.Number     `json:"user_id"`
	GroupID     json.Number     `json:"group_id"`
	SelfID      json.Number     `json:"self_id"`
	Time        int64           `json:"time"`
	Sender      struct {
		UserID   json.Number `json:"user_id"`
		Nickname string      `json:"nickname"`
		Card     string      `json:"card"`
		Role     string      `json:"role"`
	} `json:"sender"`
}

var cqCode = regexp.MustCompile(`\[CQ:[^\]]*\]`)

// mentionedSelf 判断消息是否 @ 了机器人账号。
func mentionedSelf(ev Event) bool {
	var segs []Segment
	if err := json.Unmarshal(ev.Message, &segs); err != nil {
		return false
	}
	self := ev.SelfID.String()
	if self == "" {
		return false
	}
	for _, seg := range segs {
		if seg.Type != "at" {
			continue
		}
		switch q := seg.Data["qq"].(type) {
		case string:
			if q == self {
				return true
			}
		case float64:
			if strconv.FormatInt(int64(q), 10) == self {
				return true
			}
		}
	}
	return false
}

// ExtractText 把 OneBot 消息转为可读文本，供测试与日志复用。
func ExtractText(ev Event) string {
	var segs []Segment
	if err := json.Unmarshal(ev.Message, &segs); err == nil && len(segs) > 0 {
		parts := make([]string, 0, len(segs))
		for _, seg := range segs {
			switch seg.Type {
			case "text":
				if t, ok := seg.Data["text"].(string); ok {
					parts = append(parts, t)
				}
			case "image":
				parts = append(parts, "[图片]")
			case "json", "xml", "app", "card":
				parts = append(parts, "[卡片]")
			case "face":
				parts = append(parts, "[表情]")
			case "at":
				parts = append(parts, "@")
			case "forward":
				parts = append(parts, "[合并转发]")
			case "video":
				parts = append(parts, "[视频]")
			case "file":
				parts = append(parts, "[文件]")
			case "record":
				parts = append(parts, "[语音]")
			default:
				if seg.Type != "" {
					parts = append(parts, "["+seg.Type+"]")
				}
			}
		}
		if t := strings.TrimSpace(strings.Join(parts, "")); t != "" {
			return t
		}
	}
	var asText string
	if err := json.Unmarshal(ev.Message, &asText); err == nil && asText != "" {
		return strings.TrimSpace(asText)
	}
	return strings.TrimSpace(cqCode.ReplaceAllString(ev.RawMessage, " "))
}

type Server struct {
	Token string
	// Master 只用于识别"谁有权在目标群里发命令"（发送者 QQ 号），不是私聊通道。
	Master string
	// OnlyGroup 是唯一允许外发的目标群号；SendGroupText 会强制校验。
	OnlyGroup string
	// GuardTemplateOnlyGroup 在目标群仍是模板占位符时阻止一切外发。
	// webui 首配模式允许模板配置启动，必须在这里保持强制演练。
	GuardTemplateOnlyGroup bool
	Log       func(string, ...any)

	Messages chan model.Message
	Commands chan string

	// echo 机制的待响应表：Call 发带 echo 的请求，读循环按 echo 投递回执。
	pendMu  sync.Mutex
	pending map[string]chan json.RawMessage
	echoSeq atomic.Int64
	dropped atomic.Int64
	groupMu sync.Mutex
	groups  map[string]string

	mu      sync.Mutex
	conn    *websocket.Conn
	srv     *http.Server
	writeMu sync.Mutex
}

func New(token, master string) *Server {
	return &Server{
		Token:    token,
		Master:   master,
		Messages: make(chan model.Message, 256),
		Commands: make(chan string, 32),
		pending:  make(map[string]chan json.RawMessage),
		groups:   make(map[string]string),
		Log:      func(string, ...any) {},
	}
}

func (s *Server) ListenAndServe(host string, port int) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handle)
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	s.Log("OneBot 11 反向 WS 监听 ws://%s", addr)
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	s.mu.Lock()
	s.srv = srv
	s.mu.Unlock()
	err := srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown 关闭协议端连接与监听（优雅退出用）。
// WebSocket 是 hijacked 连接，http.Server.Shutdown 管不到，必须先显式关闭。
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	conn, srv := s.conn, s.srv
	s.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	if srv != nil {
		return srv.Shutdown(ctx)
	}
	return nil
}

// Connected 报告协议端当前是否在线。
func (s *Server) Connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn != nil
}

// authorized 用常量时间比较校验协议端 token。
// 空 token 拒绝一切连接：非回环监听时 config.Validate 已强制要求配置 token。
func (s *Server) authorized(r *http.Request) bool {
	if s.Token == "" {
		return false
	}
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	h = strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	return subtle.ConstantTimeCompare([]byte(h), []byte(s.Token)) == 1
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		http.Error(w, "bad token", http.StatusUnauthorized)
		return
	}
	up := websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin:     func(*http.Request) bool { return true },
	}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.conn = conn
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.conn == conn {
			s.conn = nil
		}
		s.mu.Unlock()
		_ = conn.Close()
	}()
	s.Log("协议端已连接：%s", r.RemoteAddr)
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		s.onFrame(data)
	}
}

func (s *Server) onFrame(data []byte) {
	// 带 echo 的帧是 API 回执，走 pending 表
	var head struct {
		Echo string `json:"echo"`
	}
	if err := json.Unmarshal(data, &head); err == nil && head.Echo != "" {
		s.pendMu.Lock()
		ch, ok := s.pending[head.Echo]
		s.pendMu.Unlock()
		if ok {
			select {
			case ch <- data:
			default:
			}
		}
		return
	}
	var ev Event
	if err := json.Unmarshal(data, &ev); err != nil || ev.PostType != "message" {
		return
	}
	text := ExtractText(ev)
	if text == "" {
		return
	}
	switch ev.MessageType {
	case "group":
		if ev.SelfID.String() != "" && ev.UserID.String() == ev.SelfID.String() {
			return // 自己的回声
		}
		sender := ev.Sender.Card
		if sender == "" {
			sender = ev.Sender.Nickname
		}
		select {
		case s.Messages <- model.Message{
			Source:     "qq",
			GroupID:    ev.GroupID.String(),
			SenderID:   ev.UserID.String(),
			SenderName: sender,
			Text:       text,
			AtMe:       mentionedSelf(ev),
			TS:         ev.Time,
			Uid: model.UID("qq", ev.GroupID.String(), ev.UserID.String(), ev.Time, text),
		}:
		default:
			s.dropped.Add(1)
			s.Log("消息队列已满，丢弃一条（%s）", ev.GroupID.String())
		}
		// 命令入口只有这一处：目标群内、主号本人发送的文本。
		// 命令回复同样只发回这个群——群哨没有任何私聊出口。
		if s.Master != "" && s.OnlyGroup != "" &&
			ev.GroupID.String() == s.OnlyGroup && ev.UserID.String() == s.Master {
			select {
			case s.Commands <- text:
			default:
			}
		}
	case "private":
		// 能力红线：私聊事件一律丢弃，不解析、不回复。
		return
	}
}

// allowedActions 是 OneBot 动作白名单：本项目只用到这三个。
// 私聊、加好友、踢人、禁言、撤回等动作在 Call 层直接拒绝——代码里没有出口。
var allowedActions = map[string]bool{
	"send_group_msg": true,
	"get_group_info": true,
	"get_group_list": true,
}

// Call 通过同一条连接调用 OneBot API 并等待回执（带超时）。
func (s *Server) Call(ctx context.Context, action string, params map[string]any, timeout time.Duration) (json.RawMessage, error) {
	if !allowedActions[action] {
		return nil, fmt.Errorf("动作 %q 不在能力白名单内（本项目只允许接收群消息并转发到唯一目标群）", action)
	}
	conn := s.connLocked()
	if conn == nil {
		return nil, errors.New("协议端未连接")
	}
	echo := fmt.Sprintf("gs-%d", s.echoSeq.Add(1))
	ch := make(chan json.RawMessage, 1)
	s.pendMu.Lock()
	s.pending[echo] = ch
	s.pendMu.Unlock()
	defer func() {
		s.pendMu.Lock()
		delete(s.pending, echo)
		s.pendMu.Unlock()
	}()

	payload := map[string]any{"action": action, "params": params, "echo": echo}
	s.writeMu.Lock()
	// 写超时防止对端卡住时永久阻塞；写失败说明连接已不可信（可能只写了半帧，
	// 或对端长时间不读导致超时），主动断开让协议端走重连流程——否则通道会
	// “表面在线、外发全哑”，且后续每次外发都悄悄失败。
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	err := conn.WriteJSON(payload)
	_ = conn.SetWriteDeadline(time.Time{})
	s.writeMu.Unlock()
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("发送 %s 失败: %w", action, err)
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case raw := <-ch:
		return raw, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, fmt.Errorf("等待 %s 回执超时", action)
	}
}

// GroupName 查询并缓存群名称；失败时返回空串（调用方按群号显示）。
func (s *Server) GroupName(ctx context.Context, groupID string) string {
	s.groupMu.Lock()
	name, ok := s.groups[groupID]
	s.groupMu.Unlock()
	if ok {
		return name
	}
	if groupID == "" {
		return ""
	}
	params := map[string]any{}
	if gid, err := strconv.ParseInt(groupID, 10, 64); err == nil {
		params["group_id"] = gid
	} else {
		params["group_id"] = groupID
	}
	raw, err := s.Call(ctx, "get_group_info", params, 3*time.Second)
	if err != nil {
		return ""
	}
	var resp struct {
		Status string `json:"status"`
		Retcode int64  `json:"retcode"`
		Data    struct {
			GroupName string `json:"group_name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || resp.Data.GroupName == "" {
		return ""
	}
	s.groupMu.Lock()
	s.groups[groupID] = resp.Data.GroupName
	s.groupMu.Unlock()
	return resp.Data.GroupName
}

// Dropped 返回因队列满被丢弃的消息数（供 状态 命令暴露）。
func (s *Server) Dropped() int64 {
	return s.dropped.Load()
}

// GroupRef 是群列表里的一项。
type GroupRef struct {
	ID   string
	Name string
}

// GroupList 拉取登录账号所在的群列表，供 onboarding 时选群号。
func (s *Server) GroupList(ctx context.Context) ([]GroupRef, error) {
	raw, err := s.Call(ctx, "get_group_list", map[string]any{}, 5*time.Second)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Status string `json:"status"`
		Data   []struct {
			GroupID   json.Number `json:"group_id"`
			GroupName string      `json:"group_name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	out := make([]GroupRef, 0, len(resp.Data))
	for _, g := range resp.Data {
		out = append(out, GroupRef{ID: g.GroupID.String(), Name: g.GroupName})
	}
	return out, nil
}

// SendGroupText 向唯一目标群发送文本（fire-and-forget，不等 echo）。
// 单目的地硬约束：目标不是 OnlyGroup 时直接拒绝，防止任何代码路径把消息发到别的群。
func (s *Server) SendGroupText(ctx context.Context, group, text string) error {
	if s.GuardTemplateOnlyGroup {
		return fmt.Errorf("模板目标群强制演练：拒绝发送到群 %q", group)
	}
	if s.OnlyGroup == "" || group != s.OnlyGroup {
		return fmt.Errorf("拒绝发送到群 %q：只允许发送到唯一目标群 %q", group, s.OnlyGroup)
	}
	conn := s.connLocked()
	if conn == nil {
		return errors.New("协议端未连接")
	}
	gid, err := strconv.ParseInt(group, 10, 64)
	if err != nil {
		gid = 0 // 非数字群号按字符串透传
	}
	params := map[string]any{"message": []map[string]any{{"type": "text", "data": map[string]string{"text": text}}}}
	if gid != 0 {
		params["group_id"] = gid
	} else {
		params["group_id"] = group
	}
	payload := map[string]any{"action": "send_group_msg", "params": params}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return conn.WriteJSON(payload)
}

func (s *Server) connLocked() *websocket.Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn
}


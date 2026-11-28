// Package onebot 实现 OneBot 11 反向 WebSocket 接入。
//
// 协议端（LLOneBot / Lagrange.OneBot 等）作客户端连入本服务；本模块只做三件事：
// 收群消息、收主号私聊命令、向指定群转发。没有任何好友/群管理接口暴露。
package onebot

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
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
	Token  string
	Master string
	Log    func(string, ...any)

	Messages chan model.Message
	Commands chan string

	mu      sync.Mutex
	conn    *websocket.Conn
	writeMu sync.Mutex
}

func New(token, master string) *Server {
	return &Server{
		Token:    token,
		Master:   master,
		Messages: make(chan model.Message, 256),
		Commands: make(chan string, 32),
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
	return srv.ListenAndServe()
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	if s.Token != "" && !strings.Contains(r.Header.Get("Authorization"), s.Token) {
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
			TS:         ev.Time,
		}:
		default:
			s.Log("消息队列已满，丢弃一条（%s）", ev.GroupID.String())
		}
	case "private":
		if ev.UserID.String() == s.Master {
			select {
			case s.Commands <- text:
			default:
			}
		}
	}
}

// SendGroupText 向指定群发送文本（fire-and-forget，不等 echo）。
func (s *Server) SendGroupText(ctx context.Context, group, text string) error {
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

// SendPrivateText 向主号回送命令结果。
func (s *Server) SendPrivateText(ctx context.Context, user, text string) error {
	conn := s.connLocked()
	if conn == nil {
		return errors.New("协议端未连接")
	}
	uid, err := strconv.ParseInt(user, 10, 64)
	if err != nil {
		uid = 0
	}
	params := map[string]any{"message": []map[string]any{{"type": "text", "data": map[string]string{"text": text}}}}
	if uid != 0 {
		params["user_id"] = uid
	} else {
		params["user_id"] = user
	}
	payload := map[string]any{"action": "send_private_msg", "params": params}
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

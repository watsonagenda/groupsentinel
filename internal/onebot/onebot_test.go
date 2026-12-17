package onebot

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func waitUntilConnected(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s.Connected() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("客户端已连接，但服务端尚未登记连接")
}

func TestExtractText(t *testing.T) {
	cases := []struct {
		name string
		ev   Event
		want string
	}{
		{
			"消息段",
			Event{Message: json.RawMessage(`[{"type":"text","data":{"text":"你好"}},{"type":"image","data":{}},{"type":"at","data":{"qq":"1"}}]`)},
			"你好[图片]@",
		},
		{
			"未知段占位",
			Event{Message: json.RawMessage(`[{"type":"file","data":{"file":"x"}},{"type":"mface","data":{}}]`)},
			"[文件][mface]",
		},
		{
			"纯文本",
			Event{Message: json.RawMessage(`"直接文本"`)},
			"直接文本",
		},
		{
			"CQ码回退",
			Event{Message: json.RawMessage("null"), RawMessage: "[CQ:image,file=x] 图"},
			"图",
		},
	}
	for _, c := range cases {
		if got := ExtractText(c.ev); got != c.want {
			t.Errorf("%s: 得到 %q，期望 %q", c.name, got, c.want)
		}
	}
}

// TestServerRoundTrip 起一个真实服务，用真实 WS 客户端验证：
// 群消息 -> Messages 通道、主号私聊 -> Commands 通道、服务端 -> 客户端发送、
// self_id 回声过滤、非主号私聊忽略。
func TestServerRoundTrip(t *testing.T) {
	s := New("tok", "999")
	s.OnlyGroup = "777" // 单目的地：本测试中唯一允许外发的群
	s.Log = func(string, ...any) {}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	go func() { _ = s.ListenAndServe("127.0.0.1", port) }()

	url := fmt.Sprintf("ws://127.0.0.1:%d/", port)
	header := http.Header{"Authorization": []string{"Bearer tok"}}
	var conn *websocket.Conn
	for i := 0; i < 100; i++ {
		c, _, dialErr := websocket.DefaultDialer.Dial(url, header)
		if dialErr == nil {
			conn = c
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if conn == nil {
		t.Fatal("连不上反向 WS 服务")
	}
	defer conn.Close()

	write := func(payload string) {
		t.Helper()
		if err := conn.WriteMessage(websocket.TextMessage, []byte(payload)); err != nil {
			t.Fatalf("发送失败：%v", err)
		}
	}

	write(`{"post_type":"message","message_type":"group","self_id":1,"group_id":123,` +
		`"user_id":456,"time":1700000000,` +
		`"message":[{"type":"text","data":{"text":"今晚有维护通知"}}],` +
		`"sender":{"nickname":"n","card":"群主"}}`)
	select {
	case got := <-s.Messages:
		if got.GroupID != "123" || got.Text != "今晚有维护通知" ||
			got.SenderName != "群主" || got.TS != 1700000000 {
			t.Fatalf("群消息解析不对：%+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("没收到群消息")
	}

	// 自己的回声必须被丢掉
	write(`{"post_type":"message","message_type":"group","self_id":1,"group_id":123,` +
		`"user_id":1,"message":[{"type":"text","data":{"text":"回声"}}]}`)
	select {
	case got := <-s.Messages:
		t.Fatalf("self 回声不应上报：%+v", got)
	case <-time.After(300 * time.Millisecond):
	}

	// 红线：连主号的私聊也不再处理——私聊事件一律丢弃
	write(`{"post_type":"message","message_type":"private","self_id":1,"user_id":999,` +
		`"message":[{"type":"text","data":{"text":"状态"}}]}`)
	select {
	case cmd := <-s.Commands:
		t.Fatalf("私聊不应再产生命令（红线：无任何私聊能力）：%q", cmd)
	case <-time.After(300 * time.Millisecond):
	}

	// 命令入口：目标群内、主号本人发送的文本
	write(`{"post_type":"message","message_type":"group","self_id":1,"group_id":777,` +
		`"user_id":999,"time":1700000001,` +
		`"message":[{"type":"text","data":{"text":"状态"}}],` +
		`"sender":{"nickname":"主号"}}`)
	select {
	case cmd := <-s.Commands:
		if cmd != "状态" {
			t.Fatalf("命令不对：%q", cmd)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("目标群内主号的命令未被识别")
	}

	// 同一句命令在非目标群 / 非主号发出时都不应识别
	write(`{"post_type":"message","message_type":"group","self_id":1,"group_id":123,` +
		`"user_id":999,"time":1700000002,` +
		`"message":[{"type":"text","data":{"text":"状态"}}]}`)
	write(`{"post_type":"message","message_type":"group","self_id":1,"group_id":777,` +
		`"user_id":456,"time":1700000003,` +
		`"message":[{"type":"text","data":{"text":"状态"}}]}`)
	select {
	case cmd := <-s.Commands:
		t.Fatalf("非目标群或非主号的文本不应产生命令：%q", cmd)
	case <-time.After(400 * time.Millisecond):
	}

	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = s.SendGroupText(context.Background(), "777", "【群哨】转发测试")
	}()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("没读到转发帧：%v", err)
	}
	var frame struct {
		Action string `json:"action"`
		Params struct {
			GroupID int64 `json:"group_id"`
			Message []struct {
				Data struct {
					Text string `json:"text"`
				} `json:"data"`
			} `json:"message"`
		} `json:"params"`
	}
	if err := json.Unmarshal(data, &frame); err != nil {
		t.Fatalf("转发帧不是合法 JSON：%v", err)
	}
	if frame.Action != "send_group_msg" || frame.Params.GroupID != 777 ||
		len(frame.Params.Message) == 0 || !strings.Contains(frame.Params.Message[0].Data.Text, "转发测试") {
		t.Fatalf("转发帧内容不对：%s", data)
	}
}

// TestCallEcho 验证 echo 请求/回执闭环与群名缓存。
func TestCallEchoAndGroupName(t *testing.T) {
	s := New("tok", "999")
	s.Log = func(string, ...any) {}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	go func() { _ = s.ListenAndServe("127.0.0.1", port) }()

	var conn *websocket.Conn
	url := fmt.Sprintf("ws://127.0.0.1:%d/", port)
	for i := 0; i < 100; i++ {
		c, _, dialErr := websocket.DefaultDialer.Dial(url, headerOf("tok"))
		if dialErr == nil {
			conn = c
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if conn == nil {
		t.Fatal("连不上服务")
	}
	defer conn.Close()
	waitUntilConnected(t, s)

	// 客户端侧：收到 API 请求 -> 回一封带同样 echo 的响应
	go func() {
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, req, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var parsed struct {
			Action string `json:"action"`
			Echo   string `json:"echo"`
		}
		if err := json.Unmarshal(req, &parsed); err != nil || parsed.Action != "get_group_info" || parsed.Echo == "" {
			t.Errorf("API 请求帧不对：%s", req)
			return
		}
		resp := fmt.Sprintf(`{"status":"ok","retcode":0,"data":{"group_name":"测试一群"},"echo":%q}`, parsed.Echo)
		_ = conn.WriteMessage(websocket.TextMessage, []byte(resp))
	}()

	name := s.GroupName(context.Background(), "555")
	if name != "测试一群" {
		t.Fatalf("群名解析不对：%q", name)
	}
	// 第二次必须走缓存：不再发请求，直接返回值
	if again := s.GroupName(context.Background(), "555"); again != "测试一群" {
		t.Fatalf("群名缓存失效：%q", again)
	}
	// 未知群的查询在无客户端响应时会超时返回空，而不是崩溃
	if got := s.GroupName(context.Background(), "999999"); got != "" {
		t.Fatalf("超时应返回空串，得到 %q", got)
	}
}

// TestReconnectTakesOver 协议端重连后新连接必须接管收发。
func TestReconnectTakesOver(t *testing.T) {
	s := New("tok", "999")
	s.OnlyGroup = "888" // 本测试向该群发送
	s.Log = func(string, ...any) {}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	go func() { _ = s.ListenAndServe("127.0.0.1", port) }()
	url := fmt.Sprintf("ws://127.0.0.1:%d/", port)

	dial := func() *websocket.Conn {
		t.Helper()
		for i := 0; i < 100; i++ {
			c, _, dialErr := websocket.DefaultDialer.Dial(url, headerOf("tok"))
			if dialErr == nil {
				return c
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("连不上服务")
		return nil
	}
	groupMsg := `{"post_type":"message","message_type":"group","self_id":1,"group_id":123,` +
		`"user_id":456,"message":[{"type":"text","data":{"text":"第一条"}}]}`

	conn1 := dial()
	if err := conn1.WriteMessage(websocket.TextMessage, []byte(groupMsg)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Messages:
	case <-time.After(2 * time.Second):
		t.Fatal("第一条连接应能收到消息")
	}

	// 断开旧连接，重连，新连接应完整接管
	conn1.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s.connLocked() == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	conn2 := dial()
	defer conn2.Close()

	replay := `{"post_type":"message","message_type":"group","self_id":1,"group_id":123,` +
		`"user_id":456,"time":1700000001,"message":[{"type":"text","data":{"text":"重连后"}}]}`
	if err := conn2.WriteMessage(websocket.TextMessage, []byte(replay)); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-s.Messages:
		if got.Text != "重连后" {
			t.Fatalf("重连后消息内容不对：%+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("重连后收不到消息")
	}

	// 发送应走新连接
	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = s.SendGroupText(context.Background(), "888", "走新连接")
	}()
	_ = conn2.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, data, err := conn2.ReadMessage()
	if err != nil || !strings.Contains(string(data), "走新连接") {
		t.Fatalf("发送应走新连接：%v %s", err, data)
	}
}

// TestGroupListRoundTrip 群列表命令的 echo 往返（onboarding 的关键路径）。
func TestGroupListRoundTrip(t *testing.T) {
	s := New("tok", "999")
	s.Log = func(string, ...any) {}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	go func() { _ = s.ListenAndServe("127.0.0.1", port) }()

	var conn *websocket.Conn
	url := fmt.Sprintf("ws://127.0.0.1:%d/", port)
	for i := 0; i < 100; i++ {
		c, _, dialErr := websocket.DefaultDialer.Dial(url, headerOf("tok"))
		if dialErr == nil {
			conn = c
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if conn == nil {
		t.Fatal("连不上服务")
	}
	defer conn.Close()
	waitUntilConnected(t, s)

	go func() {
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		for {
			_, req, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var parsed struct {
				Action string `json:"action"`
				Echo   string `json:"echo"`
			}
			if json.Unmarshal(req, &parsed) != nil || parsed.Echo == "" {
				continue
			}
			if parsed.Action != "get_group_list" {
				continue
			}
			resp := fmt.Sprintf(`{"status":"ok","retcode":0,"data":[`+
				`{"group_id":10001,"group_name":"工作一群"},`+
				`{"group_id":10002,"group_name":"资源二群"}],"echo":%q}`, parsed.Echo)
			_ = conn.WriteMessage(websocket.TextMessage, []byte(resp))
			return
		}
	}()

	groups, err := s.GroupList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 2 || groups[0].ID != "10001" || groups[0].Name != "工作一群" ||
		groups[1].ID != "10002" {
		t.Fatalf("群列表解析不对：%+v", groups)
	}
}

func TestTokenRejectedWithoutAuth(t *testing.T) {
	s := New("secret-token", "999")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	go func() { _ = s.ListenAndServe("127.0.0.1", port) }()

	url := fmt.Sprintf("ws://127.0.0.1:%d/", port)
	// 等服务端起来：TCP 层拒绝（resp==nil）不算数，要拿到 HTTP 握手响应
	var resp *http.Response
	for i := 0; i < 100; i++ {
		_, r, dialErr := websocket.DefaultDialer.Dial(url, nil)
		if r != nil {
			resp = r
			break
		}
		_ = dialErr
		time.Sleep(20 * time.Millisecond)
	}
	if resp == nil {
		t.Fatal("始终没拿到握手响应（服务未起来？）")
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("应返回 401，得到 %d", resp.StatusCode)
	}
}

func TestGroupNameWithoutConnection(t *testing.T) {
	s := New("", "999")
	if got := s.GroupName(context.Background(), "555"); got != "" {
		t.Fatalf("未连接时应返回空串而不是 panic，得到 %q", got)
	}
}


// TestActionWhitelist 验证 OneBot 动作白名单：私聊/群管理等动作在 Call 层直接拒绝。
func TestActionWhitelist(t *testing.T) {
	s := New("", "")
	s.Log = func(string, ...any) {}
	for _, bad := range []string{"send_private_msg", "set_group_ban", "set_group_kick", "send_like", "delete_msg"} {
		if _, err := s.Call(context.Background(), bad, nil, time.Second); err == nil ||
			!strings.Contains(err.Error(), "白名单") {
			t.Fatalf("动作 %q 应被白名单拒绝，得到 %v", bad, err)
		}
	}
	// 白名单内动作放行后应因"未连接"失败，而不是白名单错误
	if _, err := s.Call(context.Background(), "get_group_list", nil, time.Second); err == nil ||
		!strings.Contains(err.Error(), "未连接") {
		t.Fatalf("白名单动作应通过校验（随后因未连接失败），得到 %v", err)
	}
}

// TestSingleDestination 验证单目的地硬约束：SendGroupText 只允许发往 OnlyGroup。
func TestSingleDestination(t *testing.T) {
	s := New("", "")
	s.Log = func(string, ...any) {}
	s.OnlyGroup = "777"
	if err := s.SendGroupText(context.Background(), "888", "x"); err == nil ||
		!strings.Contains(err.Error(), "只允许发送到唯一目标群") {
		t.Fatalf("跨群发送必须被拒绝，得到 %v", err)
	}
	// 目标正确时通过目的地校验，向外失败于"未连接"
	if err := s.SendGroupText(context.Background(), "777", "x"); err == nil ||
		!strings.Contains(err.Error(), "未连接") {
		t.Fatalf("目标群正确时应通过目的地校验（随后因未连接失败），得到 %v", err)
	}
	// OnlyGroup 未配置时任何发送都不允许
	s2 := New("", "")
	if err := s2.SendGroupText(context.Background(), "777", "x"); err == nil {
		t.Fatal("OnlyGroup 未配置时必须拒绝一切发送")
	}

	s3 := New("", "")
	s3.Log = func(string, ...any) {}
	s3.OnlyGroup = "REPLACE_WITH_SINK_GROUP"
	s3.GuardTemplateOnlyGroup = true
	if err := s3.SendGroupText(context.Background(), s3.OnlyGroup, "x"); err == nil ||
		!strings.Contains(err.Error(), "模板目标群") {
		t.Fatalf("模板目标群即使匹配 OnlyGroup 也必须强制演练拒绝，得到 %v", err)
	}
}

// headerOf 构造带 Bearer token 的握手头。
func headerOf(token string) http.Header {
	return http.Header{"Authorization": []string{"Bearer " + token}}
}

// TestEmptyTokenRejectsConnection 空 token 必须拒绝一切连接（防冒充协议端注入）。
func TestEmptyTokenRejectsConnection(t *testing.T) {
	s := New("", "999")
	s.Log = func(string, ...any) {}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	go func() { _ = s.ListenAndServe("127.0.0.1", port) }()

	url := fmt.Sprintf("ws://127.0.0.1:%d/", port)
	var resp *http.Response
	for i := 0; i < 100; i++ {
		_, r, dialErr := websocket.DefaultDialer.Dial(url, nil)
		if r != nil {
			resp = r
			break
		}
		_ = dialErr
		time.Sleep(20 * time.Millisecond)
	}
	if resp == nil {
		t.Fatal("始终没拿到握手响应")
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("空 token 应返回 401，得到 %d", resp.StatusCode)
	}
}

// TestMentionedSelf @ 机器人账号的识别（AtMe 属性）。
func TestMentionedSelf(t *testing.T) {
	ev := Event{SelfID: json.Number("123")}
	ev.Message = json.RawMessage(`[{"type":"at","data":{"qq":"123"}},{"type":"text","data":{"text":" 你好"}}]`)
	if !mentionedSelf(ev) {
		t.Fatal("应识别出 @机器人")
	}
	ev.Message = json.RawMessage(`[{"type":"at","data":{"qq":"456"}}]`)
	if mentionedSelf(ev) {
		t.Fatal("别人的 @ 不应识别为 AtMe")
	}
}

// Package llm 封装 OpenAI 兼容接口的批量判定。
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/model"
)

// Verdict 是一条消息的判定结果。
type Verdict struct {
	Importance int    // 3 立即转发 / 2 进日报 / 1 忽略
	Category   string
	Reason     string
	By         string
}

// Example 是用户过去的纠正，作为 few-shot 注入 prompt。
type Example struct {
	Text  string
	Label string
}

// Classifier 是判定入口，便于测试替换与 provider=off。
type Classifier interface {
	Classify(ctx context.Context, profile string, examples []Example, msgs []model.Message) ([]Verdict, error)
}

type Client struct {
	baseURL string
	apiKey  string
	model   string
	hc      *http.Client
}

func NewClient(baseURL, apiKey, model string, timeout time.Duration) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		model:   model,
		hc:      &http.Client{Timeout: timeout},
	}
}

const systemPrompt = `你是群消息价值筛选器。用户加入了很多群聊（工作群、社群、活动群等），消息量大，
绝大多数是与用户无关的噪音。你的任务是只挑出用户真正可能想看的消息。

用户兴趣画像：
%s

重要性定义：
- 3：用户很可能想立刻知道，例如真正的漏洞价/免单/BUG车、限时大额通用红包、硬核福利活动
- 2：有价值但不必打扰，例如常规好价、可参加的活动、群友分享的小道消息
- 1：用户不感兴趣，例如日常灌水、复读、表情包刷屏、广告、拉票砍价、与用户无关的闲聊

只输出 JSON 数组，不要输出任何其他文字。每个元素：
{"id": 消息编号, "importance": 1|2|3, "category": "不超过8个字的短标签", "reason": "不超过25个字的理由"}`

func buildSystemPrompt(profile string) string {
	if strings.TrimSpace(profile) == "" {
		profile = "（未填写，按一般网购用户判断）"
	}
	return fmt.Sprintf(systemPrompt, profile)
}

func buildUserPrompt(examples []Example, msgs []model.Message) string {
	var b strings.Builder
	if len(examples) > 0 {
		b.WriteString("以下是用户过去的纠正（学习他的偏好）：\n")
		for _, ex := range examples {
			b.WriteString("- 用户判定[" + ex.Label + "]：" + clean(ex.Text) + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("待判定消息：\n")
	for _, m := range msgs {
		sender := m.SenderName
		if sender == "" {
			sender = m.SenderID
		}
		group := m.GroupName
		if group == "" {
			group = m.GroupID
		}
		b.WriteString(fmt.Sprintf("[%d] %s | %s: %s\n", m.Seq, group, sender, clean(m.Text)))
	}
	return b.String()
}

var spaceRe = regexp.MustCompile(`\s+`)

// clean 压平空白并按字符截断。截断按 rune 走：既不会把多字节字符切成乱码，
// 也不会在裁掉空白后按原始长度切片导致越界。
func clean(text string) string {
	return truncateRunes(strings.TrimSpace(spaceRe.ReplaceAllString(text, " ")), 300)
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// ParseVerdicts 解析模型输出；缺失或畸形的条目降级为 2（进日报，不静默丢弃）。
func ParseVerdicts(raw string, msgs []model.Message) []Verdict {
	var items []map[string]any
	start, end := strings.Index(raw, "["), strings.LastIndex(raw, "]")
	if start >= 0 && end > start {
		_ = json.Unmarshal([]byte(raw[start:end+1]), &items)
	}
	byID := make(map[int]Verdict, len(items))
	for _, item := range items {
		id, ok := toInt(item["id"])
		if !ok {
			continue
		}
		imp, ok := toInt(item["importance"])
		if !ok || (imp != 1 && imp != 2 && imp != 3) {
			imp = 2
		}
		byID[id] = Verdict{
			Importance: imp,
			Category:   truncateRunes(toStr(item["category"]), 12),
			Reason:     truncateRunes(toStr(item["reason"]), 40),
			By:         "llm",
		}
	}
	out := make([]Verdict, 0, len(msgs))
	for _, m := range msgs {
		if v, ok := byID[int(m.Seq)]; ok {
			out = append(out, v)
		} else {
			out = append(out, Verdict{Importance: 2, Category: "未判定", Reason: "模型未返回该条，先进日报", By: "llm"})
		}
	}
	return out
}

func toInt(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case string:
		var n int
		_, err := fmt.Sscanf(x, "%d", &n)
		return n, err == nil
	}
	return 0, false
}

func toStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func (c *Client) Classify(ctx context.Context, profile string, examples []Example, msgs []model.Message) ([]Verdict, error) {
	if len(msgs) == 0 {
		return nil, nil
	}
	payload, err := json.Marshal(map[string]any{
		"model":       c.model,
		"temperature": 0.2,
		"messages": []map[string]string{
			{"role": "system", "content": buildSystemPrompt(profile)},
			{"role": "user", "content": buildUserPrompt(examples, msgs)},
		},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求模型失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("模型返回 %d: %s", resp.StatusCode, truncateRunes(string(body), 200))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("解析模型响应失败: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return nil, errors.New("模型响应缺少 choices")
	}
	return ParseVerdicts(parsed.Choices[0].Message.Content, msgs), nil
}

// Off 是 provider=off 时的空判定器：不过模型，全部进日报。
type Off struct{}

func (Off) Classify(_ context.Context, _ string, _ []Example, msgs []model.Message) ([]Verdict, error) {
	out := make([]Verdict, 0, len(msgs))
	for range msgs {
		out = append(out, Verdict{Importance: 2, Category: "未启用模型", Reason: "provider=off", By: "off"})
	}
	return out, nil
}

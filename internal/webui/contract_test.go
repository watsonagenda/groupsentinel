package webui

// 契约夹具（Bob 的硬门）：Go 侧把**真实响应**固化成 golden JSON，
// Swift 侧对同一批文件做解码测试。API 只加不改；改响应必先改夹具。
//
// 更新夹具：UPDATE_CONTRACT=1 go test ./internal/webui -run TestContractFixtures

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/analyze"
	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/pipeline"
	"github.com/watsonagenda/groupsentinel/internal/rules"
	"github.com/watsonagenda/groupsentinel/internal/sink"
	"github.com/watsonagenda/groupsentinel/internal/store"
	"github.com/watsonagenda/groupsentinel/internal/train"
)

const contractDir = "testdata/contract"

// contractFixtures 返回「真实 handler 产出的响应体」，key 即文件名。
func contractFixtures(t *testing.T) map[string][]byte {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// 预先放几条消息：一条待定、一条确定转发、一条日报，覆盖三种 lane/state。
	verdicts := []store.Verdict{
		{Seq: 1, Importance: 2, Category: "其他", Reason: "模型拿不准", By: "llm", Uncertain: true},
		{Seq: 2, Importance: 3, Category: "活动", Reason: "直接领取", By: "llm",
			ActivityKind: "direct_claim", Effort: "low"},
		{Seq: 3, Importance: 2, Category: "签到", Reason: "日常签到", By: "llm",
			ActivityKind: "checkin", Effort: "low"},
	}
	// 用「现在」让消息落在 24h 窗口内，输出阶段再归一化成固定值，
	// 这样夹具既稳定，又不会因日期变化被窗口过滤掉。
	fixedTS := time.Now().Unix()
	records := []store.Record{
		{GroupID: "group-1", GroupName: "测试群", SenderID: "10001", SenderName: "小明",
			Text: "这张图是不是真的？", TS: fixedTS},
		{GroupID: "group-1", GroupName: "测试群", SenderID: "10002", SenderName: "小红",
			Text: "点开就能领会员 https://example.com/a", TS: fixedTS},
		{GroupID: "group-1", GroupName: "测试群", SenderID: "10003", SenderName: "小刚",
			Text: "今天签到一下", TS: fixedTS},
	}
	for _, r := range records {
		if _, err := st.AppendMessage(&r); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range verdicts {
		if err := st.AppendVerdict(v); err != nil {
			t.Fatal(err)
		}
	}

	engine, err := rules.New([]string{"group-1"}, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		LLM:     config.LLM{Batch: config.Batch{MaxSize: 10, MaxWaitSeconds: 30}, MaxExamples: 8},
		Storage: config.Storage{Path: dir},
		Rules:   config.Rules{GroupAllowlist: []string{"group-1"}},
		Sink:    config.Sink{GroupID: "target-group", DryRun: true, MaxPerHour: 20, DailyCap: 200},
		Digest:  config.Digest{Time: "21:00", Hours: 24},
		WebUI:   config.WebUI{Host: "127.0.0.1", Port: 8092},
	}
	pl := pipeline.New(cfg, st, engine, llm.Off{}, &sink.Sink{})
	tm := train.NewManager(st, cfg.Train)
	an := analyze.New(st, nil, cfg) // 只取 Job() 状态，分析器不参与
	s := &Server{o: Options{
		CfgPath: filepath.Join(dir, "config.yaml"), Cfg: cfg,
		Store: st, Pipeline: pl, Train: tm, Analyze: an, Version: "0.6.0",
		StartedAt: time.Now(),
	}}

	fixtures := map[string][]byte{}
	// 直接调用 handler：夹具只固定「响应形状」，鉴权/CSRF 由 api() 包装层
	// 与既有测试负责，不在这里重复测。
	call := func(key, method, target string, h http.HandlerFunc) {
		req := httptest.NewRequest(method, target, nil)
		rec := httptest.NewRecorder()
		h(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d %s", target, rec.Code, rec.Body.String())
		}
		out := append([]byte(nil), rec.Body.Bytes()...)
		var v any
		if err := json.Unmarshal(out, &v); err != nil {
			t.Fatalf("%s: 响应不是合法 JSON：%v", target, err)
		}
		// 夹具要可重复：临时目录路径、墙钟时间戳每次不同，统一替换成固定占位。
		var generic any = v
		normalizePaths(&generic, dir)
		normalizeTimestamps(&generic, fixedTS)
		if b, err := json.Marshal(generic); err == nil {
			out = b
		}
		fixtures[key] = out
	}

	call("status.json", http.MethodGet, "/api/v1/status", s.handleStatus)
	call("cards.json", http.MethodGet, "/api/v1/messages", s.handleMessages)
	call("cards_defer.json", http.MethodGet, "/api/v1/messages?lane=defer", s.handleMessages)
	call("groups.json", http.MethodGet, "/api/v1/groups", s.handleGroups)
	call("digest_preview.json", http.MethodGet, "/api/v1/digest/preview", s.handleDigestPreview)
	call("config.json", http.MethodGet, "/api/v1/config", s.handleConfigGet)
	call("train.json", http.MethodGet, "/api/v1/train", s.handleTrainGet)
	call("analysis.json", http.MethodGet, "/api/v1/analysis", s.handleAnalysisStatus)
	call("review_stats.json", http.MethodGet, "/api/v1/reviews/stats", s.handleReviewStats)
	return fixtures
}

// TestContractFixtures 固化 / 校验 golden JSON。
func TestContractFixtures(t *testing.T) {
	fixtures := contractFixtures(t)
	if err := os.MkdirAll(contractDir, 0o755); err != nil {
		t.Fatal(err)
	}
	update := os.Getenv("UPDATE_CONTRACT") == "1"
	for key, got := range fixtures {
		path := filepath.Join(contractDir, key)
		if update {
			var pretty bytes.Buffer
			if err := json.Indent(&pretty, bytes.TrimSpace(got), "", "  "); err != nil {
				t.Fatalf("%s: %v", key, err)
			}
			pretty.WriteByte('\n')
			if err := os.WriteFile(path, pretty.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("缺少夹具 %s（如首次引入，用 UPDATE_CONTRACT=1 生成）：%v", path, err)
		}
		if !jsonEqual(got, want) {
			t.Fatalf("夹具 %s 与真实响应不一致：\nGOT: %s\nWANT: %s", key, got, want)
		}
	}
}

// jsonEqual 比较语义（忽略键顺序与空白），但保留数值类型差异。
func jsonEqual(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ax, _ := json.Marshal(x)
	by, _ := json.Marshal(y)
	return bytes.Equal(ax, by)
}

// normalizePaths 把响应里出现的临时目录替换成固定占位，保证夹具跨机器可复现。
func normalizePaths(value *any, dir string) {
	switch v := (*value).(type) {
	case map[string]any:
		for k, child := range v {
			if text, ok := child.(string); ok && strings.Contains(text, dir) {
				v[k] = strings.ReplaceAll(text, dir, "/qunshao-test")
				continue
			}
			normalizePaths(&child, dir)
			v[k] = child
		}
	case []any:
		for i := range v {
			normalizePaths(&v[i], dir)
		}
	}
}

// normalizeTimestamps 把生成时刻的时间戳换成固定值。
// 只认明确的时间字段，避免误伤 counts 之类的数字。
func normalizeTimestamps(value *any, generatedTS int64) {
	const placeholder = int64(1797182400)
	switch v := (*value).(type) {
	case map[string]any:
		for k, child := range v {
			if isTimestampKey(k) {
				if n, ok := child.(float64); ok && int64(n) == generatedTS {
					v[k] = float64(placeholder)
					continue
				}
			}
			normalizeTimestamps(&child, generatedTS)
			v[k] = child
		}
	case []any:
		for i := range v {
			normalizeTimestamps(&v[i], generatedTS)
		}
	}
}

func isTimestampKey(key string) bool {
	switch key {
	case "ts", "stored_at", "expires_at", "created_at", "started_at", "finished_at":
		return true
	default:
		return false
	}
}

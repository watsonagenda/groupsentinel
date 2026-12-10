package verify

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/model"
)

type fakeSearcher struct {
	hits  []llm.Evidence
	err   error
	calls int
	query string
}

func (f *fakeSearcher) Search(_ context.Context, query string, _ int) ([]llm.Evidence, error) {
	f.calls++
	f.query = query
	return f.hits, f.err
}

type fakeJudge struct {
	v     llm.Verification
	err   error
	calls int
}

type fakeLinkChecker struct {
	res   LinkResult
	calls int
	url   string
}

func (f *fakeLinkChecker) Check(_ context.Context, raw string) LinkResult {
	f.calls++
	f.url = raw
	return f.res
}

func (f *fakeJudge) VerifyActivity(_ context.Context, _ string, _ []llm.Evidence) (llm.Verification, error) {
	f.calls++
	return f.v, f.err
}

func newService(fs *fakeSearcher, fj *fakeJudge) *Service {
	return New(Options{
		Searcher: fs, Judge: fj,
		MaxPerHour: 10, DailyCap: 10,
		Timeout: time.Second,
	})
}

func TestSearchQueryStripsURLsAndSpaces(t *testing.T) {
	q := SearchQuery("快看  https://example.com/x?a=1  这个活动  淘宝搜小宝盒")
	if strings.Contains(q, "http") {
		t.Fatalf("搜索词不应包含链接：%q", q)
	}
	if !strings.Contains(q, "小宝盒") {
		t.Fatalf("搜索词应保留关键词：%q", q)
	}
}

func TestVerifyOKCachesResult(t *testing.T) {
	fs := &fakeSearcher{hits: []llm.Evidence{{Title: "t", URL: "https://a.example/1", Snippet: "s"}}}
	fj := &fakeJudge{v: llm.Verification{Genuine: true, Confidence: 0.8, Note: "官方活动页佐证"}}
	svc := newService(fs, fj)
	msg := model.Message{Text: "淘宝搜小宝盒 领红包"}
	res := svc.Verify(context.Background(), msg, llm.Verdict{})
	if res.Status != "ok" || !strings.Contains(res.Note, "官方") {
		t.Fatalf("核实结果不对：%+v", res)
	}
	if len(res.Sources) != 1 || res.Sources[0] != "https://a.example/1" {
		t.Fatalf("来源收集不对：%+v", res.Sources)
	}
	_ = svc.Verify(context.Background(), msg, llm.Verdict{})
	if fs.calls != 1 || fj.calls != 1 {
		t.Fatalf("相同搜索词应命中缓存：search=%d judge=%d", fs.calls, fj.calls)
	}
}

func TestVerifySuspect(t *testing.T) {
	fs := &fakeSearcher{}
	fj := &fakeJudge{v: llm.Verification{Genuine: false, Note: "诱导充值"}}
	svc := newService(fs, fj)
	res := svc.Verify(context.Background(), model.Message{Text: "先交钱再返利"}, llm.Verdict{})
	if res.Status != "suspect" || !strings.Contains(res.Note, "诱导") {
		t.Fatalf("存疑活动应返回 suspect：%+v", res)
	}
}

func TestVerifySearchErrorFailsOpen(t *testing.T) {
	fs := &fakeSearcher{err: errors.New("boom")}
	fj := &fakeJudge{v: llm.Verification{Genuine: true}}
	svc := newService(fs, fj)
	res := svc.Verify(context.Background(), model.Message{Text: "某活动"}, llm.Verdict{})
	if res.Status != "error" {
		t.Fatalf("搜索失败应返回 error 状态交调用方 fail-open：%+v", res)
	}
	if fj.calls != 0 {
		t.Fatal("搜索失败时不应再调用核实模型")
	}
}

func TestVerifyJudgeErrorFailsOpen(t *testing.T) {
	fs := &fakeSearcher{hits: []llm.Evidence{{Title: "t", URL: "https://a/1"}}}
	fj := &fakeJudge{err: errors.New("model down")}
	svc := newService(fs, fj)
	res := svc.Verify(context.Background(), model.Message{Text: "某活动二"}, llm.Verdict{})
	if res.Status != "error" {
		t.Fatalf("判定失败应返回 error：%+v", res)
	}
}

func TestVerifyQuota(t *testing.T) {
	fs := &fakeSearcher{}
	fj := &fakeJudge{v: llm.Verification{Genuine: true}}
	svc := New(Options{Searcher: fs, Judge: fj, MaxPerHour: 1, DailyCap: 10, Timeout: time.Second})
	if res := svc.Verify(context.Background(), model.Message{Text: "活动一"}, llm.Verdict{}); res.Status != "ok" {
		t.Fatalf("第一条应核实成功：%+v", res)
	}
	if res := svc.Verify(context.Background(), model.Message{Text: "活动二"}, llm.Verdict{}); res.Status != "quota" {
		t.Fatalf("超过小时额度应返回 quota：%+v", res)
	}
}

func TestDeadLinkDowngradesBeforeSearch(t *testing.T) {
	fs := &fakeSearcher{}
	fj := &fakeJudge{v: llm.Verification{Genuine: true}}
	fl := &fakeLinkChecker{res: LinkResult{Status: "suspect", Note: "链接返回 404"}}
	svc := New(Options{Searcher: fs, Judge: fj, LinkChecker: fl,
		MaxPerHour: 10, DailyCap: 10, Timeout: time.Second})

	res := svc.Verify(context.Background(), model.Message{
		Text: "活动 https://shop.example/dead",
	}, llm.Verdict{})
	if res.Status != "suspect" || !strings.Contains(res.Note, "404") {
		t.Fatalf("死链应降级：%+v", res)
	}
	if fl.calls != 1 || fl.url != "https://shop.example/dead" {
		t.Fatalf("应只检查消息里的链接：%+v", fl)
	}
	if fs.calls != 0 || fj.calls != 0 {
		t.Fatalf("死链不应再消耗搜索/模型额度：search=%d judge=%d", fs.calls, fj.calls)
	}
}

func TestReachableLinkContinuesSearch(t *testing.T) {
	fs := &fakeSearcher{hits: []llm.Evidence{{Title: "t", URL: "https://a.example/1"}}}
	fj := &fakeJudge{v: llm.Verification{Genuine: true, Note: "活动存在"}}
	fl := &fakeLinkChecker{res: LinkResult{Status: "ok", Note: "链接可达"}}
	svc := New(Options{Searcher: fs, Judge: fj, LinkChecker: fl,
		MaxPerHour: 10, DailyCap: 10, Timeout: time.Second})

	res := svc.Verify(context.Background(), model.Message{
		Text: "活动 https://shop.example/live",
	}, llm.Verdict{})
	if res.Status != "ok" || !strings.Contains(res.Note, "活动存在") {
		t.Fatalf("可达链接应继续搜索核实：%+v", res)
	}
	if fl.calls != 1 || fs.calls != 1 || fj.calls != 1 {
		t.Fatalf("链路调用次数不对：link=%d search=%d judge=%d", fl.calls, fs.calls, fj.calls)
	}
}

func TestExtractEvidenceProviderShapes(t *testing.T) {
	cases := map[string]string{
		"bocha":  `{"code":200,"data":{"webPages":{"value":[{"name":"标题1","url":"https://a.example/1","snippet":"摘要1"}]}}}`,
		"zhipu":  `{"search_result":[{"title":"标题2","content":"内容2","link":"https://b.example/2"}]}`,
		"tavily": `{"results":[{"title":"标题3","url":"https://c.example/3","content":"内容3"}]}`,
	}
	for name, payload := range cases {
		hits := extractEvidence([]byte(payload), 5)
		if len(hits) != 1 {
			t.Fatalf("%s: 应提取 1 条，得到 %d：%+v", name, len(hits), hits)
		}
		if hits[0].URL == "" || hits[0].Title == "" || hits[0].Snippet == "" {
			t.Fatalf("%s: 字段提取不全：%+v", name, hits[0])
		}
	}
	if hits := extractEvidence([]byte(`{"weird":{"list":[{"url":"javascript:alert(1)","title":"x"},{"url":"https://ok.example/1","name":"y","summary":"z"}]}}`), 5); len(hits) != 1 {
		t.Fatalf("应过滤非 http 链接：%+v", hits)
	}
}

func TestNewSearcherValidation(t *testing.T) {
	if _, err := NewSearcher("google", "", "k", time.Second); err == nil {
		t.Fatal("未知 provider 应报错")
	}
	if _, err := NewSearcher("bocha", "", "", time.Second); err == nil {
		t.Fatal("空 api_key 应报错")
	}
	if _, err := NewSearcher("bocha", "", "k", time.Second); err != nil {
		t.Fatalf("合法配置不应报错：%v", err)
	}
}

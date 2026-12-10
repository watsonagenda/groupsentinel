package verify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func newTestLinkChecker() *linkChecker {
	lc := NewLinkChecker(Options{Timeout: time.Second})
	lc.allowPrivate = true // httptest 只能监听回环；安全策略单独测。
	return lc
}

func TestLinkCheckerUsesHeadAndClassifiesStatus(t *testing.T) {
	var method string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	lc := newTestLinkChecker()
	res := lc.Check(context.Background(), srv.URL)
	if method != http.MethodHead {
		t.Fatalf("链接检查应只发 HEAD，得到 %s", method)
	}
	if res.Status != "ok" {
		t.Fatalf("200 应为可达：%+v", res)
	}
}

func TestLinkCheckerClassifiesDeadLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	if res := newTestLinkChecker().Check(context.Background(), srv.URL); res.Status != "suspect" {
		t.Fatalf("404 应为存疑：%+v", res)
	}
}

func TestLinkCheckerFailOpenForForbiddenOrNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	lc := newTestLinkChecker()
	if res := lc.Check(context.Background(), srv.URL); res.Status != "error" {
		t.Fatalf("403 只是无法判断，不应降级：%+v", res)
	}
	if res := lc.Check(context.Background(), "http://127.0.0.1/closed"); res.Status != "error" {
		t.Fatalf("网络失败应 fail-open：%+v", res)
	}
}

func TestLinkCheckerRejectsUnsafeURLs(t *testing.T) {
	cases := []string{
		"ftp://example.com/a",
		"http://127.0.0.1:8080/admin",
		"http://[::1]/admin",
		"http://169.254.169.254/latest/meta-data",
		"http://192.168.1.10/admin",
		"http://10.0.0.8/admin",
		"http://example.com:8080/admin",
		"http://user:pass@example.com/admin",
	}
	lc := NewLinkChecker(Options{Timeout: time.Second})
	for _, raw := range cases {
		if res := lc.Check(context.Background(), raw); res.Status != "error" {
			t.Fatalf("%s 应拒绝检查，得到 %+v", raw, res)
		}
	}
}

func TestLinkCheckerBlocksPrivateRedirect(t *testing.T) {
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer private.Close()
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, private.URL+"/admin", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer public.Close()

	lc := newTestLinkChecker()
	if res := lc.Check(context.Background(), public.URL+"/start"); res.Status != "error" {
		t.Fatalf("重定向到内网应阻断：%+v", res)
	}
}

func TestFirstURL(t *testing.T) {
	cases := map[string]string{
		"看 https://a.example/a?x=1 详情": "https://a.example/a?x=1",
		"没有链接":                         "",
		"先用 ftp://a.example/x 再 https://b.example/y": "https://b.example/y",
	}
	for text, want := range cases {
		if got := firstURL(text); got != want {
			t.Fatalf("firstURL(%q)=%q, want %q", text, got, want)
		}
	}
}

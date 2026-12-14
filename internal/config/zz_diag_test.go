package config

import (
	"net/url"
	"testing"
)

// 临时诊断：打印裸 # 在 url.Parse 下的全部字段真实值，不猜。
func TestDiagBareHash(t *testing.T) {
	for _, raw := range []string{
		"https://example.com/v1#",
		"https://example.com/v1#fragment",
		"https://example.com/v1?",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Logf("%q parse error: %v", raw, err)
			continue
		}
		// 用 Errorf 而非 Logf：CI 的 go test 不带 -v，Logf 不会出现在输出里。
		t.Errorf("DIAG raw=%q scheme=%q host=%q path=%q opaque=%q fragment=%q rawfragment=%q rawquery=%q forcequery=%v user=%v escapedPath=%q string=%q",
			raw, u.Scheme, u.Host, u.Path, u.Opaque, u.Fragment, u.RawFragment, u.RawQuery, u.ForceQuery, u.User, u.EscapedPath(), u.String())
	}
}

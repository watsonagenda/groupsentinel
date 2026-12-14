package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLLMBaseURLValidation(t *testing.T) {
	valid := []string{
		"http://127.0.0.1:3425/v1",
		"https://api.example.com/v1",
	}
	for _, baseURL := range valid {
		path := writeConfigWithLLMBaseURL(t, "off", baseURL)
		if _, err := Load(path); err != nil {
			t.Errorf("合法 Base URL %q 应通过：%v", baseURL, err)
		}
	}

	invalid := []string{
		"not-a-url",
		"https://",
		"ftp://example.com/v1",
		"https://user:secret@example.com/v1",
		"https://example.com/v1?key=secret",
		"https://example.com/v1#fragment",
	}
	for _, baseURL := range invalid {
		path := writeConfigWithLLMBaseURL(t, "off", baseURL)
		_, err := Load(path)
		if err == nil {
			t.Errorf("非法 Base URL %q 应被拒绝", baseURL)
			continue
		}
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("校验错误不得回显 URL 内容：%v", err)
		}
	}
}

func writeConfigWithLLMBaseURL(t *testing.T, provider, baseURL string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "rules:\n  group_allowlist: [\"100200300\"]\n" +
		"sink:\n  group_id: \"100200301\"\n" +
		"llm:\n  provider: " + provider + "\n  base_url: \"" + baseURL + "\"\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

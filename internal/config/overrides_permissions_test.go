package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveOverridesForcesPrivateTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := `rules:
  group_allowlist: ["100200300"]
sink:
  group_id: "100200301"
llm:
  provider: off
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	tmp := OverridesPathFor(path) + ".tmp"
	if err := os.WriteFile(tmp, []byte("old"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(tmp, 0o666); err != nil {
		t.Fatal(err)
	}

	provider := "openai_compatible"
	baseURL := "https://api.example.com/v1"
	apiKey := "secret-key"
	model := "model-a"
	if _, err := SaveOverrides(path, &Overrides{LLM: &LLMOverride{
		Provider: &provider,
		BaseURL:  &baseURL,
		APIKey:   &apiKey,
		Model:    &model,
	}}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(OverridesPathFor(path))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("覆盖层含密钥，权限必须为 0600，实际 %o", info.Mode().Perm())
	}
}

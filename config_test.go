package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadConfig(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "config.json")
	load := func(body string) (config, error) {
		t.Helper()
		if err := os.WriteFile(filename, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return loadConfig(filename)
	}
	const minimal = `{"openbao_address":"https://example.com/","token_file":"token","paths":["it/a"]}`
	cfg, err := load(minimal)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != "https://example.com" || cfg.interval != 6*time.Hour || cfg.Listen != "127.0.0.1:9835" || cfg.ExpirationField != "expires_at" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	for _, input := range []string{
		"{}", minimal + "{}", minimal + " trailing",
		`{"token":"private-value"}`,
		strings.Replace(minimal, "https:", "http:", 1),
		strings.Replace(minimal, "example.com", "user:password@example.com", 1),
		strings.Replace(minimal, "example.com", "example.com/path", 1),
		strings.Replace(minimal, "example.com", "example.com?token=hidden", 1),
		strings.Replace(minimal, `"token"`, `""`, 1),
		strings.Replace(minimal, `"it/a"`, `"it/a","it/a/nested"`, 1),
		strings.Replace(minimal, `"it/a"`, `"it/a","it/a"`, 1),
		strings.TrimSuffix(minimal, "}") + `,"collection_interval":"-1s"}`,
		strings.TrimSuffix(minimal, "}") + `,"expiration_field":"monitoring_id"}`,
	} {
		if _, err := load(input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
	for _, path := range []string{"it", "it/", "/it/a", "it//a", "it/./a", "it/../a", "it/%2e%2e", "it/dir?x", "it/dir#f", "it/a\\b"} {
		cfg.Paths = []string{path}
		if err := cfg.validate(); err == nil {
			t.Errorf("accepted path %q", path)
		}
	}
	if _, err := loadConfig("examples/config.json"); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidCA(t *testing.T) {
	if _, err := newOpenBao(config{CAFile: "examples/config.json"}); err == nil {
		t.Fatal("accepted invalid CA")
	}
}

//go:build integration

package main

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run against an isolated, in-memory OpenBao. Only the test fixture has
// administrative privileges. The exporter gets the example policy alone.
func TestOpenBaoIntegration(t *testing.T) {
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "docker", args...).Output()
		if err != nil {
			if e, ok := err.(*exec.ExitError); ok {
				t.Fatalf("docker %s: %v: %s", args[0], err, e.Stderr)
			}
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	box := docker("run", "--rm", "-d", "-p", "127.0.0.1::8200", "--entrypoint", "bao",
		"openbao/openbao:2.7.4", "server", "-dev", "-dev-tls", "-dev-tls-cert-dir=/tmp",
		"-dev-root-token-id=test-only", "-dev-listen-address=0.0.0.0:8200")
	defer docker("stop", box)
	args := []string{"exec", "-e", "BAO_TOKEN=test-only", "-e", "BAO_ADDR=https://127.0.0.1:8200", "-e", "BAO_CACERT=/tmp/vault-ca.pem", box, "bao"}
	for deadline := time.Now().Add(20 * time.Second); ; {
		if exec.CommandContext(t.Context(), "docker", append(args, "status")...).Run() == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("OpenBao did not become ready")
		}
		time.Sleep(200 * time.Millisecond)
	}
	bao := func(cmd ...string) string { return docker(append(args, cmd...)...) }
	cfg, err := loadConfig("examples/config.json")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg.Address = "https://" + docker("port", box, "8200/tcp")
	cfg.CAFile = filepath.Join(dir, "ca.pem")
	cfg.TokenFile = filepath.Join(dir, "token")
	docker("cp", box+":/tmp/vault-ca.pem", cfg.CAFile)
	docker("cp", "examples/policy.hcl", box+":/tmp/exporter.hcl")
	bao("secrets", "enable", "-path=it", "kv-v2")
	bao("policy", "write", "exporter", "/tmp/exporter.hcl")
	bao("kv", "put", "-mount=it", "certificates/sub/test", "value=fixture")
	bao("kv", "metadata", "put", "-mount=it", "-custom-metadata=monitoring_id=example",
		"-custom-metadata=expires_at=2030-01-01T00:00:00Z", "certificates/sub/test")
	token := bao("token", "create", "-no-default-policy", "-policy=exporter", "-field=token")
	if err := os.WriteFile(cfg.TokenFile, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	b, err := newOpenBao(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer b.client.CloseIdleConnections()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, cfg.Address+"/v1/it/data/certificates/sub/test", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Vault-Token", token)
	resp, err := b.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected secret access to be denied, got HTTP %d", resp.StatusCode)
	}

	c := newCollector(b)
	if err := c.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	s := c.latest.Load()
	if !s.success || s.credentials != 1 || s.expiries["example"] != 1893456000 {
		t.Fatalf("unexpected snapshot: %+v", s)
	}
}

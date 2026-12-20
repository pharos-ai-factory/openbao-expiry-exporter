package main

import (
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testCollector(t *testing.T, handler http.HandlerFunc) *collector {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	cfg := config{
		Address: server.URL, TokenFile: filepath.Join(dir, "token"), CAFile: filepath.Join(dir, "ca.crt"),
		ExpirationField: "expires_at", Paths: []string{"it/certificates"}, interval: time.Hour,
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(cfg.CAFile, cert, 0600); err != nil {
		t.Fatal(err)
	}
	b, err := newOpenBao(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.client.CloseIdleConnections)
	return newCollector(b)
}

func writeToken(t *testing.T, c *collector, token string) {
	t.Helper()
	if err := os.WriteFile(c.source.cfg.TokenFile, []byte(token+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRefuseUnexpectedResponses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"denied", 403, `{"errors":["private-value"]}`},
		{"redirect", 307, ""},
		{"unknown mount", 404, `{"errors":["no handler"]}`},
		{"invalid list", 200, `{"data":{}}`},
		{"invalid JSON", 200, "{invalid"},
		{"oversized", 200, strings.Repeat(" ", maxResponse) + `{"data":{"keys":[]}}`},
		{"traversal", 200, `{"data":{"keys":["../"]}}`},
		{"separator", 200, `{"data":{"keys":["a/b"]}}`},
		{"encoded", 200, `{"data":{"keys":["%2e%2e"]}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			c := testCollector(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Location", "/v1/it/data/test")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			writeToken(t, c, "private-value")
			err := c.refresh(t.Context())
			if err == nil || strings.Contains(err.Error(), "private-value") || strings.Contains(err.Error(), "certificates") {
				t.Errorf("expected a safe error, got %v", err)
			}
			if requests.Load() != 1 {
				t.Errorf("sent %d requests", requests.Load())
			}
			if c.latest.Load().success {
				t.Error("marked failed scan successful")
			}
		})
	}
}

func TestMissingToken(t *testing.T) {
	c := testCollector(t, func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected request") })
	if err := c.refresh(t.Context()); err == nil {
		t.Error("accepted missing token")
	}
	writeToken(t, c, "   ")
	if err := c.refresh(t.Context()); err == nil {
		t.Error("accepted blank token")
	}
}

func TestRecursionLimit(t *testing.T) {
	var requests atomic.Int32
	c := testCollector(t, func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) > maxDepth+1 {
			t.Error("exceeded recursion limit")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":{"keys":["sub/"]}}`)
	})
	writeToken(t, c, "fixture")
	if err := c.refresh(t.Context()); err == nil {
		t.Error("accepted excessive nesting")
	}
}

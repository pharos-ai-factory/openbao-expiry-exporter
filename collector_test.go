package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func scrape(t *testing.T, handler http.Handler, endpoint string, want int) string {
	t.Helper()
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, endpoint, nil))
	if res.Code != want {
		t.Fatalf("%s returned %d, want %d", endpoint, res.Code, want)
	}
	return res.Body.String()
}

func TestSnapshotLifecycle(t *testing.T) {
	var requests atomic.Int32
	c := testCollector(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		token := r.Header.Get("X-Vault-Token")
		switch r.Method + " " + r.URL.Path {
		case "LIST /v1/it/metadata/certificates/":
			switch token {
			case "first", "renewed":
				fmt.Fprint(w, `{"data":{"keys":["folder/"]}}`)
			case "partial":
				fmt.Fprint(w, `{"data":{"keys":["new","missing"]}}`)
			case "removed":
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"errors":[]}`)
			default:
				w.WriteHeader(http.StatusForbidden)
			}
		case "LIST /v1/it/metadata/certificates/folder/":
			fmt.Fprint(w, `{"data":{"keys":["private-name"]}}`)
		case "GET /v1/it/metadata/certificates/folder/private-name":
			year := 2030
			if token == "renewed" {
				year++
			}
			fmt.Fprintf(w, `{"data":{"custom_metadata":{"expires_at":"%d-01-01T02:00:00+02:00","monitoring_id":"example","owner":"private-owner"}}}`, year)
		case "GET /v1/it/metadata/certificates/new":
			fmt.Fprint(w, `{"data":{"custom_metadata":{"expires_at":"2031-01-01T00:00:00Z","monitoring_id":"new"}}}`)
		case "GET /v1/it/metadata/certificates/missing":
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"errors":[]}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusForbidden)
		}
	})
	handler := c.handler()
	scrape(t, handler, "/readyz", 503)
	scrape(t, handler, "/unknown", 404)
	check := func(expected ...string) {
		t.Helper()
		before := requests.Load()
		body := scrape(t, handler, "/metrics", 200)
		if requests.Load() != before {
			t.Fatal("scrape contacted OpenBao")
		}
		for _, line := range expected {
			if !strings.Contains(body, "\nopenbao_expiry_"+line+"\n") {
				t.Fatalf("missing %q in:\n%s", line, body)
			}
		}
		for _, s := range []string{"private-", "certificates", "folder/", `id="new"`} {
			if strings.Contains(body, s) {
				t.Fatalf("unexpected %q in scrape", s)
			}
		}
	}
	check("collection_success 0", "last_success_timestamp_seconds 0", "credentials 0")
	writeToken(t, c, "first")
	if err := c.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	scrape(t, handler, "/readyz", 200)
	first := c.latest.Load()
	if first.lastSuccess == 0 {
		t.Fatal("missing success time")
	}
	check("collection_success 1", "credentials 1", "metadata_errors 0", `timestamp_seconds{id="example"} 1.893456e+09`, `build_info{version="dev"} 1`)

	for _, token := range []string{"partial", "denied"} {
		writeToken(t, c, token)
		if err := c.refresh(t.Context()); err == nil {
			t.Fatal("expected scan failure")
		}
		check("collection_success 0", "credentials 1", `timestamp_seconds{id="example"} 1.893456e+09`)
		if c.latest.Load().lastSuccess != first.lastSuccess {
			t.Fatal("failure changed last success time")
		}
	}
	writeToken(t, c, "renewed")
	if err := c.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	check("collection_success 1", `timestamp_seconds{id="example"} 1.924992e+09`)
	writeToken(t, c, "removed")
	if err := c.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	check("collection_success 1", "credentials 0", "metadata_errors 0")
	if strings.Contains(scrape(t, handler, "/metrics", 200), `id="example"`) {
		t.Fatal("retained a deleted credential")
	}
}

func TestInvalidMetadata(t *testing.T) {
	c := testCollector(t, func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/v1/it/metadata/certificates/")
		if key == "" {
			fmt.Fprint(w, `{"data":{"keys":["missing","invalid","bad-id","same","same2","same3","ok"]}}`)
			return
		}
		if key == "missing" {
			fmt.Fprint(w, `{"data":{"custom_metadata":null}}`)
			return
		}
		id, date := key, "2030-01-01T00:00:00Z"
		switch key {
		case "invalid":
			date = "2030-02-31"
		case "bad-id":
			id = "a/b"
		case "same2", "same3":
			id = "same"
		}
		fmt.Fprintf(w, `{"data":{"custom_metadata":{"monitoring_id":%q,"valid_until":%q}}}`, id, date)
	})
	c.source.cfg.ExpirationField = "valid_until"
	writeToken(t, c, "ok")
	if err := c.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	s := c.latest.Load()
	if !s.success || s.credentials != 7 || len(s.expiries) != 1 || s.expiries["ok"] != 1893456000 {
		t.Fatalf("unexpected snapshot: %+v", s)
	}
	if !strings.Contains(scrape(t, c.handler(), "/metrics", 200), "openbao_expiry_metadata_errors 6\n") {
		t.Error("wrong invalid entry count")
	}
}

func TestScrapeDuringCollection(t *testing.T) {
	started := make(chan struct{})
	c := testCollector(t, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	})
	writeToken(t, c, "fixture")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); c.run(ctx) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("initial scan did not start")
	}
	scrape(t, c.handler(), "/metrics", 200)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("collection did not stop on cancellation")
	}
}

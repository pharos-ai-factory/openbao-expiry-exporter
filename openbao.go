package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	maxResponse = 4 << 20
	maxRequests = 10000
	maxDepth    = 32
)

type openBao struct {
	cfg    config
	client *http.Client
}

func newOpenBao(cfg config) (*openBao, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		roots := x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("cannot load CA certificates from ca_file")
		}
		tlsConfig.RootCAs = roots
	}
	return &openBao{
		cfg: cfg,
		client: &http.Client{
			Transport: &http.Transport{TLSClientConfig: tlsConfig, IdleConnTimeout: 90 * time.Second},
			Timeout:   15 * time.Second,
			// A redirect must never forward the token to another host or endpoint.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

type metadataResponse struct {
	Data *struct {
		Keys   []string          `json:"keys"`
		Custom map[string]string `json:"custom_metadata"`
	} `json:"data"`
	Errors []string `json:"errors"`
}

// Only the status code is safe to return. Transport errors and response bodies
// can include sensitive addresses, paths and metadata.
func (b *openBao) request(ctx context.Context, token, method, path string) (metadataResponse, error) {
	var result metadataResponse
	endpoint := b.cfg.Address + (&url.URL{Path: "/v1/" + path}).EscapedPath()
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return result, errors.New("invalid metadata request")
	}
	req.Header.Set("X-Vault-Token", token)
	resp, err := b.client.Do(req)
	if err != nil {
		return result, errors.New("OpenBao connection failed or timed out")
	}
	defer resp.Body.Close()
	emptyList := method == "LIST" && resp.StatusCode == http.StatusNotFound
	if resp.StatusCode != http.StatusOK && !emptyList {
		return result, fmt.Errorf("OpenBao returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(body) > maxResponse || json.Unmarshal(body, &result) != nil {
		return result, errors.New("invalid or oversized OpenBao response")
	}
	// OpenBao represents an empty directory as HTTP 404 with {"errors":[]}.
	if emptyList && result.Errors != nil && len(result.Errors) == 0 && result.Data == nil {
		return result, nil
	}
	if emptyList || len(result.Errors) != 0 || result.Data == nil || (method == "LIST" && result.Data.Keys == nil) {
		return result, errors.New("unexpected OpenBao metadata response")
	}
	return result, nil
}

func (b *openBao) scan(ctx context.Context, visit func(map[string]string)) error {
	raw, err := os.ReadFile(b.cfg.TokenFile)
	if err != nil || strings.TrimSpace(string(raw)) == "" {
		return errors.New("token file unavailable or empty")
	}
	token := strings.TrimSpace(string(raw))
	remaining := maxRequests
	var walk func(string, int) error
	walk = func(dir string, depth int) error {
		if depth > maxDepth || remaining == 0 {
			return errors.New("metadata scan limit exceeded")
		}
		remaining--
		list, err := b.request(ctx, token, "LIST", dir+"/")
		if err != nil || list.Data == nil {
			return err
		}
		for _, key := range list.Data.Keys {
			name, folder := strings.CutSuffix(key, "/")
			if !validSegment(name) {
				return errors.New("invalid child in metadata listing")
			}
			child := dir + "/" + name
			if folder {
				if err := walk(child, depth+1); err != nil {
					return err
				}
				continue
			}
			if remaining == 0 {
				return errors.New("metadata scan limit exceeded")
			}
			remaining--
			entry, err := b.request(ctx, token, http.MethodGet, child)
			if err != nil {
				return err
			}
			visit(entry.Data.Custom)
		}
		return nil
	}
	for _, p := range b.cfg.Paths {
		mount, dir, _ := strings.Cut(p, "/")
		if err := walk(mount+"/metadata/"+dir, 0); err != nil {
			return err
		}
	}
	return nil
}

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
)

type config struct {
	Address         string   `json:"openbao_address"`
	TokenFile       string   `json:"token_file"`
	CAFile          string   `json:"ca_file"`
	Listen          string   `json:"listen_address"`
	Interval        string   `json:"collection_interval"`
	ExpirationField string   `json:"expiration_field"`
	Paths           []string `json:"paths"`

	interval time.Duration
}

func loadConfig(filename string) (config, error) {
	cfg := config{
		Listen:          "127.0.0.1:9835",
		Interval:        "6h",
		ExpirationField: "expires_at",
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		return cfg, errors.New("cannot read configuration file")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF {
		return cfg, errors.New("expected a single JSON configuration with known fields")
	}
	err = cfg.validate()
	return cfg, err
}

func (cfg *config) validate() error {
	u, err := url.Parse(cfg.Address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || strings.ContainsAny(cfg.Address, "?#%") {
		return errors.New("openbao_address must be an HTTPS origin without a path, credentials, query or fragment")
	}
	cfg.Address = strings.TrimSuffix(cfg.Address, "/")
	if strings.TrimSpace(cfg.TokenFile) == "" {
		return errors.New("token_file is required")
	}
	if strings.TrimSpace(cfg.Listen) == "" {
		return errors.New("listen_address cannot be empty")
	}
	cfg.interval, err = time.ParseDuration(cfg.Interval)
	if err != nil || cfg.interval < time.Second {
		return errors.New("collection_interval must be a duration of at least 1s")
	}
	if !validSegment(cfg.ExpirationField) || cfg.ExpirationField == "monitoring_id" {
		return errors.New("invalid expiration_field")
	}
	if len(cfg.Paths) == 0 {
		return errors.New("at least one KV v2 path is required")
	}
	for i, p := range cfg.Paths {
		parts := strings.Split(p, "/")
		if len(parts) < 2 {
			return fmt.Errorf("paths[%d] must include a mount and a directory", i)
		}
		for _, part := range parts {
			if !validSegment(part) {
				return fmt.Errorf("invalid segment in paths[%d]", i)
			}
		}
		for _, other := range cfg.Paths[:i] {
			if p == other || strings.HasPrefix(p, other+"/") || strings.HasPrefix(other, p+"/") {
				return errors.New("configured paths overlap")
			}
		}
	}
	return nil
}

// Validate both configured segments and untrusted children returned by LIST.
// A child can never introduce another path component or an encoded separator.
func validSegment(s string) bool {
	return s != "" && s != "." && s != ".." && strings.TrimSpace(s) == s &&
		!strings.ContainsAny(s, "/\\%?#") && !strings.ContainsFunc(s, unicode.IsControl)
}

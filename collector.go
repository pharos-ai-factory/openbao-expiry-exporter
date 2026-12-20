package main

import (
	"context"
	"log/slog"
	"regexp"
	"sync/atomic"
	"time"
)

// Snapshots are immutable once published. Scrapes never wait for OpenBao.
type snapshot struct {
	expiries    map[string]int64
	credentials int
	success     bool
	lastSuccess int64
}

type collector struct {
	source *openBao
	latest atomic.Pointer[snapshot]
}

func newCollector(b *openBao) *collector {
	c := &collector{source: b}
	c.latest.Store(&snapshot{})
	return c
}

var validID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func (c *collector) refresh(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	next := snapshot{expiries: make(map[string]int64)}
	seen := make(map[string]bool)
	err := c.source.scan(ctx, func(metadata map[string]string) {
		next.credentials++
		id := metadata["monitoring_id"]
		if !validID.MatchString(id) {
			return
		}
		// Suppress every entry sharing an ID, even if only one date is valid.
		if seen[id] {
			delete(next.expiries, id)
			return
		}
		seen[id] = true
		expiry, err := time.Parse(time.RFC3339, metadata[c.source.cfg.ExpirationField])
		if err == nil {
			next.expiries[id] = expiry.Unix()
		}
	})
	if err != nil {
		previous := *c.latest.Load()
		previous.success = false
		c.latest.Store(&previous)
		return err
	}
	next.success = true
	next.lastSuccess = time.Now().Unix()
	c.latest.Store(&next)
	return nil
}

// Run one scan at a time. Retry transient failures sooner than the usual
// collection interval, including when the agent has yet to write its token.
func (c *collector) run(ctx context.Context) {
	interval := c.source.cfg.interval
	retry := 30 * time.Second
	for ctx.Err() == nil {
		delay := interval
		if err := c.refresh(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			delay = min(interval, retry)
			retry = min(2*retry, 5*time.Minute)
			slog.Warn("collection failed", "error", err, "retry_in", delay)
		} else {
			retry = 30 * time.Second
			s := c.latest.Load()
			slog.Info("collection complete", "credentials", s.credentials, "metadata_errors", s.credentials-len(s.expiries))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

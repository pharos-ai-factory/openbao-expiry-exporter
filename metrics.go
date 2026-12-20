package main

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var version = "dev"

var (
	expiryTimestamp   = prometheus.NewDesc("openbao_expiry_timestamp_seconds", "Credential expiry as a Unix timestamp.", []string{"id"}, nil)
	credentials       = prometheus.NewDesc("openbao_expiry_credentials", "Entries found in the last complete scan.", nil, nil)
	metadataErrors    = prometheus.NewDesc("openbao_expiry_metadata_errors", "Entries without a valid expiry and unique monitoring ID in the last complete scan.", nil, nil)
	collectionSuccess = prometheus.NewDesc("openbao_expiry_collection_success", "Whether the last scan completed successfully.", nil, nil)
	lastSuccess       = prometheus.NewDesc("openbao_expiry_last_success_timestamp_seconds", "Unix timestamp of the last complete scan, or zero before the first success.", nil, nil)
	buildInfo         = prometheus.NewDesc("openbao_expiry_build_info", "Exporter build information.", []string{"version"}, nil)
)

func (c *collector) Describe(ch chan<- *prometheus.Desc) {
	ch <- expiryTimestamp
	ch <- credentials
	ch <- metadataErrors
	ch <- collectionSuccess
	ch <- lastSuccess
	ch <- buildInfo
}

func (c *collector) Collect(ch chan<- prometheus.Metric) {
	s := c.latest.Load()
	for id, expiry := range s.expiries {
		ch <- prometheus.MustNewConstMetric(expiryTimestamp, prometheus.GaugeValue, float64(expiry), id)
	}
	var success float64
	if s.success {
		success = 1
	}
	ch <- prometheus.MustNewConstMetric(credentials, prometheus.GaugeValue, float64(s.credentials))
	ch <- prometheus.MustNewConstMetric(metadataErrors, prometheus.GaugeValue, float64(s.credentials-len(s.expiries)))
	ch <- prometheus.MustNewConstMetric(collectionSuccess, prometheus.GaugeValue, success)
	ch <- prometheus.MustNewConstMetric(lastSuccess, prometheus.GaugeValue, float64(s.lastSuccess))
	ch <- prometheus.MustNewConstMetric(buildInfo, prometheus.GaugeValue, 1, version)
}

func (c *collector) handler() http.Handler {
	registry := prometheus.NewRegistry()
	registry.MustRegister(c)
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if c.latest.Load().lastSuccess == 0 {
			http.Error(w, "awaiting first complete scan", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	return mux
}

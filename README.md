# OpenBao Expiry Exporter

A read-only Prometheus exporter for expiry dates in [OpenBao KV v2](https://openbao.org/api-docs/secret/kv/kv-v2/) custom metadata. Use it to track certificates, API tokens and other credentials that people or external systems renew.

The exporter scans metadata on a schedule and serves the latest complete inventory from memory. Prometheus scrapes never contact OpenBao. The exporter has no need to read secret values or write to OpenBao.

## Try it locally

With Go 1.27.5 or later and Docker running, run the integration test from the repository root.

```sh
go test -tags integration -run TestOpenBaoIntegration -v
```

The test starts a temporary OpenBao server with TLS, creates a test entry and applies the [example policy](examples/policy.hcl). It verifies that the exporter can read the expiry and that the same token gets HTTP 403 for the secret value. The test removes the server when it finishes.

## Monitor an existing KV v2 mount

1. Set two custom metadata fields on each entry you want to monitor. For example, a certificate could have these fields.

   ```json
   {
     "monitoring_id": "gateway-tls",
     "expires_at": "2030-01-01T00:00:00Z"
   }
   ```

   Choose a unique, non-sensitive ID across all monitored directories. It appears in metrics and alerts. Use 1–64 ASCII letters, digits, dots, underscores or hyphens, starting with a letter or digit. Supply the timestamp in RFC 3339 format with a time zone. Expiry is recorded on the key, independently of individual secret versions.

2. Adapt the [policy](examples/policy.hcl) to your mount and directories. Use a dedicated OpenBao Agent identity with only `list` and `read` on the required metadata paths. Configure the agent to write a token file readable by the exporter.

3. Copy [examples/config.json](examples/config.json) to `config.json` and edit it for your environment.

   | Setting | Meaning |
   | --- | --- |
   | `openbao_address` | Required HTTPS origin, for example `https://openbao.example.com:8200`. Redirects are rejected. |
   | `token_file` | Required path to the agent's token file. The exporter reads it at the start of every scan. |
   | `paths` | Required list of disjoint directories in `mount/directory` form. The first segment names the mount. Subdirectories are scanned recursively. Omit leading and trailing slashes. |
   | `ca_file` | Optional PEM trust bundle. Omit it to use the system trust store. |
   | `listen_address` | HTTP listener. Defaults to `127.0.0.1:9835`. |
   | `collection_interval` | Time between a completed scan and the next scan. Defaults to `6h`, minimum `1s`. |
   | `expiration_field` | Custom metadata field for the timestamp. Defaults to `expires_at`. |

4. Build and start the exporter.

   ```sh
   go build -o openbao-expiry-exporter .
   ./openbao-expiry-exporter -config config.json
   ```

5. Check the first collection from a second terminal.

   ```sh
   curl -fsS http://127.0.0.1:9835/readyz
   curl -fsS http://127.0.0.1:9835/metrics
   ```

Keep the HTTP listener on a trusted network. It has no authentication or TLS. Restart the process after changing configuration or the CA bundle.

## Prometheus

For a Prometheus server on the same host, add this job under `scrape_configs`.

```yaml
- job_name: openbao-expiry
  static_configs:
    - targets: ["127.0.0.1:9835"]
```

All six metrics are gauges.

| Metric | Meaning |
| --- | --- |
| `openbao_expiry_timestamp_seconds{id="gateway-tls"}` | Expiry in Unix seconds for one valid entry |
| `openbao_expiry_credentials` | Total entries in the last complete inventory, including invalid entries |
| `openbao_expiry_metadata_errors` | Entries with a missing or invalid field or a duplicate ID |
| `openbao_expiry_collection_success` | 1 if the latest scan completed, otherwise 0 |
| `openbao_expiry_last_success_timestamp_seconds` | Unix time of the last complete scan, initially 0 |
| `openbao_expiry_build_info{version="dev"}` | Build version, with a value of 1 |

Use this PromQL query to display the number of days remaining.

```promql
(openbao_expiry_timestamp_seconds - time()) / 86400
```

Load [examples/alerts.yml](examples/alerts.yml) through Prometheus `rule_files`. Adjust the 30-day warning window and 13-hour freshness threshold to match your renewal process and collection interval. Route notifications through Alertmanager.

### How to interpret failures

- A scan starts immediately. `/metrics` remains available while collection runs. `/readyz` returns HTTP 503 until the first complete scan, then HTTP 200 while an inventory is available.
- Entries with invalid metadata contribute to the error count. When IDs collide, all entries sharing that ID are excluded from the expiry series. A completed scan replaces the inventory, removing series for deleted entries.
- A failed request discards the partial scan and sets collection success to 0. The previous inventory and its timestamp remain available. Retries start after 30 seconds and double up to the smaller of five minutes and the configured interval.
- OpenBao reports an empty directory as a `LIST` response with HTTP 404 and an empty errors array. This counts as an empty directory. Check the inventory count when adding a path.
- Scans run serially with a five-minute deadline, a 15-second request timeout, a 4 MiB response limit, up to 10,000 requests and at most 32 directory levels below each configured root. Exceeding a limit fails the scan.

## Releases

[GitHub releases](https://github.com/pharos-ai-factory/openbao-expiry-exporter/releases) include Linux AMD64 and ARM64 binaries, `SHA256SUMS` and the multi-platform image digest. Use the digest from the release notes to pin a deployment.

```sh
docker pull ghcr.io/pharos-ai-factory/openbao-expiry-exporter:v0.1.0
```

To publish a release, push a new `vMAJOR.MINOR.PATCH` tag on a commit from `main`. The [release workflow](.github/workflows/release.yml) reruns CI, publishes one versioned image with a software bill of materials, attests its digest and extracts both binaries from that image. It leaves existing version tags intact.

## Local container build

```sh
docker build -t openbao-expiry-exporter:local .
```

The image runs as UID and GID 65532 and reads `/etc/exporter/config.json`. Mount the configuration, CA bundle if required and agent token directory read-only. Mounting the directory lets the exporter see token files replaced during rotation. For a container on an isolated monitoring network, set `listen_address` to `0.0.0.0:9835` and limit access to Prometheus.

## Development

```sh
go test -race ./...
go vet -tags integration ./...
go test -race -tags integration ./...  # requires Docker
```

Keep deployment settings and credentials out of this repository. Use fictitious data in examples, tests and issues.

## Licence

[Apache License 2.0](LICENSE).

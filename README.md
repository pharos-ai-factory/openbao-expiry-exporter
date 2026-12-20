# OpenBao Expiry Exporter

A lightweight Prometheus exporter for expiry dates stored in OpenBao KV v2 custom metadata.

**Status** · Initial design. This repository contains the Go module and a [proposed configuration](examples/config.json). The exporter is still to be implemented.

## How it will work

1. Read a token from a file maintained by OpenBao Agent.
2. List the configured KV v2 paths and read the `expires_at` field from each entry’s custom metadata.
3. Expose expiry timestamps, inventory counts, metadata errors and collection health at `/metrics`.

The exporter will only need permission to list and read metadata. Secret values, renewals and persistent storage are outside its scope. Prometheus evaluates alert rules and Alertmanager handles notifications.

## Development

Keep the implementation small. Use the Go standard library for HTTP, configuration, scheduling and logging, and the official Prometheus Go client for metrics.

Use fictitious paths and addresses in examples, tests and issues. Keep deployment settings and credentials out of this repository.

## Licence

[Apache License 2.0](LICENSE).

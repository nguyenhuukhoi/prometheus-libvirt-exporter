# Prometheus Libvirt Exporter 1.3.0

This version adds optional Ceph RBD usage metrics, guest swap counters
and authenticated scraping. It also batches libvirt queries and reports
partial collection failures. Existing installations can continue to use
plain HTTP and collect libvirt metrics without Ceph.

Use `--check-config` to test libvirt and optional Ceph and web settings
as the service account before starting the exporter. The repository
includes a [Linux installer](README.md#check-access-and-install-on-a-linux-compute)
with two deployment modes. Choose `--systemd` or `--docker`. Both
automatically detect Kolla UID/GID and support `--check-only` with
`--ceph-config`. Docker uses a local image and systemd uses a host binary.
Explicit numeric overrides now require both `--uid` and `--gid`.

Ceph diagnostics now identify common CLI failures without printing raw
stderr. Startup checks file access and `--check-config` checks the client
section in explicit keyrings. Repeated errors are grouped per cluster scan.
[RBD metric labels](docs/ceph-rbd.md#rbd-metric-labels) and failure counts
are unchanged.

Rerun `install.sh --systemd` for a [binary upgrade](docs/ceph-rbd.md#upgrade-an-existing-systemd-service).
It checks the candidate with the current unit arguments, preserves the
unit and restores the previous binary if restart or verification fails.
The Docker installer still requires manual replacement of existing containers.

## Before upgrading

| Check | Action |
| --- | --- |
| Systemd port | The packaged service moves from `9180` to `9000`. Update Prometheus and firewall rules together, or keep `--web.listen-address=:9180` in a systemd override. |
| Service account | The packaged unit runs as an unprivileged dynamic user. Verify access to the read-only libvirt socket. On Kolla hosts that require stable IDs, follow the [service account instructions](README.md#check-access-and-install-on-a-linux-compute). |
| Dashboard filters | The paused domain's `stateDesc` now reads `the domain is paused`. Update filters that match the previous description exactly. Unsupported statistics may be absent. |
| Log ingestion | The default format changes from JSON to logfmt. Set `--log.format=json` for JSON output and check field mappings in your log pipeline. |
| HTTP timeouts | The header timeout remains 5 seconds. The new server drops the previous 10-second read, 45-second write and 60-second idle limits. Configure a reverse proxy if you rely on those limits. The libvirt socket still has a 30-second deadline after connection. |

Run `systemctl cat prometheus-libvirt-exporter` to check for older units
or overrides that take precedence over the packaged unit.

## Collection and dashboards

### Libvirt

The exporter runs two concurrent batches for host-wide domain statistics
and falls back to individual RPCs when needed. It reads domain XML on
each scrape to pick up changes in instance metadata. A failed operation
can leave other domains' metrics available.

Monitor `libvirt_exporter_scrape_success` alongside Prometheus `up`.
An HTTP 200 can include partial results. Use
`libvirt_exporter_scrape_errors` and `libvirt_exporter_scrape_duration_seconds`
to investigate failures and slow scrapes. `libvirt_exporter_build_info`
identifies the running build.

### Guest swap

After at least two successful scrapes, use the new counters for swap
throughput in bytes per second.

```promql
rate(libvirt_domain_stat_memory_swap_in_bytes_total[5m])
rate(libvirt_domain_stat_memory_swap_out_bytes_total[5m])
```

The legacy `_bytes` gauges remain available. Use one series per direction
to avoid double counting.

### Ceph RBD

Enable `--collector.ceph-rbd` to collect provisioned and used bytes for
RBD disks attached to active domains. The collector runs asynchronously
and caches results. It requires the host-side `rbd` CLI and read access
to the relevant pools. No guest agent is required.

Usage includes snapshots and excludes replication overhead. It can
exceed the provisioned size and differ from guest filesystem usage.
Check refresh timestamps, errors and skipped images separately. Images
without valid fast-diff are skipped. See the [Ceph RBD guide](docs/ceph-rbd.md)
for permissions, verification and PromQL.

For [multiple clusters](docs/ceph-rbd.md#multiple-ceph-clusters), use
`--ceph.config.file` with a Ceph configuration and credentials per backend.
The exporter discovers monitors from each configuration at startup with
`ceph-conf`. A per-cluster `monitors` list overrides discovery.
Disks are matched individually. Include `ceph_cluster` in dashboard
grouping and alert on `libvirt_domain_rbd_routing_errors > 0`. The
original single-cluster flags retain their existing metric labels.

## Web server and authentication

The exporter now uses Prometheus exporter-toolkit bootstrap. Configure
Basic Auth over HTTPS or mutual TLS with the same `--web.config.file`
format as Node Exporter. Authentication also covers the landing page
and probes. Without the flag, HTTP remains unauthenticated.

- `--web.max-requests=40` limits simultaneous metrics requests per
  exporter. One scrape covers all domains on that compute. Excess
  requests receive HTTP 503. Set the limit to zero to disable it.
- `/-/healthy` and `/-/ready` check the web server. Verify libvirt and
  Ceph collection separately.
- `--web.disable-exporter-metrics` hides Go, process and Prometheus
  HTTP metrics while retaining the `libvirt_*` series.
- Profiling is off by default. Enable `--web.enable-pprof` only on a
  restricted listener during diagnostics.

See the [web configuration guide](docs/web-config.md) for password
rotation, certificates and Prometheus scrape settings.

## Rollout and rollback

1. Save the current binary, service overrides and scrape configuration.
   Record domain counts and labels before upgrading one compute.
2. Replace the exporter on that compute and check the same target.
   Confirm `libvirt_exporter_scrape_success == 1`. If using RBD, wait
   for a refresh and verify a sample against Ceph.
3. Switch the service and Prometheus target together. Check `up == 1`,
   scrape duration and dashboard queries before upgrading more hosts.
4. To roll back, restore the saved binary, service and scrape settings
   together. Revert any dashboards that depend on the new counters.

## Builds

The project uses vendored dependencies and GoReleaser v2 for Linux
amd64 and arm64 archives and DEB, RPM and APK packages. CI covers Go
1.26 and 1.27. The non-root Docker `ceph` target now defaults to Squid
(19.x). To retain Reef (18.x), build with `--build-arg CEPH_RELEASE=reef`.
Tentacle (20.x) is also available. Optionally pin `CEPH_VERSION` to a
published client or package version. With `CEPH_SOURCE=official`, the
exporter runs on the upstream Ceph image from Quay.io and verifies
the requested client version (default 20.2.5). The default source remains
`distro`. See the [build examples](docs/ceph-rbd.md#1-select-and-check-one-image).

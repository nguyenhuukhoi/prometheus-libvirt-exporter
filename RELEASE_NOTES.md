# Prometheus Libvirt Exporter 1.3.0

**English** | [Tiếng Việt](RELEASE_NOTES.vi.md)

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

Both Docker images now include a [health check](docs/install-docker.md#docker-health-check)
for the web listener and libvirt. Recreate existing containers with the
updated image. For manual deployments with TLS or Basic Auth, add
`--env LIBVIRT_HEALTH_MODE=tcp` before the image name.
Explicit numeric overrides now require both `--uid` and `--gid`.

Ceph diagnostics now identify common CLI failures without printing raw
stderr. For explicit keyrings, `--check-config` looks for the configured
`[client.ID]` section. Seeing that section does not prove that the Ceph client
can read the key or open a disk. The check tries `rbd info` on at most one
eligible disk per cluster. Verify [the full scan](docs/rbd-metrics.md#verify-collection)
after startup, including failed and skipped attachments.

Choose the upgrade path that matches the running installation.

| Existing installation | Upgrade path |
| --- | --- |
| Static systemd unit running the binary in `/opt/prometheus-libvirt-exporter` | [Check and upgrade the binary](docs/install-systemd.md#upgrade-an-existing-systemd-service). The installer keeps the unit arguments. |
| Packaged systemd unit running the binary in `/usr/bin` | Use your package manager and check any local overrides. |
| Docker container | [Check the new image before replacing the container](docs/install-docker.md#b4b-manual-installation). Keep the old container for rollback. |

## Before upgrading

| Check | Action |
| --- | --- |
| Systemd port | The packaged service moves from `9180` to `9000`. Update Prometheus and firewall rules together, or keep `--web.listen-address=:9180` in a systemd override. |
| Service account | The packaged unit runs as an unprivileged dynamic user. Verify access to the read-only libvirt socket. On Kolla hosts that require stable IDs, follow the [service account instructions](README.md#check-access-and-install-on-a-linux-compute). |
| Dashboard filters | The paused domain's `stateDesc` now reads `the domain is paused`. Update filters that match the previous description exactly. Unsupported statistics may be absent. |
| Log ingestion | The default format changes from JSON to logfmt. Set `--log.format=json` for JSON output and check field mappings in your log pipeline. |
| HTTP timeouts | The header timeout remains 5 seconds. The new server drops the previous 10-second read, 45-second write and 60-second idle limits. Configure a reverse proxy if you rely on those limits. The exporter still closes its libvirt connection after 30 seconds. |

Run `systemctl cat prometheus-libvirt-exporter` to check for older units
or overrides that take precedence over the packaged unit.

## Fixes

- A VM whose QEMU process stopped answering could block scrapes forever. After
  40 scrapes the exporter returned HTTP 503 until restarted and each blocked
  scrape kept a CPU busy. Scrapes now end and the other VMs are still
  collected. See [collection health](README.md#scrape-health).
- The Docker examples and `install.sh --docker` mount the `/run/libvirt`
  directory. A mount of the socket file stopped working when libvirt restarted.
  Recreate existing containers to apply this.
- With the single-cluster flags, disks of VMs that left the compute no longer
  keep their RBD samples until the next scan.
- A scan stops querying a pool after three `rbd info` timeouts in a row.
- DEB and RPM upgrades restart a running service.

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
RBD disks attached to active domains. No guest agent is required.
Install the `rbd` CLI on the compute for systemd, or use a Ceph-enabled
exporter image for Docker. The first scrape starts a background scan.
Each exporter keeps the last completed results in memory. Restarting it
clears that cache. [Refresh timing](docs/rbd-metrics.md#how-refresh-intervals-work)
is independent of how often Prometheus requests metrics.

Usage includes snapshots and excludes replication overhead. It can
exceed the provisioned size and differ from guest filesystem usage.
Check refresh timestamps, errors and skipped images separately. Images
without valid fast-diff are skipped. See the [Ceph RBD guide](docs/ceph-rbd.md)
for permissions, verification and PromQL.

For [multiple clusters](docs/rbd-metrics.md#multiple-ceph-clusters), use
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

1. Pick one compute. [Save its current settings](docs/ceph-rbd.md#before-changing-an-existing-installation)
   and record the working scrape URL, VM count and a sample of the metrics.
2. Check the new binary or image before replacing the running exporter.
   If the check fails, keep the existing exporter running.
3. Start the new version and update the Prometheus target if its URL or
   credentials changed. Confirm `up == 1` and `libvirt_exporter_scrape_success == 1`.
   With Ceph enabled, verify a disk after the first completed scan.
4. Compare the results with the saved sample before upgrading other computes.
   If checks fail, follow [rollback for systemd or Docker](docs/troubleshooting.md#restore-the-previous-exporter)
   and restore any affected Prometheus and dashboard settings.

## Builds

The project uses vendored dependencies and GoReleaser v2 for Linux
amd64 and arm64 archives and DEB, RPM and APK packages. CI covers Go
1.26 and 1.27. The non-root Docker `ceph` target now defaults to Squid
(19.x) from Ubuntu 24.04. For Reef (18.x), build with
`--build-arg BASE_IMAGE=debian:trixie-slim`. Set `CEPH_VERSION` for an exact
client. When the base image does not offer it, the build installs the packages
that Ceph publishes on `download.ceph.com`. `docker/build.sh` builds, tags and
pushes the image. The [Ansible role](deploy/ansible/README.md) deploys it to many
computes. See the [build examples](docs/install-docker.md#1-select-and-check-one-image).

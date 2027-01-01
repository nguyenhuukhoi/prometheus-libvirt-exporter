# prometheus-libvirt-exporter

**English** | [Tiếng Việt](README.vi.md)

> This project is a fork of
> [zhangjianweibj/prometheus-libvirt-exporter](https://github.com/zhangjianweibj/prometheus-libvirt-exporter)
> (MIT License) and is maintained separately.
>
> Added in this fork: per-vCPU scheduler metrics (delay, wait, time) and the
> `libvirt_domain_stat_memory_disk_caches_bytes` metric, plus optional
> [Ceph RBD usage monitoring](docs/ceph-rbd.md).

The exporter serves Prometheus metrics at `/metrics` on port 9000. It uses
the read-only libvirt socket by default. Restrict network access to your
monitoring system because labels include tenant names and identifiers.

## Choose where to start

| What do you want to do? | Start here |
| --- | --- |
| Monitor VMs and Ceph disks from Docker | [Docker on the compute](docs/install-docker.md#option-b-docker). A registry image is enough for manual setup. |
| Monitor VMs and Ceph disks from a host service | [Systemd on the compute](docs/install-systemd.md#option-a-systemd) |
| Deploy the container to many computes | [Ansible role](deploy/ansible/README.md) |
| Install without Ceph | [Build a binary](#build-and-run) or [use a Docker image](#check-access-and-install-on-a-linux-compute) |
| Upgrade a running exporter | [Release notes](RELEASE_NOTES.md) and [save a rollback copy](docs/ceph-rbd.md#before-changing-an-existing-installation) |
| Add a password or TLS | [Protect the endpoint](docs/web-config.md) |

Run one exporter per compute. With Kolla, libvirt stays in `nova_libvirt`
whether the exporter runs on the host or in its own container.

## Build and run

Use Git and Go 1.26 or 1.27 on Linux. All Go dependencies are vendored.
Replace `BRANCH_OR_TAG` with the branch or tag you want to build.

```sh
git clone -b BRANCH_OR_TAG \
  https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter
```

Build the whole package from the repository root. The linker embeds the
short Git commit ID so you can identify the deployed binary.

```sh
CGO_ENABLED=0 go build -trimpath -mod=vendor \
  -ldflags="-s -w -X main.revision=$(git rev-parse --short HEAD)" \
  -o prometheus-libvirt-exporter .
```

Check that the binary runs. The output includes its version and Git revision.

```sh
./prometheus-libvirt-exporter --version
```

The optional test `go test -mod=vendor -race ./...` requires cgo
and a C compiler on Linux.

**Optional local test.** If port 9000 is free, run this as a user allowed
to read libvirt. In another terminal on the same compute, open
`http://127.0.0.1:9000/metrics` and look for
`libvirt_exporter_scrape_success 1`. Press Ctrl+C before installing a service.

```sh
./prometheus-libvirt-exporter --web.listen-address=127.0.0.1:9000
```

`:9000` listens on all interfaces. Restrict TCP port 9000 to trusted
scrapers, or bind to the compute's management IP only. In Prometheus,
use the compute's reachable IP or DNS name, for example
`compute01.example.org:9000`. Binding to `127.0.0.1:9000` allows only
local connections. See [remote scrape verification](docs/rbd-metrics.md#prometheus-and-dashboards).

For snapshot packages, use GoReleaser v2 with
`goreleaser release --snapshot --clean`. This builds Linux
amd64 and arm64 archives, DEB, RPM and APK packages. The executable and packaged systemd
service now default to port 9000. If upgrading a package that listened
on 9180, preserve the old port with an ExecStart override or migrate the
Prometheus target first. Check `systemctl cat prometheus-libvirt-exporter`
for an older unit in /etc that may shadow the unit in /usr/lib.

**Package or installer?** The packaged systemd unit runs the binary in
`/usr/bin` with `DynamicUser=yes`. The installer below uses a static
account and a binary in `/opt`. Update a packaged installation with
your package manager. The package restarts a running service on upgrade and
leaves a stopped service stopped. If Kolla requires stable IDs for a packaged unit,
[prepare the host account](docs/install-systemd.md#a2a-kolla-with-nova_libvirt)
and set `DynamicUser=no` in a systemd override for that account.

The exporter only needs read access to libvirt. Even when the socket is
writable by everyone, [Polkit can still check access](docs/troubleshooting.md#missing-libvirt-monitor-action-on-kolla).
Keep the exporter account out of the Docker group.

### Check access and install on a Linux compute

Run `install.sh` on the compute host. It looks for `nova_libvirt` in Docker,
then Podman. If neither lookup succeeds, it assumes native libvirt.
For a new installation, restrict TCP port 9000 to trusted scrapers first.
The examples below start a service on all interfaces. Choose **one**.
For Ceph, go directly to the [Ceph guide](docs/ceph-rbd.md) before starting.

| Libvirt | Exporter | How the installer selects a user |
| --- | --- | --- |
| Native | `--systemd` | Uses the local `libvirt-exporter` account or creates it on first install |
| Native | `--docker` | Uses the local account's numeric UID and primary GID, creating the account on first install if needed |
| Kolla | `--systemd` | Reads both IDs from `prometheus` inside `nova_libvirt` and creates a matching account and group if free |
| Kolla | `--docker` | Passes both IDs directly to Docker without creating a host user |

Kolla [defaults to UID:GID `42472:42472`](https://github.com/openstack/kolla/blob/master/kolla/common/users.py#L264-L267)
for `prometheus`. The installer reads the actual IDs from `nova_libvirt`
so custom images can use different values.

**Systemd** requires the built binary in the current directory or
`--binary PATH`. The check stages a temporary copy under /opt so the
service user can run it even if the checkout is under /root.

```sh
# Install the binary and start the service on the compute.
sudo ./install.sh --systemd
```

**Docker** requires a local image. Build it as shown below, or pull an image first and
pass `--image REPOSITORY:TAG`. The image must support `--check-config`. No host
exporter binary is needed. Behind a proxy, see the [Docker guide](docs/install-docker.md#with-a-proxy).

```bash
# Without Ceph
sudo docker build --network=host -f docker/Dockerfile -t prometheus-libvirt-exporter:local .
# With the Ceph tools
sudo docker build --network=host -f docker/Dockerfile --target ceph -t prometheus-libvirt-exporter:local-ceph .
```

```sh
# Start one container with host networking and the read-only socket.
sudo ./install.sh --docker
```

Both Docker images include a [health check](docs/install-docker.md#docker-health-check).
Run `sudo docker ps` to see the status. Every 30 seconds the container
checks the web listener and requests the hostname from libvirt. It never
scrapes VM metrics or runs RBD commands. With `--web-config`, the installer
uses a TCP connection for the web check.

**Check access without starting a service.** Add `--check-only` to the
command you chose. This runs the candidate binary or a temporary container
without opening a port. If the mode needs a host account, create it first.
The installer repeats the check during installation.

| Deployment | Check command for libvirt alone |
| --- | --- |
| Systemd | `sudo ./install.sh --systemd --check-only` |
| Docker with a local image | `sudo ./install.sh --docker --image "$image" --check-only` |

For Docker, set `image` to the local tag or digest first. For Ceph, add
`--ceph-config /etc/libvirt-exporter/clusters.yml` to both the check and
installation commands. Without `--image`, the script selects
`prometheus-libvirt-exporter:local-ceph` when that file is specified.
See [systemd setup](docs/install-systemd.md#option-a-systemd) or
[Docker setup](docs/install-docker.md#option-b-docker) for the required files.

- Use `--runtime host|docker|podman` to specify where **libvirt** runs.
  For example, `--docker --runtime podman` runs the exporter with Docker
  and queries a Kolla daemon in Podman. Override `--container nova_libvirt`
  or `--socket /run/libvirt/libvirt-sock-ro` for different names.
- Check [Kolla ID ownership](docs/install-systemd.md#2-select-the-service-account) before
  installing. Both IDs must be recognized by libvirt. For remapped
  namespaces verify the mapping yourself. Use `--uid N --gid N` together
  for an explicit pair. Docker passes that pair directly. Use `--user NAME`
  to select a host account when required. Existing IDs and Polkit rules
  are never changed. New accounts or groups remain after a failed check.
- Add `--web-config /etc/libvirt-exporter/web.yml` for [TLS or authentication](docs/web-config.md).
  Docker mounts the dedicated /etc/libvirt-exporter tree read-only when
  either config flag is present. Keep all referenced files there and
  exclude unrelated secrets.
- Rerun [`--systemd`](docs/install-systemd.md#upgrade-an-existing-systemd-service)
  to upgrade the binary under /opt. The script preserves the existing
  unit and its arguments, saves a backup and restores it if startup or
  health checks fail. Omit config flags to inherit the unit's settings.
  Upgrade existing Docker containers manually.
- The script checks the listener and plain HTTP scrape. With a web
  config it checks the listener only. Verify authenticated metrics separately.

To check an installed binary directly, use the same flags as the service.

```sh
sudo -u libvirt-exporter /opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter \
  --check-config --libvirt.uri=/run/libvirt/libvirt-sock-ro
```

`--check-config` exits without binding a port. It validates web settings,
connects to libvirt and lists domains. With Ceph enabled it also checks
configuration files, explicit keyrings, monitor routing and runs
`rbd info` on at most one eligible active disk per cluster. Failures return
a nonzero exit status. If no eligible image was available, verify access
once a disk is attached. Always verify a full scrape and Ceph collection
after starting the service because the check skips `rbd du`.

## Authentication and TLS

Use [`--web.config.file`](docs/web-config.md) for the same exporter-toolkit
web configuration used by Node Exporter. It covers the landing page and
metrics, including a custom `--web.telemetry-path`. Without the flag, the
existing HTTP endpoint remains available without authentication.

## Scrape health

See [Metrics](#metrics) for the four `libvirt_exporter_*` gauges.

The exporter reads the hostname once and requests state, CPU, memory, network and disk
statistics in two concurrent batches. It joins records by UUID and device target, with
individual RPCs as fallback. Missing or unsupported counters are omitted.
The batch uses CPU time in nanoseconds from domstats. Domain XML is read on every scrape to capture metadata changes.
Compare `libvirt_domains_number` with the number of state samples to
identify domains lost during collection. Check RBD health separately.
A scrape closes its libvirt connection after 30 seconds at the latest.

If the QEMU process of one VM stops answering, the exporter keeps collecting
the others. The first scrape waits about 4 seconds for the batch, plus 20 ms
per VM, and 2 seconds for the affected VM. Later scrapes skip it and check
it again every minute. `libvirt_exporter_scrape_success` is 0 and the log
names the VM until libvirt can read all of its statistics. When several VMs
freeze together, the first scrapes can take longer and omit more data.

See the
[web server settings](docs/web-config.md#web-server-settings) for HTTP
timeouts and request limits. Keep the Prometheus scrape timeout below the scrape
interval. The paused state description no longer assumes a user request.

## Guest swap rates

Use the cumulative byte counters for swap throughput in bytes per second.

```promql
rate(libvirt_domain_stat_memory_swap_in_bytes_total[5m])
rate(libvirt_domain_stat_memory_swap_out_bytes_total[5m])
```

Both counters use the existing domain labels. The legacy gauges ending
in `_bytes` remain available for older dashboards. Select one metric per
direction to avoid double counting. A missing guest statistic is omitted.
Allow at least two scrapes after upgrading before switching rate queries.

## Optional Ceph RBD collector

Run one exporter per compute. Choose [install on the host](docs/install-systemd.md#option-a-systemd),
[deploy with Docker](docs/install-docker.md#option-b-docker) or
[upgrade an existing service](docs/install-systemd.md#upgrade-an-existing-systemd-service).
Each path includes its own checks.

Ceph collection is optional. It works alongside the normal VM metrics
without installing anything in the guest. The exporter needs a read-only
Ceph client, its keyring and the Ceph command-line tools. For systemd,
install `ceph-common` on the host. For Docker, use the `ceph` build target.
The default scratch image has no Ceph tools.

| Docker build choice | Result |
| --- | --- |
| [Distribution packages](docs/install-docker.md#distribution-packages) | Defaults to Squid from Ubuntu 24.04. Select another series with `BASE_IMAGE`. |
| [Official Ceph](docs/install-docker.md#official-ceph) | Use `--build-arg CEPH_VERSION=20.2.6` for an exact upstream client from `download.ceph.com`. |

**Existing single-cluster installations only.** The following example
runs the binary directly. Replace the paths, client ID and pools before
use. If you followed the YAML guide, skip this example.

```sh
./prometheus-libvirt-exporter \
  --collector.ceph-rbd \
  --ceph.conf=/etc/ceph/ceph.conf \
  --ceph.user=metrics \
  --ceph.keyring=/etc/ceph/ceph.client.metrics.keyring \
  --ceph.pools=volumes,vms \
  --ceph.refresh-interval=10m \
  --ceph.timeout=20s
```

Use the client ID without the `client.` prefix. Omit `--ceph.keyring` for
Ceph's default lookup. Set the pool list to match your deployment. An empty
list permits all accessible pools.

**YAML works for one or more clusters.** Pass `--collector.ceph-rbd`
and `--ceph.config.file=/etc/libvirt-exporter/clusters.yml` together.
Remove the individual Ceph settings above when using YAML. The exporter
reads the monitors from each config with `ceph-conf` unless you supply
`monitors`. See [how disks are matched](docs/rbd-metrics.md#how-disks-are-matched-to-clusters).
Only active domains with RBD sources in `pool/image` form are eligible.

## Metrics

Use the full names below in PromQL. The Labels column uses these shortcuts
for labels set by the exporter.

- **Host** includes `host`.
- **VM** includes `host`, `domain`, `instanceName`, `instanceId`, `flavorName`,
  `userName`, `userId`, `projectName` and `projectId`.
- **Disk** adds `source_file` and `target_device` to VM. `source_file` is set
  only for disks backed by a file. It is empty for RBD and other network
  disks and for block devices. Use `instanceId` with `target_device` instead.
- **NIC** adds `source_bridge` and `target_device` to VM.
- **RBD disk** includes `host`, `domain`, `instanceName`, `instanceId`,
  `projectName`, `projectId`, `target_device`, `pool` and `image`.
- **RBD scan** includes `host`. YAML mode adds `ceph_cluster` to both
  **RBD scan** and **RBD disk**. Routing errors remain host-wide.

| Metric | Type | Labels | What it measures |
| --- | --- | --- | --- |
| `libvirt_exporter_build_info` | Gauge | `version`, `revision`, `go_version` | Always 1. Labels identify the build. |
| `libvirt_exporter_scrape_duration_seconds` | Gauge | None | Seconds spent collecting libvirt metrics. |
| `libvirt_exporter_scrape_success` | Gauge | None | 1 for a complete libvirt scrape, 0 for a partial or failed scrape. |
| `libvirt_exporter_scrape_errors` | Gauge | None | Failed operations in this scrape, excluding recovered batch failures. |
| `libvirt_up` | Gauge | Host | 1 when the exporter reads the libvirt hostname. Absent if that step fails. |
| `libvirt_domains_number` | Gauge | Host | Number of domains listed by libvirt. |
| `libvirt_domain_state_code` | Gauge | VM + `stateDesc` | Numeric libvirt state and its description. |
| `libvirt_domain_info_virtual_cpus` | Gauge | VM | Number of virtual CPUs. |
| `libvirt_domain_info_cpu_time_seconds_total` | Counter | VM | CPU seconds consumed across the domain. |
| `libvirt_domain_vcpu_time_seconds_total` | Counter | VM + `vcpu` | Seconds spent running. |
| `libvirt_domain_vcpu_wait_seconds_total` | Counter | VM + `vcpu` | Seconds the vCPU wanted to run while the host scheduled other work. |
| `libvirt_domain_vcpu_delay_seconds_total` | Counter | VM + `vcpu` | Seconds spent waiting in the host run queue. |
| `libvirt_domain_info_maximum_memory_bytes` | Gauge | VM | Maximum allowed domain memory in bytes. |
| `libvirt_domain_info_memory_usage_bytes` | Gauge | VM | Current domain memory in bytes, including memory the guest may have free. |
| `libvirt_domain_stat_memory_unused_bytes` | Gauge | VM | Free guest memory in bytes. |
| `libvirt_domain_stat_memory_available_bytes` | Gauge | VM | Total memory available to the guest OS in bytes. |
| `libvirt_domain_stat_memory_usable_bytes` | Gauge | VM | Memory the balloon can reclaim without forcing the guest to swap in bytes. |
| `libvirt_domain_stat_memory_rss_bytes` | Gauge | VM | Resident memory of the domain process on the host in bytes. |
| `libvirt_domain_stat_memory_disk_caches_bytes` | Gauge | VM | Reclaimable guest disk cache in bytes. |
| `libvirt_domain_stat_memory_swap_in_bytes_total` | Counter | VM | Bytes read from guest swap. |
| `libvirt_domain_stat_memory_swap_in_bytes` | Gauge | VM | Legacy gauge for the same cumulative value. Use the `_total` counter for rates. |
| `libvirt_domain_stat_memory_swap_out_bytes_total` | Counter | VM | Bytes written to guest swap. |
| `libvirt_domain_stat_memory_swap_out_bytes` | Gauge | VM | Legacy gauge for the same cumulative value. Use the `_total` counter for rates. |
| `libvirt_domain_block_stats_read_bytes_total` | Counter | Disk | Bytes read from the disk. |
| `libvirt_domain_block_stats_read_requests_total` | Counter | Disk | Read requests. |
| `libvirt_domain_block_stats_write_bytes_total` | Counter | Disk | Bytes written to the disk. |
| `libvirt_domain_block_stats_write_requests_total` | Counter | Disk | Write requests. |
| `libvirt_domain_rbd_used_bytes` | Gauge | RBD disk | Storage allocated to the image including snapshots, before replication. Taken from `used_size` in `rbd du --merge-snapshots`. |
| `libvirt_domain_rbd_provisioned_bytes` | Gauge | RBD disk | Logical capacity presented by the image. The exporter checks that `provisioned_size` from `rbd du` matches `size` from `rbd info`. |
| `libvirt_domain_rbd_snapshot_count` | Gauge | RBD disk | Number of snapshots reported by `rbd info` for this image. Their storage is already included in `used_bytes`. |
| `libvirt_domain_rbd_collector_disks` | Gauge | RBD scan | Active RBD disks discovered before pool and fast-diff filtering. Includes successful, skipped and failed attachments. In YAML mode only disks routed to this cluster count. |
| `libvirt_domain_rbd_collector_skipped` | Gauge | RBD scan | Disks excluded by the pool allowlist, an unsupported source name, missing `fast-diff` or nonempty image flags. The exporter skips expensive full scans. |
| `libvirt_domain_rbd_collector_errors` | Gauge | RBD scan | Failed queries, including authentication errors, timeouts and inconsistent image data. Each failed attachment counts once even if repeated logs are suppressed. Zero errors can mean every disk was skipped. |
| `libvirt_domain_rbd_last_update_timestamp_seconds` | Gauge | RBD scan | When the scan finished, even if every query failed. Absent before the first scan completes. Check errors and skips alongside this timestamp. |
| `libvirt_domain_rbd_routing_errors` | Gauge | Host | Host-wide count of disks with missing, unknown or conflicting monitor endpoints on the current scrape. YAML mode only. These disks never enter a cluster scan. |
| `libvirt_domain_interface_stats_receive_bytes_total` | Counter | NIC | Received bytes. |
| `libvirt_domain_interface_stats_receive_packets_total` | Counter | NIC | Received packets. |
| `libvirt_domain_interface_stats_receive_errors_total` | Counter | NIC | Receive errors. |
| `libvirt_domain_interface_stats_receive_drops_total` | Counter | NIC | Receive drops. |
| `libvirt_domain_interface_stats_transmit_bytes_total` | Counter | NIC | Transmitted bytes. |
| `libvirt_domain_interface_stats_transmit_packets_total` | Counter | NIC | Transmitted packets. |
| `libvirt_domain_interface_stats_transmit_errors_total` | Counter | NIC | Transmit errors. |
| `libvirt_domain_interface_stats_transmit_drops_total` | Counter | NIC | Transmit drops. |

Read the eight `libvirt_domain_rbd_*` gauges directly in PromQL. Counts
can decrease between scans. See the [Ceph guide](docs/rbd-metrics.md#rbd-metrics)
for disk allocation, scan freshness and [shared image queries](docs/rbd-metrics.md#used-gib-per-pool-counting-shared-images-once).

## Example

Run this on the compute for a local HTTP listener. For HTTPS, follow
[the authenticated check](docs/web-config.md#exporter-side).

```sh
curl -fsS http://127.0.0.1:9000/metrics | grep -E '^libvirt_(exporter_scrape_success |domains_number\{|domain_rbd_collector_disks\{)'
```

Example output for one compute with two domains and three RBD attachments
after the first scan finishes.

```text
libvirt_exporter_scrape_success 1
libvirt_domains_number{host="compute01.example.org"} 2
libvirt_domain_rbd_collector_disks{ceph_cluster="primary",host="compute01.example.org"} 3
```

The first line confirms that libvirt collection succeeded. The last line
counts discovered disks. [Verify RBD usage](docs/rbd-metrics.md#verify-collection)
separately. Without Ceph enabled, the last line is absent.

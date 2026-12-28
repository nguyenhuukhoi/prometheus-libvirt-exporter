# prometheus-libvirt-exporter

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

Read the [1.3.0 release notes](RELEASE_NOTES.md) before upgrading an
existing systemd service or updating Prometheus targets.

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

Optionally run `go test -mod=vendor -race ./...` to check for data races.
On Linux this requires cgo and a C compiler. The first command below
prints the version and revision, then exits. The second starts the exporter.

```sh
./prometheus-libvirt-exporter --version
./prometheus-libvirt-exporter --web.listen-address=:9000
```

`:9000` listens on all interfaces. Restrict TCP port 9000 to trusted
scrapers, or bind to the compute's management IP only. In Prometheus,
use the compute's reachable IP or DNS name, for example
`compute01.example.org:9000`. Binding to `127.0.0.1:9000` allows only
local connections. See [remote scrape verification](docs/ceph-rbd.md#prometheus-and-dashboards).

For snapshot packages, use GoReleaser v2 with
`goreleaser release --snapshot --clean` or `task build`. This builds Linux
amd64 and arm64 archives, DEB, RPM and APK packages. Run `task docker`
to build both images separately. The executable and packaged systemd
service now default to port 9000. If upgrading a package that listened
on 9180, preserve the old port with an ExecStart override or migrate the
Prometheus target first. Check `systemctl cat prometheus-libvirt-exporter`
for an older unit in /etc that may shadow the unit in /usr/lib.

The systemd service uses an unprivileged identity. On Kolla, provision
a static user named `libvirt-exporter` with a UID and primary GID known to nova_libvirt
and authorize only read-only monitoring (`org.libvirt.unix.monitor` for
Polkit). Verify that the action exists on the host and that the same
numeric IDs are safe to use on both sides. A socket with mode 0777 can
still require authentication. Use a systemd drop-in with `DynamicUser=no`
for a static account. Do not grant manage privileges or Docker access.

### Check access and install on a Linux compute

On the compute, choose **one** way to run the exporter. The script
looks for a running `nova_libvirt` with Docker, then Podman, and assumes
native libvirt if neither is found. Restrict TCP port 9000 to trusted
scrapers before installing. Both modes listen on all interfaces.

| Libvirt | Exporter | How the installer selects a user |
| --- | --- | --- |
| Native | `--systemd` | Uses the local `libvirt-exporter` account or creates it on first install |
| Native | `--docker` | Uses the local account's numeric UID and primary GID, creating the account on first install if needed |
| Kolla | `--systemd` | Reads both IDs from `prometheus` inside `nova_libvirt` and creates a matching account and group if free |
| Kolla | `--docker` | Passes both IDs directly to Docker without creating a host user |

**Systemd** requires the built binary in the current directory or
`--binary PATH`. The check stages a temporary copy under /opt so the
service user can run it even if the checkout is under /root.

```sh
# Install the binary and start the service on the compute.
sudo ./install.sh --systemd
```

**Docker** requires a local image. Use `task docker` to build the default
tags `prometheus-libvirt-exporter:local` and `:local-ceph`, or pull an
image first and pass `--image REPOSITORY:TAG`. The image must support
`--check-config`. No host exporter binary is needed.

```sh
# Start one container with host networking and the read-only socket.
sudo ./install.sh --docker
```

**Check without installing** by adding `--check-only` to either command.
This uses the actual binary or a temporary container and never opens
port 9000. A host account must already exist when the selected mode
uses one. Every install also runs this check automatically.

```sh
# Choose the command matching your deployment. Omit --ceph-config for libvirt alone.
sudo ./install.sh --systemd --check-only --ceph-config /etc/libvirt-exporter/clusters.yml
sudo ./install.sh --docker --check-only --ceph-config /etc/libvirt-exporter/clusters.yml
```

Remove only `--check-only` to install with Ceph. The host needs
`ceph-common` for systemd. Docker selects the Ceph image by default when
`--ceph-config` is present. See the [Ceph guide](docs/ceph-rbd.md)
for keyring permissions, registry images and manual deployment.

- Use `--runtime host|docker|podman` to specify where **libvirt** runs.
  For example, `--docker --runtime podman` runs the exporter with Docker
  and queries a Kolla daemon in Podman. Override `--container nova_libvirt`
  or `--socket /run/libvirt/libvirt-sock-ro` for different names.
- Check [Kolla ID ownership](docs/ceph-rbd.md#2-select-the-service-account) before
  installing. Both IDs must be recognized by libvirt. For remapped
  namespaces verify the mapping yourself. Use `--uid N --gid N` together
  for an explicit pair. Docker passes that pair directly. Use `--user NAME`
  to select a host account when required. Existing IDs and Polkit rules
  are never changed. New accounts or groups remain after a failed check.
- Add `--web-config /etc/libvirt-exporter/web.yml` for [TLS or authentication](docs/web-config.md).
  Docker mounts the dedicated /etc/libvirt-exporter tree read-only when
  either config flag is present. Keep all referenced files there and
  exclude unrelated secrets.
- Rerun [`--systemd`](docs/ceph-rbd.md#upgrade-an-existing-systemd-service)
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
The libvirt socket has a 30 second deadline after dialing. See the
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

Run one exporter per compute. Choose [install on the host](docs/ceph-rbd.md#option-a-systemd),
[deploy with Docker](docs/ceph-rbd.md#option-b-docker) or
[upgrade an existing service](docs/ceph-rbd.md#upgrade-an-existing-systemd-service).
Each path includes its own checks.

The Docker `ceph` target defaults to Squid (19.x). Choose `reef`,
`squid` or `tentacle` with `--build-arg CEPH_RELEASE=...`. Optionally
pin the client with `--build-arg CEPH_VERSION=19.2.3`. See
[Ceph image builds](docs/ceph-rbd.md#1-select-and-check-one-image)
for package versions and examples. The default scratch image remains
libvirt-only.

Build the whole Go package. Existing libvirt metrics are enabled as before.
RBD collection is off by default and requires no guest agent. When enabled,
the exporter needs the `rbd` CLI in its own PATH, a Ceph configuration
and a readable client keyring. Use the Docker target `ceph` for CLI support.
Use a dedicated client with read access to the intended pools. A keyring
inside a separate Nova container is not automatically available to the exporter.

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
list permits all accessible pools. These flags select a single cluster.
For [multiple Ceph clusters](docs/ceph-rbd.md#multiple-ceph-clusters),
use `--collector.ceph-rbd --ceph.config.file=/etc/libvirt-exporter/clusters.yml`
instead. At startup the exporter reads each cluster's `mon_host` with
`ceph-conf` unless an explicit `monitors` list is supplied. Install
`ceph-common` where the exporter runs. Both modes accept libvirt RBD
sources of the form `pool/image`.
Namespaced images, inactive domains and non-RBD disks are not queried.

## Metrics

Use the full names below in PromQL. The Labels column uses these shortcuts
for labels set by the exporter.

- **Host** includes `host`.
- **VM** includes `host`, `domain`, `instanceName`, `instanceId`, `flavorName`,
  `userName`, `userId`, `projectName` and `projectId`.
- **Disk** adds `source_file` and `target_device` to VM.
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

### RBD metrics

All eight `libvirt_domain_rbd_*` metrics are **gauges**. Read them directly
in PromQL. The error and skipped counts can decrease between scans, so
avoid `rate()` and `increase()` on these values.

The first scrape starts a background scan. Subsequent scrapes return the
last completed results and start another scan when due. Each cluster runs
at most one scan at a time. The default refresh interval is 10 minutes
and the default timeout is 20 seconds per Ceph command. Only routing
errors are computed on every scrape.

#### Disk usage and capacity

Each active VM disk attachment with a successful query produces three samples.

For example, a 100 GiB image using 35 GiB in Ceph has a 35% allocation
ratio. Retained snapshots can push this ratio above 100%. Use guest
filesystem metrics for disk-full alerts because this ratio can differ
from `df` inside the VM.

```promql
100 * libvirt_domain_rbd_used_bytes
  / (libvirt_domain_rbd_provisioned_bytes > 0)
```

**Zero and missing data mean different things.** A zero usage sample means
Ceph reported zero allocated bytes. If a disk was skipped or its query
failed, all three samples for that attachment are absent from the completed
scan. They can also be absent while the first scan is running.

#### Collection health and freshness

The collector counts and update timestamp describe the last completed scan
on a compute, separately for each cluster in YAML mode. A shared image attached to two
VMs counts as two attachments.

For example, 12 discovered attachments, 2 skipped and 1 failed yield
**9 successfully queried attachments**. Leave routing errors out of
this calculation because unrouted disks are already excluded from the scan.

```promql
libvirt_domain_rbd_collector_disks
  - libvirt_domain_rbd_collector_skipped
  - libvirt_domain_rbd_collector_errors
```

To graph the age of the latest completed scan in seconds, use

```promql
time() - libvirt_domain_rbd_last_update_timestamp_seconds
```

#### RBD labels and shared images

See [RBD metric labels and PromQL examples](docs/ceph-rbd.md#rbd-metric-labels)
for the meaning of each label and which metrics support it.
When moving from a node_exporter textfile collector,
verify the new series first, then switch dashboard and alert job selectors
to the libvirt exporter and retire the old collector. To count a shared
image once per cluster, select one job and group by cluster, pool and image.

```promql
sum by (ceph_cluster, pool) (
  max by (ceph_cluster, pool, image) (libvirt_domain_rbd_used_bytes{job="libvirt"})
)
```


## Example

```
libvirt_domain_block_stats_read_requests_total{domain="instance-000070dc",host="cmp001.inspurcloud.com",instanceId="d**08b-46c7-4b51-90e8-b43934c61756",instanceName="SLB-POD-webappslb7c8356fe-1266-42a3-a221-40388e52ac0c-1",flavorName="c1.micro",projectId="3b5c57***bbb6361807ae1368c",projectName="hk",source_file="",target_device="vda",userId="ed5d5ba4cdf0445387e2914f46e96e0c",userName="11**69-e7cf-406d-8f49-da9883e4546e"} 718219
libvirt_domain_block_stats_write_requests_total{domain="instance-00006e36",host="cmp001.inspurcloud.com",instanceId="4a0**7-33cb-4067-8eb8-fe2f7c2f27b5",instanceName="centos7.3_0201",flavorName="c1.micro",projectId="3b5****2f4c2bbb6361807ae1368c",projectName="hk",source_file="",target_device="vdb",userId="adf***845ee8c470f7497fb01e7",userName="ebs"} 0
libvirt_domain_info_cpu_time_seconds_total{domain="instance-000073be",host="cmp001.inspurcloud.com",instanceId="07340**d-be0c-4394-a3f4-4a49d56a853b",instanceName="CPS-201912915505",flavorName="c1.micro",projectId="894c**8b5bc4247c3a1841e5ff43d0d88",projectName="z**gyan",userId="51efbb**96742a58a69236a5fc8d5e3",userName="zh**an"} 0
libvirt_domain_block_stats_read_bytes_total{domain="instance-00005b9a",host="cmp001.inspurcloud.com",instanceId="7**531f-3b18-4245-a312-5530f0006159",instanceName="BM_VM_Ubuntu1604",flavorName="c1.micro",projectId="14078***e64945b02363661eb9e769",projectName="admin",source_file="",target_device="vdb",userId="99e8***5b54c63bbe67799c9118d15",userName="cps"} 0
libvirt_domain_block_stats_read_bytes_total{domain="instance-00006269",host="cmp001.inspurcloud.com",instanceId="fd6**6e-7912-4931-ac49-202865eb8dcf",instanceName="horizon-test",flavorName="c1.micro",projectId="0c6a**d9af346c1aebc3db3938aa255",projectName="sjt",source_file="",target_device="vda",userId="5ea973cad**b1eb593ee8b9ff21",userName="sjt"} 3.48270592e+08
libvirt_domain_block_stats_read_bytes_total{domain="instance-00006269",host="cmp001.inspurcloud.com",instanceId="f**76e-7912-4931-ac49-202865eb8dcf",instanceName="horizon-test",flavorName="c1.micro",projectId="0c6a6**346c1aebc3db3938aa255",projectName="sjt",source_file="",target_device="vdb",userId="5ea973c**4a0fb1eb593ee8b9ff21",userName="sjt"} 0
libvirt_domain_info_maximum_memory_bytes{domain="instance-0000635f",host="cmp001.inspurcloud.com",instanceId="ac2**2-e802-4dd6-ad31-68376830154f",instanceName="guo.qos.test",flavorName="c1.micro",projectId="140**5de64945b02363661eb9e769",projectName="admin",userId="e1a5c2d73**f80866838fd20e102",userName="guo**ing"} 1.073741824e+09
libvirt_domain_info_maximum_memory_bytes{domain="instance-000063bf",host="cmp001.inspurcloud.com",instanceId="0**d40-08f8-4ee6-815f-dbce6549b939",instanceName="jiasr-firewall-勿删",flavorName="c1.micro",projectId="65**f362f749ce95237cbd08c30edf",projectName="vpc",userId="11c9**8341443592128de9b33f1c16",userName="vpc"} 4.294967296e+09
libvirt_domain_info_memory_usage_bytes{domain="instance-000066a1",host="cmp001.inspurcloud.com",instanceId="67**91-0076-4847-a272-a0209163af95",instanceName="centos7_qga_guo",flavorName="c1.micro",projectId="76**8a6c648068d082c467e88fba6",projectName="gaoss",userId="0d4**7463b45a0b9c882c3355ac341",userName="gaoss"} 1.073741824e+09
libvirt_domain_info_memory_usage_bytes{domain="instance-00006a4c",host="cmp001.inspurcloud.com",instanceId="7**eb3-aa72-4235-9c4f-083cc9bce7a8",instanceName="CKSgaossmove3",flavorName="c1.micro",projectId="766**6c648068d082c467e88fba6",projectName="gaoss",userId="0d**47463b45a0b9c882c3355ac341",userName="gaoss"} 2.147483648e+09
libvirt_domain_interface_stats_receive_bytes_total{domain="instance-00006ecf",host="cmp001.inspurcloud.com",instanceId="5c6**9-037a-4b97-95ea-5521414e0ff0",instanceName="testvpc2",flavorName="c1.micro",projectId="3b5c**2f4c2bbb6361807ae1368c",projectName="hk",source_bridge="qbr693de2e9-f7",target_device="tap693de2e9-f7",userId="adf255d1f79**e8c470f7497fb01e7",userName="ebs"} 0
libvirt_domain_interface_stats_receive_errors_total{domain="instance-00006ae5",host="cmp001.inspurcloud.com",instanceId="3**512-d362-4352-8b08-bc84405655f9",instanceName="SLB-LVS-SHARED-pod-0000001093-2",flavorName="c1.micro",projectId="4db6**2442bab42e06a0d6932fbb",projectName="slb-shared",source_bridge="qbr5c166814-65",target_device="tap5c166814-65",userId="1990c921****931a2fadcc4e",userName="slb-admin"} 0
libvirt_domain_interface_stats_receive_packets_total{domain="instance-000066a1",host="cmp001.inspurcloud.com",instanceId="6**291-0076-4847-a272-a0209163af95",instanceName="centos7_qga_guo",flavorName="c1.micro",projectId="7**0cb8a6c648068d082c467e88fba6",projectName="gaoss",source_bridge="qbr3a9f355a-92",target_device="tap3a9f355a-92",userId="0d**47463b45a0b9c882c3355ac341",userName="gaoss"} 31459
libvirt_domain_interface_stats_receive_packets_total{domain="instance-000073a0",host="cmp001.inspurcloud.com",instanceId="a**f9db-8767-4bd4-99a7-bdf96ee03384",instanceName="ECS-DLY-test",flavorName="c1.micro",projectId="766b0**6c648068d082c467e88fba6",projectName="gaoss",source_bridge="qbr9f38cb1f-9a",target_device="tap9f38cb1f-9a",userId="0d4**463b45a0b9c882c3355ac341",userName="gaoss"} 1
libvirt_domain_interface_stats_transmit_bytes_total{domain="instance-000070f4",host="cmp001.inspurcloud.com",instanceId="c**7e1-9cff-445e-b196-3c3b148088e8",instanceName="SLB-POD-SLB-201902140946333-1",flavorName="c1.micro",projectId="3b**d6102f4c2bbb6361807ae1368c",projectName="hk",source_bridge="qbr1f4ecfdb-9f",target_device="tap1f4ecfdb-9f",userId="e**a4cdf0445387e2914f46e96e0c",userName="11190**-e7cf-406d-8f49-da9883e4546e"} 3.399858e+06
libvirt_domain_interface_stats_transmit_drops_total{domain="instance-000074e1",host="cmp001.inspurcloud.com",instanceId="32**dc-77e5-430e-a9be-24cbc5d85fe3",instanceName="ECS-2019225165058",flavorName="c1.micro",projectId="894c**c4247c3a1841e5ff43d0d88",projectName="zh**an",source_bridge="qbr6bf53fe6-2f",target_device="tap6bf53fe6-2f",userId="068dd**03b49a485b39d33ac4ba80e",userName="223f6fac-***447-ba2e-ee42ab125148"} 0
libvirt_domain_interface_stats_transmit_packets_total{domain="instance-00006a4c",host="cmp001.inspurcloud.com",instanceId="**6eb3-aa72-4235-9c4f-083cc9bce7a8",instanceName="CKSgaossmove3",flavorName="c1.micro",projectId="7***a6c648068d082c467e88fba6",projectName="gaoss",source_bridge="qbraeea3b2f-d2",target_device="tapaeea3b2f-d2",userId="0d461f4746***9c882c3355ac341",userName="gaoss"} 0
libvirt_domain_state_code{domain="instance-0000722f",host="cmp001.inspurcloud.com",instanceId="7d1***d-f95d-45a7-af99-8b6d917c1bda",instanceName="retrytest",flavorName="c1.micro",projectId="766***a6c648068d082c467e88fba6",projectName="gaoss",stateDesc="the domain is running",userId="0d4***7463b45a0b9c882c3355ac341",userName="gaoss"} 1
libvirt_domain_state_code{domain="instance-000074ed",host="cmp001.inspurcloud.com",instanceId="53**4-f150-45f8-bba0-009cd47e1013",instanceName="SLB-POD-yaoyifei-test-1",flavorName="c1.micro",projectId="3b5c57d610**bbb6361807ae1368c",projectName="hk",stateDesc="the domain is running",userId="ed5**f0445387e2914f46e96e0c",userName="1***-e7cf-406d-8f49-da9883e4546e"} 1
libvirt_domain_state_code{domain="instance-000074f0",host="cmp001.inspurcloud.com",instanceId="e**db-f688-4460-81a5-9a6383bb1399",instanceName="ECS-201922695542",flavorName="c1.micro",projectId="8**c4247c3a1841e5ff43d0d88",projectName="z**an",stateDesc="the domain is running",userId="068***603b49a485b39d33ac4ba80e",userName="2***-cacf-4447-ba2e-ee42ab125148"} 1

```

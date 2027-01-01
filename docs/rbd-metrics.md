# RBD metrics, queries and refresh timing

**English** | [Tiếng Việt](vi/rbd-metrics.md)

## RBD metrics

All eight `libvirt_domain_rbd_*` metrics are **gauges**. Read the values
directly in PromQL. Even the error and skipped counts can decrease on
the next scan. Do not apply `rate()` or `increase()` to these counts.

The exporter keeps the last completed scan for each cluster in RAM.
Restarting the process or container clears the cache. No cache directory
or Docker volume is needed. Prometheus retains the samples it already
stored according to its own retention settings.

The first scrape after startup starts a scan in the background. Scrapes
during a scan return the previous results, if any. The next completed
scan replaces those results, including when some disks fail. Only
`libvirt_domain_rbd_routing_errors` is calculated on each scrape.
See [the 30-second scrape example](#how-refresh-intervals-work).

### Disk usage and capacity

Each successful query produces all three gauges for one active RBD
attachment. If the scan skips that attachment or the query fails, the
completed scan contains **none of the three samples** for that attachment.
Do not replace missing samples with zero in a dashboard.

#### `libvirt_domain_rbd_used_bytes`

**Bytes allocated to the image, including snapshots.** The exporter reads
`used_size` from `rbd du --merge-snapshots`. Divide by `1024^3` for GiB.
The value excludes replication overhead. It can differ from `df` inside
the guest because Ceph measures allocated storage and the guest measures
its filesystem. A reported zero means Ceph returned zero allocated bytes.

#### `libvirt_domain_rbd_provisioned_bytes`

**Logical size of the RBD image in bytes.** The exporter checks that
`provisioned_size` from `rbd du` matches `size` from `rbd info`. A thin
image can expose 100 GiB to the VM while using 35 GiB in Ceph. In that
case this gauge reports 100 GiB and `used_bytes` reports 35 GiB, both
encoded in bytes. Subtracting them does not give guest free space.

#### `libvirt_domain_rbd_snapshot_count`

**Number of snapshots on this image.** The source is `snapshot_count`
from `rbd info`. A value of `3` means three snapshots. It tells you
nothing about their individual sizes. Snapshot usage is already included
in `used_bytes`. Retained blocks can push the usage ratio above 100%.

### Collection health and freshness

The next four gauges describe one completed scan on a compute, separately
for each configured cluster in YAML mode. A disk attached to two VMs
counts as two attachments. Powered-off VMs, unattached images and local
disks are outside the scan.

#### `libvirt_domain_rbd_collector_disks`

**Number of active RBD attachments discovered before filtering.** This
includes successful, skipped and failed attachments. In YAML mode only
attachments routed to this cluster enter its scan. A zero means the scan
received no active RBD attachments for that cluster. Check routing errors
if you expected disks here.

#### `libvirt_domain_rbd_collector_errors`

**Number of attachments whose usage query failed.** Each failed attachment
counts once, even when repeated log messages are suppressed. Examples
include an unreadable keyring, a timeout, invalid JSON or an image ID or
size mismatch between `rbd info` and `rbd du`. After three `rbd info` timeouts
in a row for one pool, the scan counts that pool's remaining disks as errors
without querying them and continues with the other pools. For a nonzero value, check
the exporter log for the failing cluster and image. A zero can also mean
that every disk was skipped.

#### `libvirt_domain_rbd_collector_skipped`

**Number of attachments deliberately excluded from usage reporting.**
The exporter skips pools outside the allowlist, unsupported source names,
images without `fast-diff` and images with nonempty `rbd info` flags.
It avoids a potentially expensive full scan. If the count is unexpected,
check the configured pools, the `pool/image` source, features and flags.
Skipped attachments do not increment `collector_errors`.

#### `libvirt_domain_rbd_last_update_timestamp_seconds`

**Unix timestamp in seconds when the scan finished.** It advances even
if some or all queries failed. Before the first scan completes this
sample is absent. To graph the age of the last result in seconds, use

```promql
time() - libvirt_domain_rbd_last_update_timestamp_seconds
```

An age of `120` means the scan finished two minutes ago. Compare the age
with the configured refresh interval, scrape interval and scan duration.
Check errors and skips separately to assess whether the result is complete.

#### `libvirt_domain_rbd_routing_errors`

**Number of active attachments that could not be assigned to one Ceph
cluster on this scrape.** This host-wide gauge exists only in YAML mode.
Missing, unknown or mixed monitor endpoints cause a routing error.
Compare the monitor names and ports in the domain XML with the configured
endpoints. Unrouted disks never enter a cluster scan and therefore do
not increment its disk, skipped or error counts.

### Example of a partial scan

Suppose the latest scan on `compute01.example.org` for cluster `primary` discovered
12 attachments. Two were skipped by the pool filter and one failed
authentication. The last scan produced usage data for **9 attachments**.

| Metric | Example value | Interpretation |
| --- | ---: | --- |
| `libvirt_domain_rbd_collector_disks` | 12 | Attachments sent to this cluster's scan |
| `libvirt_domain_rbd_collector_skipped` | 2 | Excluded by policy or image features |
| `libvirt_domain_rbd_collector_errors` | 1 | Failed query |

Use this expression to count successful attachments in the completed scan.

```promql
libvirt_domain_rbd_collector_disks
  - libvirt_domain_rbd_collector_skipped
  - libvirt_domain_rbd_collector_errors
```

Keep routing errors separate because they describe the current scrape.
An attachment removed since the last scan can disappear
from disk samples before the cached scan counts refresh.

## RBD metric labels

Use these exact, case-sensitive names in PromQL and Grafana. All eight
metrics are gauges. Each row below describes the labels emitted by the
exporter before Prometheus adds scrape labels such as `job` and `instance`.

| Metric | What one sample represents | Exporter labels |
| --- | --- | --- |
| `libvirt_domain_rbd_used_bytes` | RBD usage including snapshots, before replication | Disk labels below |
| `libvirt_domain_rbd_provisioned_bytes` | Logical size of the RBD image | Disk labels below |
| `libvirt_domain_rbd_snapshot_count` | Number of image snapshots | Disk labels below |
| `libvirt_domain_rbd_collector_disks` | Active RBD attachments discovered before pool and fast-diff filtering | `host`, plus `ceph_cluster` with YAML |
| `libvirt_domain_rbd_collector_errors` | Attachments whose queries failed in the last scan | `host`, plus `ceph_cluster` with YAML |
| `libvirt_domain_rbd_collector_skipped` | Attachments excluded by filters or lacking usable fast-diff | `host`, plus `ceph_cluster` with YAML |
| `libvirt_domain_rbd_last_update_timestamp_seconds` | Unix time when the last scan finished, even with errors | `host`, plus `ceph_cluster` with YAML |
| `libvirt_domain_rbd_routing_errors` | Active disks whose monitor endpoints did not resolve to one cluster during this scrape | `host` only, emitted only with YAML |

### Disk labels

Each disk gauge represents one active VM attachment. An image attached
to two VMs can produce two samples. The same image name can also appear
in different pools or clusters.

| Label | Example | Meaning and use |
| --- | --- | --- |
| `host` | `compute01.example.org` | Compute hostname reported by libvirt. Use this to locate the hypervisor. |
| `domain` | `instance-0000002a` | Internal libvirt domain name used with `virsh`. |
| `instanceId` | `00000000-0000-4000-8000-000000000002` | Domain UUID identifying the OpenStack server. Prefer this for per-VM filters. |
| `instanceName` | `web-01` | Nova server display name from domain metadata. Names may repeat. |
| `projectId` | `00000000000040008000000000000003` | UUID of the VM's owning OpenStack project. Prefer this for project aggregation. |
| `projectName` | `example-project` | Project display name from Nova metadata. |
| `target_device` | `vda` | Disk target in the domain XML. Combine it with `instanceId` to select a VM disk. |
| `pool` | `volumes` | Ceph pool from the first part of the RBD source. |
| `image` | `volume-00000000-0000-4000-8000-000000000001` | RBD image name without the pool. Other images can have different naming schemes. |
| `ceph_cluster` | `primary` | Value of `clusters[].name` in YAML. Present even with one YAML entry. Omitted when using single-cluster CLI flags. |

Nova metadata fields may be empty on non-OpenStack domains. Prometheus
`instance` usually identifies the scrape endpoint. Use `instanceId` to
identify the VM. The backing image and guest filesystem measure different
things. These gauges do not show free space inside the guest.

### Find an image or VM in Prometheus

If the log shows `ceph_cluster=primary` and
`image=volumes/volume-00000000-0000-4000-8000-000000000001`,
split the log value at the slash. This query returns GiB per attachment.

```promql
libvirt_domain_rbd_used_bytes{
  ceph_cluster="primary",
  pool="volumes",
  image="volume-00000000-0000-4000-8000-000000000001"
} / 1024^3
```

For one VM, show usage in GiB by disk and backend. Substitute the VM UUID.

```promql
sum by (instanceId, instanceName, target_device, ceph_cluster, pool, image) (
  libvirt_domain_rbd_used_bytes{job="libvirt",instanceId="00000000-0000-4000-8000-000000000002"}
) / 1024^3
```

Failed or skipped disks have no usage sample in the completed scan.
Check errors for the same compute and cluster. Adding `image`, `pool`
or `instanceId` to this query would exclude the collector gauge.

```promql
libvirt_domain_rbd_collector_errors{host="compute01.example.org",ceph_cluster="primary"}
```

## Verify collection

RBD usage describes the storage allocated to images attached to active
domains. It includes merged snapshots and excludes replication overhead.
The percentage can exceed 100%. Use guest filesystem metrics for disk-full
alerts. Unattached volumes and powered-off VMs are outside this view.

For Kolla, identify one active VM and inspect its disks. Substitute an
actual domain name. These administrative checks apply to either option.

```sh
sudo docker exec nova_libvirt virsh -r list
sudo docker exec nova_libvirt virsh -r domblklist instance-00000001 --details
sudo docker exec nova_libvirt virsh -r dumpxml instance-00000001 | grep -A6 "protocol='rbd'"
```

A source like `volumes/volume-UUID` identifies the pool and image. Check
the nested monitor hosts and ports as well. Only `pool/image` paths are
supported. Namespaced images are skipped.

Both installer modes run `--check-config` before startup. The check probes
at most one eligible active RBD image per cluster with `rbd info`. An
image access warning means that cluster still needs verification. The
check skips `rbd du`. On startup the installer verifies the listener and
plain HTTP scrape. With `--web-config` it verifies the listener only.
Check authenticated metrics separately.

These local checks use loopback because both installation examples
listen on all interfaces (`:9000`). If you bind only to the compute's
management IP, use that IP instead. Adapt curl for authenticated HTTPS
when enabled. A successful first scrape triggers
the background scan. Repeat the metrics request after the scan completes.

```sh
curl --noproxy '*' -fsS http://127.0.0.1:9000/-/ready
curl --noproxy '*' -fsS http://127.0.0.1:9000/metrics | grep '^libvirt_exporter_scrape_success'
curl --noproxy '*' -fsS http://127.0.0.1:9000/metrics | grep '^libvirt_domain_rbd_'
```

| Check | Expected result |
| --- | --- |
| `libvirt_exporter_scrape_success` | 1 for a complete libvirt scrape |
| `libvirt_domain_rbd_routing_errors` | 0 for the host |
| `libvirt_domain_rbd_collector_disks` | Number of active RBD attachments matched to this cluster |
| `libvirt_domain_rbd_collector_errors` | 0 when all attempted queries succeed |
| `libvirt_domain_rbd_collector_skipped` | Investigate pool exclusions, unsupported sources and missing or invalid fast-diff |
| `libvirt_domain_rbd_used_bytes` | A sample for each successfully queried disk |
| `libvirt_domain_rbd_last_update_timestamp_seconds` | Recent completion per cluster, including partial scans |

Discovery alone does not prove that usage queries succeeded. If all disks
were skipped, zero query errors can coincide with zero usage samples.
Only one scan runs per cluster at a time. The default refresh interval
is 10 minutes between scan starts. The default 20-second timeout applies
to each CLI command. Without scrapes no new scans start.

Compare one real image with the [Ceph CLI](https://docs.ceph.com/en/squid/man/8/rbd/).
Choose **one** command below in the same Bash session on the compute.

**Systemd** uses the service account and the host's Ceph client.

```bash
runner=(sudo -u libvirt-exporter rbd)
```

**Docker** uses the running exporter container and its Ceph client.

```bash
runner=(sudo docker exec prometheus-libvirt-exporter rbd)
```

**For either method**, set `disk` to a real RBD source from `domblklist`.
Keep `image` for the Docker image. Copy `conf`, `user` and `keyring` from
the matching cluster in `clusters.yml`. The examples below use monitor
discovery. For explicit monitors, replace `mon_args=()` with your list,
for example `mon_args=(-m 'v2:192.0.2.11:3300,192.0.2.11:6789')`.
Ceph errors can contain key material. Keep raw output private.

```bash
disk=volumes/volume-UUID
conf=/etc/libvirt-exporter/ceph/primary.conf
client=libvirt-exporter
keyring=/etc/libvirt-exporter/ceph/primary.client.libvirt-exporter.keyring
mon_args=()
rbd_read() {
  "${runner[@]}" --conf "$conf" --id "$client" --keyring "$keyring" \
    "${mon_args[@]}" "$@"
}
rbd_read info "$disk" --format json
```

Only continue when `features` includes `fast-diff` and `flags` is empty.
Otherwise the exporter skips the disk to avoid an expensive full scan.

```bash
rbd_read du "$disk" --format json --merge-snapshots
```

Compare `used_size` in bytes with `libvirt_domain_rbd_used_bytes` for
the same host, cluster, pool and image. A VM can write data between
the cached scan and your manual check.

## Prometheus and dashboards

On the Prometheus server, keep your existing libvirt scrape job if the
address and port are unchanged. For a new job use the compute management
address and production port. Restrict network access to trusted scrapers.

From the Prometheus server, replace `compute01.example.org` with the
compute's management IP or DNS name and verify the network path.
For HTTPS, use the [TLS and authentication settings](web-config.md).

```sh
curl --noproxy '*' -fsS http://compute01.example.org:9000/metrics | grep '^libvirt_exporter_scrape_success 1$'
```

A target of `127.0.0.1:9000` would point to the scraper's own network
namespace. Use the same reachable address in the scrape job.

```yaml
scrape_configs:
  - job_name: libvirt
    scrape_interval: 30s
    static_configs:
      - targets: ['compute01.example.org:9000']
```

Replace `libvirt` in these expressions with your actual job name. Compare
the same pool, image and host against the CLI output within a refresh
interval. The [metric reference](#rbd-metric-labels) lists the gauges
and their labels.

### Grafana panels

Select the Prometheus data source in Grafana. Use the queries below for
the disk usage and collection health panels.

#### Usage per attached disk in percent

```promql
100 * libvirt_domain_rbd_used_bytes{job="libvirt"}
  / (libvirt_domain_rbd_provisioned_bytes{job="libvirt"} > 0)
```

#### Used GiB per pool, counting shared images once

The query groups by cluster and pool. With the older single-cluster
flags there is no `ceph_cluster` label. In that case, filter the job to
one backend so identically named images on different clusters stay
separate. Adjust the 25-minute limit for your refresh and scan times.

```promql
sum by (ceph_cluster, pool) (
  max by (ceph_cluster, pool, image) (
    libvirt_domain_rbd_used_bytes{job="libvirt"}
    and on (job, instance, ceph_cluster)
    (time() - libvirt_domain_rbd_last_update_timestamp_seconds{job="libvirt"} < 1500)
  )
) / 1024^3
```

#### Check collection health

```promql
libvirt_domain_rbd_collector_errors{job="libvirt"}
  + libvirt_domain_rbd_collector_skipped{job="libvirt"}
```

A recent timestamp can still represent a partial scan. Monitor errors,
skips and missing timestamps separately. Allow for the first scan after
a restart. This example finds reachable targets without a completed
scan on **any** cluster. For multiple clusters, also check the timestamp
for each expected `ceph_cluster` separately.

```promql
(up{job="libvirt"} == 1)
  unless on (job, instance)
  libvirt_domain_rbd_last_update_timestamp_seconds{job="libvirt"}
```

When migrating from a textfile collector, verify usable RBD samples before
switching dashboards and alerts to the libvirt job. After cutover, retire
only the obsolete RBD timer and its generated textfile. Leave unrelated
node_exporter metrics in place.

## Multiple Ceph clusters

The one-cluster and two-cluster examples are included in **step 3** of
each installation. Keep cluster names consistent across computes.

### How refresh intervals work

With Prometheus scraping every 30 seconds, each scrape collects fresh
libvirt statistics and returns the last completed RBD scan for each
cluster. The first scrape starts both scans with empty caches. The table
assumes every scan finishes within 30 seconds and scrapes arrive on time.

| Scrape time | RBD data returned for each cluster | Background work |
| --- | --- | --- |
| 10:00:00 | No usage samples yet | Start the first scan |
| 10:00:30 | Results from the 10:00 scan | None |
| 10:01:00 through 10:09:30 | Same cached results every 30 seconds | None |
| 10:10:00 | Results from the 10:00 scan | Start the next scan |
| 10:10:30 | Results from the 10:10 scan | None |

`refresh_interval` sets the minimum time between scan starts (default
`10m`). The next eligible scrape starts a scan only if the previous one
has finished. Without scrapes, no new scans start. The `timeout` setting
limits each individual `rbd` command (default `20s`). To see the age of
each cluster's last completed scan in seconds, use

```promql
time() - libvirt_domain_rbd_last_update_timestamp_seconds{job="libvirt"}
```

### How disks are matched to clusters

- At startup the exporter reads `mon_host` with `ceph-conf` for each client.
  It handles v1/v2 vectors and bare hosts on the standard ports 6789 and
  3300. Restart the exporter after changing the YAML or monitor list.
- To override discovery for one entry, add
  `monitors: ["192.0.2.11:6789", "192.0.2.12:6789"]` under its name.
  Use brackets around IPv6 addresses. DNS aliases and IPs are distinct.
  Empty lists, duplicate cluster names and conflicting endpoints fail startup.
- All XML monitors for one disk must match a single configured cluster.
  Missing, unknown or mixed monitors cause a routing error and no query.
  If independent networks reuse monitor addresses, configure only the
  locally accessible backends on each compute.
- Each cluster has independent credentials, a cache and a refresh interval.
  A disk that moves to another cluster stops contributing samples from
  its previous cluster on the next scrape. Include `ceph_cluster` in
  aggregations to distinguish identical pool and image names.

The [single-cluster CLI flags](../README.md#optional-ceph-rbd-collector)
remain available for existing deployments. Choose either those flags
or `--ceph.config.file`. The installation examples use YAML throughout.

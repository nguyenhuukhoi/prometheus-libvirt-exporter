# Monitor Ceph RBD disks with the libvirt exporter

Run one exporter on each compute host. The exporter reads the domain XML
through libvirt and runs the Ceph `rbd` CLI locally. It needs no guest
agent, Python collector or node_exporter for these metrics. The existing
libvirt collectors remain enabled.

**What the graph measures.** Each sample describes an RBD image attached
to an active domain. Usage includes snapshots merged by `rbd du` and
excludes replication overhead. A 20 GiB image reporting 5 GiB used gives
25% RBD usage. It does not imply that the guest has 15 GiB free. Snapshots
can push this ratio above 100%. Use filesystem metrics for guest disk-full
alerts. Unattached volumes and powered-off domains are outside this view.

## 1. Check the compute host

Build from the repository root on a Linux build machine and install the
binary on the compute. Keep the previous binary and service configuration
until you have verified the new endpoint.

```sh
go test -mod=vendor ./...
go build -mod=vendor -o prometheus-libvirt-exporter .
./prometheus-libvirt-exporter -h
sudo install -m 0755 prometheus-libvirt-exporter /usr/local/bin/prometheus-libvirt-exporter-rbd
```

Install a compatible Ceph client on the compute (for example, the
`ceph-common` package on Ubuntu). Verify that the service account can
access the libvirt read-only socket and reach the Ceph monitors and OSDs.
The examples use an existing Linux account named `libvirt-exporter`.

For Kolla-Ansible, identify the Nova and Cinder pool names on the deployment
node. Then inspect an active domain on the compute. Adjust container names
and the container runtime for your deployment.

```sh
# Deployment node
sudo grep -E '^ceph_(nova|cinder)_pool_name:' /etc/kolla/globals.yml

# Compute host
sudo docker exec nova_libvirt virsh list
sudo docker exec nova_libvirt virsh domblklist instance-00000001 --details
sudo docker exec nova_libvirt virsh dumpxml instance-00000001 | grep 'source protocol=.rbd'
```

Look for a source such as `<source protocol='rbd' name='volumes/volume-UUID'/>`.
Replace `volumes,vms` throughout this guide with the actual pools, for
example `volumes,vms`. Only `pool/image` sources are supported.
Pool and image names may contain ASCII letters, digits, dots, underscores
and hyphens and may not begin with a hyphen. Namespace paths are skipped.
For several pools on one cluster, the existing CLI flags and labels
remain unchanged. For separate clusters use the YAML configuration below.

**Kolla containers have separate filesystems.** A working `rbd` inside
`nova_compute` does not provide the CLI or credentials to a host service.
For a containerized exporter, supply a compatible image with the CLI,
mount the libvirt socket at the configured path, and mount the Ceph
configuration and keyring read-only. Build the Debian-based Ceph target
from the repository root. The default scratch target only supports libvirt.

```sh
docker build -f docker/Dockerfile --target ceph -t libvirt-exporter:ceph .
docker run --rm --network none --entrypoint rbd libvirt-exporter:ceph --version
docker run --rm --network host --read-only --cap-drop ALL \
  --user "$(id -u libvirt-exporter):$(id -g libvirt-exporter)" \
  -v /run/libvirt/libvirt-sock-ro:/run/libvirt/libvirt-sock-ro:ro \
  -v /etc/ceph/ceph.conf:/etc/ceph/ceph.conf:ro \
  -v /etc/ceph/ceph.client.metrics.keyring:/etc/ceph/ceph.client.metrics.keyring:ro \
  libvirt-exporter:ceph --web.listen-address=127.0.0.1:19000 \
  --libvirt.uri=/run/libvirt/libvirt-sock-ro \
  --collector.ceph-rbd --ceph.user=metrics --ceph.pools=volumes,vms
```

Run the container after preparing the client below. Stop the trial
container before binding the same port with the systemd example.

## 2. Prepare read-only Ceph access

Ask the Ceph administrator for a dedicated client. For example, on the
Ceph administration host, create a new client for two pools and write its
keyring to a restricted file. Adapt pool names before running the command.
The [Ceph user management guide](https://docs.ceph.com/en/squid/rados/operations/user-management/)
describes the read-only RBD profile. It can read image data, so restrict
the client to the required pools and protect the keyring accordingly.

```sh
umask 077
ceph auth get-or-create client.metrics \
  mon 'allow r' \
  osd 'profile rbd-read-only pool=volumes, profile rbd-read-only pool=vms' \
  -o ceph.client.metrics.keyring
```

Use your secret deployment mechanism to place the keyring at
`/etc/ceph/ceph.client.metrics.keyring` on each compute, readable only
by root and the exporter account (for example, root-owned with a dedicated
service group and mode 0640). Provide the matching `/etc/ceph/ceph.conf`.
Keep secrets out of Git, command arguments and logs. The `--ceph.pools`
filter limits discovery and does not grant or restrict Ceph permissions.

Test as the service account with one real image from the XML.

```sh
image=volumes/volume-UUID
rbd_read() {
  sudo -u libvirt-exporter rbd --conf /etc/ceph/ceph.conf \
    --id metrics --keyring /etc/ceph/ceph.client.metrics.keyring "$@"
}
sudo -u libvirt-exporter test -r /var/run/libvirt/libvirt-sock-ro
rbd_read info "$image" --format json
```

Check that `features` contains `fast-diff` and `flags` is empty before
running the next command. Without fast-diff, a usage query can scan many
objects. See the [Ceph rbd manual](https://docs.ceph.com/en/squid/man/8/rbd/).

```sh
rbd_read du "$image" --format json --merge-snapshots
```

Expect one image row with the same ID and size as reported by `info`.
The exporter uses `used_size` and `provisioned_size` in bytes and reads
`snapshot_count` from `info`.

## 3. Start a trial endpoint

Run the commands in this section **on one compute host**, in the host OS
outside the Kolla containers. The host must have the local libvirt socket,
the exporter binary from section 1, `ceph-common` and the monitoring files
from section 2. A Kolla-Ansible deployment node or Prometheus server
cannot use another machine's local libvirt socket.

On Ubuntu, install the tools and verify them as the service user.

```sh
sudo apt-get install --no-install-recommends ceph-common
sudo -u libvirt-exporter rbd --version
sudo -u libvirt-exporter ceph-conf -c /etc/ceph/ceph.conf -n client.metrics --lookup mon_host
sudo -u libvirt-exporter test -r /etc/ceph/ceph.client.metrics.keyring
```

Save this **optional trial unit** on that compute as
`/etc/systemd/system/libvirt-exporter-rbd.service`. It uses a separate
loopback port. Run the curl commands on the same compute. Leave the
production listener in place during the test. If port 19000 is occupied,
choose a free port and update both the unit and the curl commands.

```ini
[Unit]
Description=Prometheus libvirt exporter with Ceph RBD usage
After=network-online.target

[Service]
User=libvirt-exporter
ExecStart=/usr/local/bin/prometheus-libvirt-exporter-rbd \
  --web.listen-address=127.0.0.1:19000 \
  --libvirt.uri=/var/run/libvirt/libvirt-sock-ro \
  --collector.ceph-rbd \
  --ceph.conf=/etc/ceph/ceph.conf \
  --ceph.user=metrics \
  --ceph.keyring=/etc/ceph/ceph.client.metrics.keyring \
  --ceph.pools=volumes,vms \
  --ceph.refresh-interval=10m \
  --ceph.timeout=20s
Restart=on-failure
RestartSec=10s

[Install]
WantedBy=multi-user.target
```

`--ceph.user` takes the ID without `client.`. Omitting the keyring flag
uses the Ceph client lookup rules. Omitting the pool list allows all
accessible pools. Refresh interval and command timeout must be positive.

```sh
sudo systemctl daemon-reload
sudo systemctl start libvirt-exporter-rbd
curl -fsS http://127.0.0.1:19000/metrics | grep '^libvirt_up'
# Repeat after the first background scan completes.
curl -fsS http://127.0.0.1:19000/metrics | grep '^libvirt_domain_rbd_'
sudo journalctl -u libvirt-exporter-rbd -n 30 --no-pager
```

The first successful libvirt scrape starts a scan. Later scrapes return
the last completed result while one scan runs in the background. The
interval is measured between scan starts. Without scrapes there are no
new scans. The timeout applies to each CLI call, so scanning many images
can take longer than one timeout. Restarting clears the cache.

### Multiple Ceph clusters

Use this mode when one compute can attach images from different clusters,
including disks on the same VM with identical pool and image names.
Inspect each disk's `source` and its nested `host` elements.

```xml
<source protocol="rbd" name="volumes/volume-123">
  <host name="192.0.2.11" port="6789"/>
  <host name="192.0.2.12" port="6789"/>
</source>
```

Create `/etc/libvirt-exporter/clusters.yml` on the compute.
Keep each cluster name consistent across computes. Give the exporter
read-only access to each configuration and keyring. Use a dedicated
Ceph client per cluster and mount these files read-only in containers.

```yaml
clusters:
  - name: ceph-ssd
    conf: /etc/ceph/ssd.conf
    user: metrics
    keyring: /etc/ceph/ssd.client.metrics.keyring
    pools: [volumes, vms]
    refresh_interval: 10m
    timeout: 20s
  - name: ceph-hdd
    conf: /etc/ceph/hdd.conf
    user: metrics
    keyring: /etc/ceph/hdd.client.metrics.keyring
    pools: [volumes, vms]
    refresh_interval: 15m
```

When `monitors` is omitted, the exporter runs `ceph-conf` once per
cluster at startup. For the first entry the equivalent check on the host is

```sh
sudo -u libvirt-exporter ceph-conf -c /etc/ceph/ssd.conf -n client.metrics --lookup mon_host
```

The lookup reads the local configuration. It supports v1/v2 address
vectors, IP addresses and hostnames. A bare host matches ports 6789 and
3300. Restart the service after changing `mon_host` or the YAML file.
A failed lookup, empty result or conflicting endpoints prevent startup.
To bypass discovery for one cluster, add a non-empty list such as
`monitors: ["192.0.2.11:6789", "192.0.2.12:6789"]` to that entry.
This replaces the discovered list. For the Docker deployment, use the
`ceph` image target and mount the YAML, Ceph configs and keyrings at
the paths the exporter sees inside its own container.

Replace the single-cluster `--ceph.*` flags in the service command.
Combining those flags with the YAML file fails at startup. Restart the
exporter after editing this file. A trial listener can run separately.

```sh
./prometheus-libvirt-exporter --web.listen-address=127.0.0.1:19000 \
  --collector.ceph-rbd --ceph.config.file=/etc/libvirt-exporter/clusters.yml
```

Every monitor on a disk must match the same configured cluster. A subset
of that cluster's endpoints is sufficient. Use exact host and port pairs,
including brackets for IPv6, such as `[2001:db8::1]:6789`. Hostnames
are case insensitive. DNS aliases and IP addresses are distinct.
The collector passes the selected monitor list to `rbd -m` and uses
the selected configuration and keyring for both commands.

- Duplicate names or monitor endpoints prevent startup. Configure only
  local backends per compute when independent networks reuse addresses.
- Missing, unknown or mixed monitors skip the disk before any CLI call.
  Alert on `libvirt_domain_rbd_routing_errors > 0`. Check the XML against
  the effective `mon_host` or manual override whenever a monitor changes.
- Each cluster has its own cache, refresh interval (default 10m) and
  command timeout (default 20s). Omitted or empty pools allow all
  accessible pools. A slow cluster can finish after the other clusters.
- A disk that disappears or moves to another cluster stops contributing
  its previous samples on the next scrape. New usage appears when the
  destination cluster finishes its next applicable scan.

Expect a new `ceph_cluster` label on usage and scan metrics. Check
`libvirt_domain_rbd_collector_disks` and the last update timestamp for
each expected cluster. Verify a sample per cluster with the matching
keyring. To roll back to single-cluster flags, first confirm that every
selected disk belongs to that one cluster.

### Enable RBD on the existing host service

After verifying the trial, stop it with
`sudo systemctl stop libvirt-exporter-rbd.service`. Check the installed
command with `systemctl cat prometheus-libvirt-exporter`. Confirm the
installed binary supports `--ceph.config.file` and automatic discovery.
Use `sudo systemctl edit prometheus-libvirt-exporter` on the compute to
override the command. Copy your existing binary path and arguments,
including any web authentication flags, then append the RBD options.
The following example assumes an installation under `/opt` on port 9000.

```ini
[Service]
ExecStart=
ExecStart=/opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter \
  --web.listen-address=:9000 \
  --libvirt.uri=/var/run/libvirt/libvirt-sock-ro \
  --collector.ceph-rbd \
  --ceph.config.file=/etc/libvirt-exporter/clusters.yml
```

Keep the monitoring files readable by the service account. Restart and
verify one compute before repeating the procedure on the next host.
Adapt curl for authenticated HTTPS when enabled.

```sh
sudo systemctl daemon-reload
sudo systemctl restart prometheus-libvirt-exporter
curl -fsS http://127.0.0.1:9000/metrics | grep '^libvirt_exporter_scrape_success'
# Repeat after the first scan completes.
curl -fsS http://127.0.0.1:9000/metrics | grep '^libvirt_domain_rbd_'
```

## 4. Verify Prometheus and switch dashboards

On the Prometheus server, keep your existing libvirt scrape job if the
address and port are unchanged. For a new job use the compute management
address and production port. Restrict network access to trusted scrapers.

```yaml
scrape_configs:
  - job_name: libvirt
    scrape_interval: 30s
    static_configs:
      - targets: ['compute01.example.org:9000']
```

Replace `libvirt` in these expressions with your actual job name. Compare
the same pool, image and host against the CLI output within a refresh
interval. The [metric reference](../README.md#optional-ceph-rbd-collector)
lists all seven gauges and their labels.

### Usage per attached disk in percent

```promql
100 * libvirt_domain_rbd_used_bytes{job="libvirt"}
  / (libvirt_domain_rbd_provisioned_bytes{job="libvirt"} > 0)
```

### Used GiB per pool, counting shared images once

The query keeps clusters separate and also works with the original
single-cluster labels. Adjust the 25-minute freshness limit for your
longest refresh interval and scan duration.

```promql
sum by (ceph_cluster, pool) (
  max by (ceph_cluster, pool, image) (
    libvirt_domain_rbd_used_bytes{job="libvirt"}
    and on (job, instance, ceph_cluster)
    (time() - libvirt_domain_rbd_last_update_timestamp_seconds{job="libvirt"} < 1500)
  )
) / 1024^3
```

### Check collection health

```promql
libvirt_domain_rbd_collector_errors{job="libvirt"}
  + libvirt_domain_rbd_collector_skipped{job="libvirt"}
```

A recent timestamp can still represent a partial scan. Monitor errors,
skips and missing timestamps separately. Allow for the first scan after
a restart. For example, find reachable targets with no completed scan.

```promql
(up{job="libvirt"} == 1)
  unless on (job, instance)
  libvirt_domain_rbd_last_update_timestamp_seconds{job="libvirt"}
```

If migrating from a node_exporter textfile collector, compare counts by
host and a few image values across both jobs. Update all RBD panel and
alert selectors, including timestamp filters, to the new job. Retire the
old timer and its generated RBD textfile only after verification. Leave
unrelated node_exporter metrics in place. Avoid scraping two exporters
for the same libvirt metrics after cutover.

## Troubleshooting and rollback

| Symptom | Check |
|---|---|
| No RBD metrics | Confirm the flag, a successful libvirt scrape and a completed scan. Check service logs. |
| Zero disks | Check active domains and their XML. Only disks with device `disk` and protocol `rbd` qualify. |
| Skipped disks | Check the pool filter, source syntax, fast-diff and image flags. |
| Query errors | Repeat both CLI calls as the service user. Check PATH, keyring, permissions, CLI JSON fields and connectivity. |
| Stale data | Check target health, scrape frequency and scan duration. An in-progress scan retains the previous result. |

To end the trial, stop the separate service and remove its test scrape
target. For an existing service, remove `--collector.ceph-rbd`, reload
systemd if the unit changed and restart the exporter. Restore the previous
job selectors and textfile collector if rolling back a migration. No VM
restart or Ceph image feature change is needed.

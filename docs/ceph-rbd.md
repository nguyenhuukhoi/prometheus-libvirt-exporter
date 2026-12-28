# Monitor Ceph RBD with one libvirt exporter per compute

Choose **one** installation method on each compute host. Both serve the
existing Libvirt metrics and Ceph RBD metrics together at `/metrics` on
port `9000`. No guest agent or separate disk exporter is required.

| Method | Where the exporter runs | Where to install Ceph tools |
| --- | --- | --- |
| [Option A (systemd)](#option-a-systemd) | Directly on the compute OS | Install `ceph-common` on the host |
| [Option B (Docker)](#option-b-docker) | In a dedicated container on the compute | The `ceph` image includes `ceph-common` |

For a first install, start with [the installer guide](#install-with-installsh).
If you already have a deployment, use the [manual systemd](#manual-systemd-installation-or-upgrade)
or [manual Docker](#manual-docker-deployment-without-the-installer) instructions.
For a Kolla deployment, run the compute commands in a shell on the hypervisor
outside the Kolla containers. The deployment node and Prometheus server do
not have access to that host's local libvirt socket.

RBD usage describes the storage allocated to images attached to active
domains. It includes merged snapshots and excludes replication overhead.
The percentage can exceed 100%. Use guest filesystem metrics for disk-full
alerts. Unattached volumes and powered-off VMs are outside this view.

## Install with install.sh

Run the script on **each compute**. Choose one exporter mode. The script
looks for a running `nova_libvirt` in Docker, then Podman. If neither
lookup succeeds, it assumes native libvirt. On Kolla, use an explicit
`--runtime` if you want the check to stop when the container is unavailable.

| Libvirt on this compute | Exporter mode | Identity used for socket and Ceph access |
| --- | --- | --- |
| Native | `--systemd` | Local `libvirt-exporter` account |
| Native | `--docker` | Numeric UID and primary GID of the local account |
| Kolla | `--systemd` | Local account matching both IDs of `prometheus` in `nova_libvirt` |
| Kolla | `--docker` | Both IDs passed directly to Docker. No host exporter account is required |

### Prepare the compute

1. Follow [shared preparation](#shared-preparation) to check the socket,
   verify ID ownership and configure the Ceph client, keyring and
   `/etc/libvirt-exporter/clusters.yml`. The same commands work with
   [multiple backends](#multiple-ceph-clusters).
2. For systemd, [build the binary](#build-on-linux) and
   [install ceph-common](#install-or-upgrade-on-the-compute-os).
   For Docker, [pull](#b1-pull-an-existing-image) or
   [build](#b2-build-the-ceph-image-from-source) a Ceph image and
   [verify it](#verify-the-image-on-the-compute). Keep its local tag in
   `$image`. The binary or image must support `--check-config`.
3. Run from the checkout or copy `install.sh` from the matching source
   revision to the compute. For a registry deployment you only need
   the script and the local image. Run `bash ./install.sh --help` to
   inspect the options. If the executable bit was lost during transfer,
   run `chmod +x ./install.sh`.
4. Restrict TCP port 9000 to trusted scrapers before installation.
   The installer listens on all interfaces and requires a free port.
   It uses `ss` to verify the listener and `curl` for plain HTTP scrapes.

### Check access and install

Choose **one** block below. The first command is optional. It runs the
real exporter with `--check-config` without binding a port, creating
accounts or replacing a running exporter. Each install repeats the check.
If the selected mode needs a host account, create it during
[compute preparation](#on-the-compute-host) before using `--check-only`.

**Systemd** runs the host binary. By default the script looks for
`./prometheus-libvirt-exporter`. It stages a temporary copy under /opt
so the service user can run the check even from a checkout under /root.

```sh
# Test the service user's access to libvirt, the Ceph files and an eligible RBD image.
sudo ./install.sh --systemd --check-only --ceph-config /etc/libvirt-exporter/clusters.yml

# Install the binary under /opt and start prometheus-libvirt-exporter.service.
sudo ./install.sh --systemd --ceph-config /etc/libvirt-exporter/clusters.yml
```

**Docker** uses a local image. The script resolves the image ID, uses
host networking and mounts the socket and /etc/libvirt-exporter read-only.
Keep all referenced files there, including certificates, and exclude
unrelated secrets. No host exporter binary or host Ceph CLI is required.

```sh
# Check the selected image in a temporary container with the actual mounts.
sudo ./install.sh --docker --image "${image:?select the Ceph image}" \
  --check-only --ceph-config /etc/libvirt-exporter/clusters.yml

# Start one container named prometheus-libvirt-exporter using the verified image.
sudo ./install.sh --docker --image "${image:?select the Ceph image}" \
  --ceph-config /etc/libvirt-exporter/clusters.yml
```

### Installer options

Use the same overrides for the check and installation.

| Option | When to use it |
| --- | --- |
| `--ceph-config PATH` | Enables RBD metrics with a single or multi-cluster YAML file. Omitting this flag disables Ceph collection. |
| `--web-config /etc/libvirt-exporter/web.yml` | Enables [authentication or TLS](web-config.md). For Docker, both YAML files must be under /etc/libvirt-exporter. |
| `--binary PATH` | Selects a different local binary for systemd. |
| `--image REPOSITORY:TAG` | Selects a locally available Docker image. With Ceph enabled, the default is `prometheus-libvirt-exporter:local-ceph`. |
| `--runtime host`, `--runtime docker`, `--runtime podman` | Specifies where libvirt runs. For example, `--docker --runtime podman` launches the exporter with Docker and discovers libvirt in Podman. |
| `--container NAME` | Overrides the libvirt container name `nova_libvirt`. |
| `--socket PATH` | Selects a read-only Unix socket ending in `-sock-ro` if automatic detection picks the wrong socket. |
| `--user NAME` | Selects a different host account when the mode uses one. Adjust file permissions accordingly. |
| `--uid N --gid N` | Overrides both numeric IDs together. Docker uses the pair directly. For systemd, existing account IDs must match. |

On first install the script can create a missing host account and group.
It leaves existing IDs and Polkit rules unchanged. New accounts and groups
remain if a later step fails. If the host account has different IDs from
Kolla, see [compute preparation](#on-the-compute-host) before retrying.

### Verify the installation

The check runs `rbd info` on at most one eligible active disk per cluster.
An image access warning means that cluster still needs verification.
The check skips `rbd du`. After startup, the installer checks the listener
and plain HTTP scrape before enabling systemd at boot or setting Docker's
`unless-stopped` restart policy. With a web config, it checks the listener
only. Verify authenticated metrics separately.

Continue to [verify collection](#verify-collection) after the first RBD
scan. Skip the manual installation steps. A failed startup can leave
service files or a stopped container for inspection. Check
`sudo journalctl -u prometheus-libvirt-exporter -n 30` or
`sudo docker logs --tail 30 prometheus-libvirt-exporter` before retrying.

## Shared preparation

### Clone the source on the build machine

If you already have a Ceph-enabled image in a registry, you can skip the
source build. Copy the matching `install.sh` to the compute for scripted
deployment or use the manual Docker commands without it.

For a source build, run this once on the machine where you
will build the binary or image. If you build directly on the compute,
run it there. Replace `BRANCH_OR_TAG` with a branch or tag that includes
the Ceph RBD collector and monitor discovery.

```sh
git clone -b BRANCH_OR_TAG \
  https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter
```

### On the compute host

Check which service owns port 9000 before installing. Save the current
binary, service settings or container image for rollback. Reuse an existing
`libvirt-exporter` account when available.

```sh
sudo ss -ltnp 'sport = :9000'
if sudo test -S /run/libvirt/libvirt-sock-ro; then
  echo "OK: found the libvirt read-only socket"
else
  echo "ERROR: could not verify /run/libvirt/libvirt-sock-ro as a Unix socket" >&2
fi
```

Continue only if the socket check prints OK. This checks the file type
only. Verify the exporter's access later with `libvirt_exporter_scrape_success`.

**Kolla with Docker or Podman**. The installer reads both IDs automatically.
Use the following commands to verify ownership before granting access to
Ceph files or running the manual Docker examples. Run on each compute in
the same shell. Substitute `podman` if it runs the libvirt daemon.
These examples assume shared user namespaces. With remapping, verify
the translated IDs and socket permissions separately.

```sh
# Read the actual monitoring UID and primary GID. They may differ.
monitor_uid=$(sudo docker exec nova_libvirt id -u prometheus) || exit 1
monitor_gid=$(sudo docker exec nova_libvirt id -g prometheus) || exit 1
test "$monitor_uid" -gt 0 && test "$monitor_gid" -gt 0 || exit 1
exporter_user="$monitor_uid:$monitor_gid"
echo "Kolla prometheus UID:GID = $exporter_user"

# Look up the numeric IDs on the compute host, outside nova_libvirt.
getent passwd "$monitor_uid" || {
  [ "$?" -eq 2 ] || exit 1
  echo "No host user found for UID $monitor_uid"
}
getent group "$monitor_gid" || {
  [ "$?" -eq 2 ] || exit 1
  echo "No host group found for GID $monitor_gid"
}
```

Example output on a compute where neither numeric ID resolves locally

```text
Kolla prometheus UID:GID = 42472:42472
No host user found for UID 42472
No host group found for GID 42472
```

**Both “No host” messages are expected on a fresh compute.** The first
line confirms that Kolla resolved `prometheus`. The next two lines mean
the host found no account with that UID and no group with that GID.
The numbers are examples. Use the values returned on your compute.
If either lookup prints an existing record, verify its owner and group
members before granting access to Ceph keyrings. Stop if an unrelated
account or group would gain access.

**Kolla + Docker exporter**. Skip host account creation. The installer
passes the detected pair directly to Docker. For manual deployment use
`--user "$exporter_user"`. Continue to the configuration directories below
and use `$monitor_gid` for file access.

**Kolla + systemd exporter**. Also check the account and group **by name**.
The numeric lookups above cannot tell whether the name `libvirt-exporter`
is already in use with different IDs.

```sh
# Compare the host UID and primary GID with the Kolla pair printed above.
if getent passwd libvirt-exporter >/dev/null; then
  id libvirt-exporter
else
  [ "$?" -eq 2 ] || exit 1
  echo "Host user name libvirt-exporter is available"
fi
getent group libvirt-exporter || {
  [ "$?" -eq 2 ] || exit 1
  echo "Host group name libvirt-exporter is available"
}
```

| Host result | Next step for systemd |
| --- | --- |
| Both names and both numeric IDs are available | Create the account and group below before the standalone check. |
| The existing account has the same UID and primary GID as Kolla | Reuse it and skip creation. |
| The account has different IDs, for example `996:986` while Kolla reports `42472:42472` | Stop. The installer preserves the existing account and rejects the mismatch even if both numeric lookups printed “No host”. |
| Only the group name exists, or another identity owns either ID | Resolve the conflict before creating the account. Do not reassign IDs or change an unrelated group. |

Run these commands **only for the first row**.

```sh
sudo groupadd --system --gid "$monitor_gid" libvirt-exporter &&
  sudo useradd --system --uid "$monitor_uid" --gid "$monitor_gid" \
    --no-create-home --shell /usr/sbin/nologin libvirt-exporter
```

**Native libvirt only**. Use a local account authorized for read-only access.

```sh
id libvirt-exporter >/dev/null 2>&1 || sudo useradd --system --user-group --no-create-home \
  --shell /usr/sbin/nologin libvirt-exporter
monitor_uid=$(id -u libvirt-exporter) || exit 1
monitor_gid=$(id -g libvirt-exporter) || exit 1
exporter_user="$monitor_uid:$monitor_gid"
```

**Both installation methods**. Create the configuration directories with
the verified numeric group. For systemd, confirm the account has that group.

```sh
sudo install -d -o root -g "${monitor_gid:?set the monitoring GID first}" -m 0750 \
  /etc/libvirt-exporter /etc/libvirt-exporter/ceph
```

Verify read-only monitoring access (`org.libvirt.unix.monitor` with Polkit).
The exporter itself needs no Docker daemon access. The Linux identity
and Ceph client ID are independent.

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

### On the Ceph administration host

Use an identity authorized to create clients on the storage cluster.
Verify the FSID against the intended cluster. Replace `volumes` and `vms`
with the actual pools in **both** the capabilities and the YAML file.
Run once per cluster. The [read-only RBD profile](https://docs.ceph.com/en/squid/rados/operations/user-management/)
can read image data, so limit access to the required pools.

```sh
ceph fsid
umask 077
ceph auth get-or-create client.libvirt-exporter \
  mon 'allow r' \
  osd 'profile rbd-read-only pool=volumes, profile rbd-read-only pool=vms' \
  -o primary.client.libvirt-exporter.keyring
```

If Ceph returns `EACCES`, have the cluster administrator provision this
client. Do not distribute an administrator key or reuse the Cinder key.
Use your secret deployment mechanism to deliver the keyring and matching
Ceph configuration to each compute. Keep keys out of Git and shell output.

### Configure each compute

Use these paths on the compute for both installation methods. Set owner
`root`, the verified monitoring group and mode `0640` on each file. A Docker deployment
mounts this dedicated directory read-only at the same path.

```text
/etc/libvirt-exporter/
  clusters.yml
  ceph/
    primary.conf
    primary.client.libvirt-exporter.keyring
```

Save the following as `/etc/libvirt-exporter/clusters.yml`. Use the Ceph
client ID without the `client.` prefix. Pool filters limit collection.
Ceph capabilities control access.

```yaml
clusters:
  - name: primary
    conf: /etc/libvirt-exporter/ceph/primary.conf
    user: libvirt-exporter
    keyring: /etc/libvirt-exporter/ceph/primary.client.libvirt-exporter.keyring
    pools: [volumes, vms]
    refresh_interval: 10m
    timeout: 20s
```

```bash
sudo chown "root:${monitor_gid:?set the monitoring GID first}" /etc/libvirt-exporter/clusters.yml \
  /etc/libvirt-exporter/ceph/primary.{conf,client.libvirt-exporter.keyring}
sudo chmod 0640 /etc/libvirt-exporter/clusters.yml \
  /etc/libvirt-exporter/ceph/primary.{conf,client.libvirt-exporter.keyring}
```

### Multiple Ceph clusters

For two backends, use this complete `clusters.yml` in place of the
single-cluster example above. Both clusters use the default 10-minute
refresh interval and maintain independent caches.
Install the configuration and dedicated keyring for each cluster with
the same permissions. Keep cluster names consistent across computes.

```yaml
clusters:
  - name: primary
    conf: /etc/libvirt-exporter/ceph/primary.conf
    user: libvirt-exporter
    keyring: /etc/libvirt-exporter/ceph/primary.client.libvirt-exporter.keyring
    pools: [volumes, vms]
    refresh_interval: 10m
    timeout: 20s

  - name: secondary
    conf: /etc/libvirt-exporter/ceph/secondary.conf
    user: libvirt-exporter
    keyring: /etc/libvirt-exporter/ceph/secondary.client.libvirt-exporter.keyring
    pools: [volumes, vms]
    refresh_interval: 10m
    timeout: 20s
```

#### How refresh intervals work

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

#### How disks are matched to clusters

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
or `--ceph.config.file`. The examples below use YAML throughout.

## Option A (systemd)

### Build on Linux

From the [cloned repository](#clone-the-source-on-the-build-machine)
with Go 1.26 or 1.27, build the whole package
for the compute's architecture. Transfer the resulting binary to the
compute if using a separate build machine.

```sh
CGO_ENABLED=0 go build -trimpath -mod=vendor \
  -ldflags="-s -w -X main.revision=$(git rev-parse --short HEAD)" \
  -o prometheus-libvirt-exporter .
```

Optional checks on the build machine

- `go test -mod=vendor -race ./...` runs the test suite with data race
  detection. On Linux it requires cgo and a C compiler.
- `./prometheus-libvirt-exporter --version` prints the version and embedded
  Git revision, then exits. Compare the revision with `git rev-parse --short HEAD`
  before installing. This check does not connect to libvirt or Ceph.

### Install or upgrade on the compute OS

These package commands target Ubuntu. The host needs access to the
Ceph monitors and OSDs. Tools inside `nova_compute` are unavailable
to this service.

```sh
sudo apt-get update
sudo apt-get install --no-install-recommends ceph-common
sudo -u libvirt-exporter rbd --version
sudo -u libvirt-exporter ceph-conf -c /etc/libvirt-exporter/ceph/primary.conf \
  -n client.libvirt-exporter --lookup mon_host
```

For a first installation with the script, continue with the
[systemd installer commands](#check-access-and-install).

#### Manual systemd installation or upgrade

For a manual installation or upgrade, copy the tested binary into /opt.

```sh
sudo install -d -m 0755 /opt/prometheus-libvirt-exporter
sudo install -m 0755 prometheus-libvirt-exporter \
  /opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter
```

For a binary-only upgrade, keep the existing unit and configuration.
After `install` succeeds, run `sudo systemctl restart prometheus-libvirt-exporter`
to load the new binary, then [verify collection](#verify-collection).

Use **one** unit at `/etc/systemd/system/prometheus-libvirt-exporter.service`.
If it exists, update it in place. Check `systemctl cat prometheus-libvirt-exporter`
for existing overrides and preserve any TLS, authentication and site-specific
flags. Restrict port 9000 to trusted scrapers. See [web configuration](web-config.md).

```ini
[Unit]
Description=Prometheus Libvirt Exporter
Wants=network-online.target
After=network-online.target

[Service]
User=libvirt-exporter
Group=libvirt-exporter
ExecStart=/opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter \
  --web.listen-address=:9000 \
  --libvirt.uri=/run/libvirt/libvirt-sock-ro \
  --collector.ceph-rbd \
  --ceph.config.file=/etc/libvirt-exporter/clusters.yml
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

If switching from Option B, stop and remove the exporter container first.
Then start the host service and proceed to [verification](#verify-collection).

```sh
sudo systemctl daemon-reload
sudo systemctl enable prometheus-libvirt-exporter
sudo systemctl restart prometheus-libvirt-exporter
sudo systemctl is-active prometheus-libvirt-exporter
sudo journalctl -u prometheus-libvirt-exporter -n 20 --no-pager
```

## Option B (Docker)

Choose B1 or B2, then verify the image and start one container.

### B1. Pull an existing image

On the compute, replace the example registry, repository and tag with
your published Ceph-enabled image. For a private registry, authenticate
first with `sudo docker login registry.example.com` using your registry
hostname. Use a versioned tag or a pinned digest for repeatable deployments.

```sh
image='registry.example.com/monitoring/prometheus-libvirt-exporter:VERSION-ceph'
sudo docker pull "$image"
```

Continue with [image verification](#verify-the-image-on-the-compute).
This path requires neither Git nor Go on the compute.

### B2. Build the Ceph image from source

From the [cloned repository](#clone-the-source-on-the-build-machine),
build the `ceph` target to include both `rbd` and `ceph-conf`. The default
scratch image supports libvirt only. These build arguments select the
client inside the image. They leave the Ceph cluster and host packages
unchanged. Use one client release per image, including when monitoring
multiple clusters.

| `CEPH_RELEASE` | Client series | Runtime base | Tested client on linux/amd64 |
| --- | --- | --- | --- |
| `reef` | 18.x | [Debian 13](https://packages.debian.org/trixie/ceph-common) | 18.2.7 |
| `squid` (default) | 19.x | [Ubuntu 24.04](https://packages.ubuntu.com/noble-updates/ceph-common) | 19.2.3 |
| `tentacle` | 20.x | [Ubuntu 26.04](https://packages.ubuntu.com/resolute/ceph-common) | 20.2.0 |

Set `release` to the desired series. Without `CEPH_VERSION`, a fresh
build selects the latest matching package in the distribution repositories.
The example uses host networking because some Kolla hosts disable the
Docker bridge. On a standard Docker host you can omit `--network=host`.

```sh
release=squid
image="libvirt-exporter:$(git rev-parse --short HEAD)-$release"
sudo docker build --network=host -f docker/Dockerfile --target ceph \
  --build-arg CEPH_RELEASE="$release" \
  --build-arg REVISION="$(git rev-parse --short HEAD)" -t "$image" .
```

To pin a specific client, pass the upstream version or the full package
version. For example, `19.2.3` allows distribution updates to that patch
release, while `19.2.3-0ubuntu0.24.04.3` selects one Ubuntu package build.
The requested version must exist for the selected release and architecture.
An unavailable version fails the build and lists the available packages.

```sh
image="libvirt-exporter:$(git rev-parse --short HEAD)-squid-19.2.3"
sudo docker build --network=host -f docker/Dockerfile --target ceph \
  --build-arg CEPH_RELEASE=squid --build-arg CEPH_VERSION=19.2.3 \
  --build-arg REVISION="$(git rev-parse --short HEAD)" -t "$image" .
```

With Task, use `CEPH_RELEASE=squid CEPH_VERSION=19.2.3 task docker`.
The Ceph image tag for this command is `prometheus-libvirt-exporter:local-ceph`.
Build arguments apply during the build only. For a registry deployment,
pull a tag or digest containing the desired client. To check the exact
installed package revision, run
`sudo docker run --rm --network none --entrypoint dpkg-query "$image" -W ceph-common`.

### Verify the image on the compute

If you built elsewhere, transfer the image to the compute and set
`image` to its local tag. For either option, run these checks before
stopping any existing service. Confirm that the exporter and both Ceph
tools report their versions.

```sh
sudo docker run --rm --network none "$image" --version
sudo docker run --rm --network none --entrypoint rbd "$image" --version
sudo docker run --rm --network none --entrypoint ceph-conf "$image" --version
```

### Run the container on the compute

Keep `$image` set to the verified local image. For a first installation
with the script, continue with the [Docker installer commands](#check-access-and-install).

#### Manual Docker deployment without the installer

Use the same shell so `$exporter_user` contains the
[pair resolved on this compute](#on-the-compute-host).
Preserve existing web flags and mount the corresponding certificates if required.

Test the image and its mounts before replacing the current service.
This exits without opening port 9000. An image access warning means the
cluster still needs verification with an eligible running VM.

```sh
sudo docker run --rm --network host --read-only \
  --cap-drop ALL --security-opt no-new-privileges \
  --user "${exporter_user:?resolve UID and GID first}" \
  --mount type=bind,src=/run/libvirt/libvirt-sock-ro,dst=/run/libvirt/libvirt-sock-ro,readonly \
  --mount type=bind,src=/etc/libvirt-exporter,dst=/etc/libvirt-exporter,readonly \
  "$image" --check-config --libvirt.uri=/run/libvirt/libvirt-sock-ro \
  --collector.ceph-rbd --ceph.config.file=/etc/libvirt-exporter/clusters.yml
```

If switching from Option A, run
`sudo systemctl disable --now prometheus-libvirt-exporter` first. If
replacing a previous Docker installation, stop and remove its exporter
container before starting the replacement.

```sh
sudo docker run -d --name prometheus-libvirt-exporter \
  --restart unless-stopped --network host --read-only \
  --cap-drop ALL --security-opt no-new-privileges \
  --user "${exporter_user:?resolve UID and GID first}" \
  --mount type=bind,src=/run/libvirt/libvirt-sock-ro,dst=/run/libvirt/libvirt-sock-ro,readonly \
  --mount type=bind,src=/etc/libvirt-exporter,dst=/etc/libvirt-exporter,readonly \
  "$image" --web.listen-address=:9000 \
  --libvirt.uri=/run/libvirt/libvirt-sock-ro \
  --collector.ceph-rbd \
  --ceph.config.file=/etc/libvirt-exporter/clusters.yml
sudo docker logs --tail 20 prometheus-libvirt-exporter
```

## Verify collection

These local checks use loopback because both installation examples
listen on all interfaces (`:9000`). If you bind only to the compute's
management IP, use that IP instead. Adapt curl for authenticated HTTPS
when enabled. A successful first scrape triggers
the background scan. Repeat the metrics request after the scan completes.

```sh
curl -fsS http://127.0.0.1:9000/-/ready
curl -fsS http://127.0.0.1:9000/metrics | grep '^libvirt_exporter_scrape_success'
curl -fsS http://127.0.0.1:9000/metrics | grep '^libvirt_domain_rbd_'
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
Run these commands in Bash on the compute. Choose the matching prefix
for your installation and replace the image name.

```bash
# Option A
runner=(sudo -u libvirt-exporter rbd)
# Option B only — use this line instead of the Option A assignment
# runner=(sudo docker exec prometheus-libvirt-exporter rbd)

image=volumes/volume-UUID
rbd_read() {
  "${runner[@]}" --conf /etc/libvirt-exporter/ceph/primary.conf \
    --id libvirt-exporter \
    --keyring /etc/libvirt-exporter/ceph/primary.client.libvirt-exporter.keyring "$@"
}
rbd_read info "$image" --format json
```

Confirm `features` contains `fast-diff` and `flags` is empty before
running `rbd_read du "$image" --format json --merge-snapshots`. A full
scan without fast-diff can be expensive. Compare `used_size` with
`libvirt_domain_rbd_used_bytes` for the same host, cluster, pool and image.

## Prometheus and dashboards

On the Prometheus server, keep your existing libvirt scrape job if the
address and port are unchanged. For a new job use the compute management
address and production port. Restrict network access to trusted scrapers.

From the Prometheus server, replace `compute01.example.org` with the
compute's management IP or DNS name and verify the network path.
For HTTPS, use the [TLS and authentication settings](web-config.md).

```sh
curl -fsS http://compute01.example.org:9000/metrics | grep '^libvirt_exporter_scrape_success 1$'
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
interval. The [metric reference](../README.md#optional-ceph-rbd-collector)
lists the gauges and their labels.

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

When migrating from a textfile collector, verify usable RBD samples before
switching dashboards and alerts to the libvirt job. After cutover, retire
only the obsolete RBD timer and its generated textfile. Leave unrelated
node_exporter metrics in place.

## Troubleshooting and rollback

- **Unknown UID or GID**. Compare both values with `docker exec nova_libvirt id prometheus`.
  A valid UID alone can still produce `Failed to find group record for gid`.
- **Libvirt access denied**. Check socket access and the service identity against
  the libvirt authorization policy. A container may need to be recreated
  if libvirt replaced the bind-mounted socket.
- **No disk usage**. Check the cluster label, pool allowlist, fast-diff,
  monitor matching and keyring permissions. Test the CLI using the same
  account and files as the exporter.
- **Startup fails**. Check for port conflicts, mixed legacy flags and YAML,
  missing `ceph-conf`, empty monitor lists or duplicate endpoints.

To roll back Option A, restore the saved binary and unit, reload systemd
and restart the same service. For Option B, stop and remove the exporter
container and repeat the run command with the previous image tag and
settings. To keep libvirt monitoring while disabling Ceph, remove both
`--collector.ceph-rbd` and `--ceph.config.file`, then restart the chosen
installation. Verify the same Prometheus target after rollback.

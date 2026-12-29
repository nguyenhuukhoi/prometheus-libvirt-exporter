# Monitor Ceph RBD with the libvirt exporter

## Overview

Run one exporter per compute for both libvirt and Ceph. Start with
[the installation check](#check-which-exporter-is-installed), then choose
one row below. Use the compute host's Bash shell unless a step names
another machine. Keep the same shell open so later commands can reuse
the variables you set. If a command fails, fix it before continuing.

Already collecting metrics? See [what each RBD metric measures](#rbd-metrics)
and [how to interpret a partial scan](#example-of-a-partial-scan).

| What is installed now? | Which steps should I follow? |
| --- | --- |
| You want systemd and have no unit yet, even if a binary exists under /opt | [A. Install on the host](#option-a-systemd) |
| A systemd service that needs Ceph enabled for the first time | [A. Configure the host](#option-a-systemd) and choose **A4b** |
| A new or existing Docker exporter | [B. Install or replace the container](#option-b-docker) |
| An existing systemd service already configured for Ceph | [Upgrade only the binary](#upgrade-an-existing-systemd-service) |

**Kolla users** can choose either A or B. Decide where to run the
**exporter**. Libvirt can stay in `nova_libvirt` in both cases.

**Which steps do I need on Kolla?** These examples assume one Ceph
cluster and an existing read-only Ceph client. Follow just one row.

| I have | Steps to follow |
| --- | --- |
| A Docker image in a registry | [B1a](#b1a-pull-from-your-registry) → **B1c → B2a → B3b → B3c**. Choose **B4a** for the installer or **B4b** for manual setup. |
| Source code for a Docker build | [B1b](#b1b-build-the-ceph-image-from-source) → **B1c → B2a → B3b → B3c**. Choose **B4a** or **B4b**. |
| A new host service | [Systemd step 1](#1-prepare-the-compute-and-binary) → **A2a → A3b → A3c**. Choose **A4a** for the installer or **A4c** for manual setup. |

Finish with **step 5** for [Docker](#5-verify-docker-and-rbd-metrics)
or [systemd](#5-verify-systemd-and-rbd-metrics). Replacing a Docker container always uses **B4b**.
For two clusters use **A3d** or **B3d** instead of the one-cluster YAML.
If you need a new client, do **A3a** or **B3a** first on the Ceph admin host.

### Check which exporter is installed

```bash
systemctl show prometheus-libvirt-exporter.service -p LoadState -p ActiveState
if command -v docker >/dev/null; then
  sudo docker ps -a --filter 'name=^/prometheus-libvirt-exporter$'
fi
```

`LoadState=loaded` means a unit exists even when stopped. The Docker
command checks only the example container name. If you used another name,
check `sudo docker ps -a` as well. If both deployments exist, identify
which serves Prometheus before changing either.

**Where the commands run**

| Location | What happens there |
| --- | --- |
| Compute host | Run the install commands and store `/etc/libvirt-exporter`. Systemd also runs the exporter and Ceph tools here in Option A. |
| Exporter container (Option B) | Runs the exporter and Ceph tools. It reads the host's config directory and libvirt socket through read-only mounts. |
| `nova_libvirt` (Kolla) | Runs libvirt. The commands using `docker exec nova_libvirt` inspect it from the compute host. |
| Ceph administration host | Create the read-only client if needed. Return to the compute for file installation. |

The systemd examples use a static account and an executable under
`/opt/prometheus-libvirt-exporter`. If your packaged unit uses
`/usr/bin` or `DynamicUser=yes`, keep its package upgrade procedure.
Adapt the Ceph flags and file access to that unit before restarting it.

### Before changing an existing installation

**Skip this section on a fresh compute.** Before changing files or
replacing an exporter, record its working URL, service or container name,
and whether it is running. Keep the previous Docker container in **B4b**.
A container backup alone cannot restore files mounted from the host.

Run this once on the compute. It makes a private copy of the standard
files that exist, including any keyrings. It does not stop the exporter.
If you use other paths, back those up separately.

```bash
(
  set -eu
  saved=$(sudo mktemp -d /root/libvirt-exporter-backup.XXXXXXXX)
  for path in /etc/libvirt-exporter \
    /etc/systemd/system/prometheus-libvirt-exporter.service \
    /etc/systemd/system/prometheus-libvirt-exporter.service.d \
    /opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter
  do
    if sudo test -e "$path"; then
      sudo cp -a --parents "$path" "$saved/"
      echo "Saved $path"
    fi
  done
  echo "Backup complete: $saved"
)
```

Keep the printed directory path. Confirm the files you plan to change
appear in the output. If the copy fails, stop before editing. Keep the
backup on the host, outside Git and Docker mounts. Save the current
Prometheus job separately if you plan to change it.
[Restore the previous exporter](#restore-the-previous-exporter) if verification fails.

## Option A (systemd)

Run the exporter on the compute OS. Keep any existing service account
and configuration files that are already correct.

### 1. Prepare the compute and binary

Run on the compute, outside any Kolla containers. Use Bash and keep
the same shell open. Restrict TCP port 9000 to trusted scrapers. Stop
if an unrelated service owns it or the socket check fails.

```bash
sudo ss -H -ltnp 'sport = :9000'
sudo test -S /run/libvirt/libvirt-sock-ro && echo "Socket found" || echo "STOP: check the socket path"
```

No output from `ss` means port 9000 is free. An existing exporter can
keep serving while you run the access check. Only one process can listen
on the same address and port. `test -S` checks that the path is a socket.
The access check in **step 4** verifies that the exporter can use it.

On Ubuntu, install the host Ceph tools and verification utilities.

```bash
sudo apt-get update
sudo apt-get install --no-install-recommends ceph-common curl iproute2 util-linux
```

For **A4a** or **A4b**, put the binary and its matching `install.sh`
in the same directory. **A4c** only needs the binary. If you have the
required files, continue to **step 2**.

#### A1. Build from source if you need a binary

Replace `BRANCH_OR_TAG` with your release or branch. Use Linux and Go
1.26 or 1.27 for the compute architecture. Skip cloning if already checked out.

```bash
git clone -b BRANCH_OR_TAG https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter
```

```bash
CGO_ENABLED=0 go build -trimpath -mod=vendor \
  -ldflags="-s -w -X main.revision=$(git rev-parse --short HEAD)" \
  -o prometheus-libvirt-exporter .
./prometheus-libvirt-exporter --version
```

Optional test with a C compiler and cgo enabled

```bash
go test -mod=vendor -race ./...
```

If building elsewhere, copy the binary and matching `install.sh` to
the compute and change into that directory.

### 2. Select the service account

Choose **A2a** for Kolla or **A2b** for native libvirt. Keep this Bash session open for the
following steps. The shell variables hold numeric IDs, never Ceph secrets.

#### A2a. Kolla with nova_libvirt

Kolla [sets UID:GID `42472:42472` by default](https://github.com/openstack/kolla/blob/master/kolla/common/users.py#L264-L267)
for `prometheus` inside `nova_libvirt`. Custom images can override either
ID. Use the values reported below. `install.sh` detects them automatically.

Use Docker below, or substitute Podman if it runs Nova. These examples
assume shared user namespaces. Check translated IDs separately if remapped.

```bash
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
If either lookup prints an existing record, verify its owner and group
members before granting access to Ceph keyrings. Stop if an unrelated
account or group would gain access.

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
| The account has different IDs, for example `901:902` while Kolla reports `42472:42472` | Skip account creation. Follow [Fix an existing Kolla account](#fix-an-existing-kolla-account) below. |
| Only the group name exists, or another identity owns either ID | Resolve the conflict before creating the account. Do not reassign IDs or change an unrelated group. |

Run these commands **only for the first row**.

```sh
sudo groupadd --system --gid "$monitor_gid" libvirt-exporter &&
  sudo useradd --system --uid "$monitor_uid" --gid "$monitor_gid" \
    --no-create-home --shell /usr/sbin/nologin libvirt-exporter
```

#### A2b. Native libvirt

Skip this section for Kolla. Use a local account authorized for read-only access.

```sh
id libvirt-exporter >/dev/null 2>&1 || sudo useradd --system --user-group --no-create-home \
  --shell /usr/sbin/nologin libvirt-exporter
monitor_uid=$(id -u libvirt-exporter) || exit 1
monitor_gid=$(id -g libvirt-exporter) || exit 1
exporter_user="$monitor_uid:$monitor_gid"
```

The account must be authorized for read-only monitoring
(`org.libvirt.unix.monitor` with Polkit). The Linux identity and
the Ceph client ID are independent.

### 3. Copy the Ceph files and configure collection

If the service account already has access to a working `clusters.yml`,
its configs and keyrings, keep them and go to **step 4**.

Use a dedicated read-only Ceph client. The examples use pools
`volumes` and `vms`. Replace both names with your actual pools.
If the client already exists, skip the administration block.

#### A3a. Create a read-only client if needed on the Ceph administration host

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

#### A3b. Install the config and keyring on the compute

Return to the **compute host**. Place the config and keyring in a private
source directory such as `/root/ceph-input`. Keep the originals unchanged.
The examples use `primary.conf` and `primary.client.libvirt-exporter.keyring`.
Replace the source filenames with your own. The destination paths must
match the YAML below.

- `src` is the directory you copy **from**. `cfg` is where the exporter reads files.
- `install -d` creates directories. `install` without `-d` copies a file.
  These commands can replace existing files. [Back up first](#before-changing-an-existing-installation).
- `-o root` sets the owner. `-g "$monitor_gid"` gives the group from **step 2**
  access. `-m 0750` lets the group list and enter directories. `-m 0640`
  lets it read files. Only root can change them.

```bash
src=/root/ceph-input
cfg=/etc/libvirt-exporter
sudo install -d -o root -g "${monitor_gid:?resolve the monitoring GID first}" -m 0750 "$cfg" "$cfg/ceph"
sudo install -o root -g "$monitor_gid" -m 0640 "$src/primary.conf" "$cfg/ceph/primary.conf"
sudo install -o root -g "$monitor_gid" -m 0640 "$src/primary.client.libvirt-exporter.keyring" "$cfg/ceph/primary.client.libvirt-exporter.keyring"
```

The systemd user must be able to read both files.
Choose **A3c** for one cluster or **A3d** for two. Run just one YAML block,
then go to **step 4**. Each block replaces `$cfg/clusters.yml`.

**How to fill in the YAML**

| Field | Value to use |
| --- | --- |
| `name` | A unique label you choose, such as `primary`. It appears as `ceph_cluster`. Keep it consistent across computes. It need not match the config filename. |
| `conf` | Path to the copied Ceph configuration as seen by the exporter. |
| `user` | Ceph client ID. For a keyring section named `[client.libvirt-exporter]`, enter `libvirt-exporter`. This is separate from the Linux account. |
| `keyring` | Path to the matching keyring file. Keep the key itself out of the YAML. |
| `pools` | Pool names to include. An empty list includes all accessible pools. The list does not grant Ceph permissions. |
| `monitors` | Optional list of monitor addresses and ports. Omit it to read `mon_host` from `conf`. See [monitor matching](#how-disks-are-matched-to-clusters). |
| `refresh_interval` | Minimum time between scan starts for this cluster. The default is `10m`. |
| `timeout` | Time allowed for each Ceph command. The default is `20s` per command. |

#### A3c. One cluster

```bash
sudo install -o root -g "$monitor_gid" -m 0640 /dev/null "$cfg/clusters.yml" &&
sudo tee "$cfg/clusters.yml" >/dev/null <<'YAML'
clusters:
  - name: primary
    conf: /etc/libvirt-exporter/ceph/primary.conf
    user: libvirt-exporter
    keyring: /etc/libvirt-exporter/ceph/primary.client.libvirt-exporter.keyring
    pools: [volumes, vms]
    refresh_interval: 10m
    timeout: 20s
YAML
```

**Continue to step 4.** Skip **A3d** if you used **A3c**.

#### A3d. Two clusters

Keep the primary files from **A3b**. Put the second cluster's config
and keyring in `$src` under the two `secondary` filenames below.
Check the pool names for each cluster separately. The exporter uses
monitor addresses from the VM disk to choose the cluster. The two
clusters must have distinct monitor endpoints.

```bash
sudo install -o root -g "$monitor_gid" -m 0640 "$src/secondary.conf" "$cfg/ceph/secondary.conf"
sudo install -o root -g "$monitor_gid" -m 0640 "$src/secondary.client.libvirt-exporter.keyring" "$cfg/ceph/secondary.client.libvirt-exporter.keyring"
sudo install -o root -g "$monitor_gid" -m 0640 /dev/null "$cfg/clusters.yml" &&
sudo tee "$cfg/clusters.yml" >/dev/null <<'YAML'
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
YAML
```

### 4. Start the host service

Choose **A4a** for a new unit, **A4b** to add Ceph to an existing unit,
or **A4c** for manual installation. After your chosen procedure, go to **step 5**.

Run the check first. Continue only if it succeeds. The installer tests
libvirt and runs `rbd info` on at most one eligible disk per cluster.
A warning about unverified image access requires a real scrape later.
For TLS or authentication, follow [the web guide](web-config.md#exporter-side).
Use `--web-config /etc/libvirt-exporter/web.yml` with the installer,
or `--web.config.file=/etc/libvirt-exporter/web.yml` on the exporter itself.
For an existing service keep the web flag in its unit. With web settings
the installer checks the listener only. Verify credentials in **step 5**.

#### A4a. New unit with install.sh

```bash
sudo ./install.sh --systemd --check-only --ceph-config /etc/libvirt-exporter/clusters.yml
```

**If the check fails**, fix the reported error and repeat the check before continuing.

- `Action org.libvirt.unix.monitor is not registered` — [check the Kolla host policy](#missing-libvirt-monitor-action-on-kolla).
- `UID` or `GID ... will not be changed` — [check the existing account](#fix-an-existing-kolla-account).
- `exit status 13` — [check the keyring and pool permissions](#rbd-query-failed-with-info-exit-status-13).

If the check passes, install the binary and enable the new unit.

```bash
sudo ./install.sh --systemd --ceph-config /etc/libvirt-exporter/clusters.yml
```

The installer backs up an old binary and creates the missing unit.
It checks the listener and plain HTTP scrape before enabling the service.

**If A4a succeeded, skip to step 5.**

#### A4b. Enable Ceph on an existing unit

[Back up the unit and its overrides](#before-changing-an-existing-installation)
before editing. This path assumes the unit runs the static binary in
`/opt/prometheus-libvirt-exporter` directly.

```bash
sudo systemctl cat prometheus-libvirt-exporter
sudo systemctl edit prometheus-libvirt-exporter
```

In the editor, reset `ExecStart` and copy the current full command
after the second `ExecStart=`. Preserve existing web, socket and other
options. Append the two Ceph flags shown in this example. Remove legacy
single-cluster flags if switching to YAML.

```ini
[Service]
ExecStart=
ExecStart=/opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter --web.listen-address=:9000 --libvirt.uri=/run/libvirt/libvirt-sock-ro --collector.ceph-rbd --ceph.config.file=/etc/libvirt-exporter/clusters.yml
```

```bash
sudo systemctl daemon-reload
sudo ./install.sh --systemd --check-only --ceph-config /etc/libvirt-exporter/clusters.yml
```

**If the check fails**, fix the reported error and repeat the check before continuing.

- `Action org.libvirt.unix.monitor is not registered` — [check the Kolla host policy](#missing-libvirt-monitor-action-on-kolla).
- `UID` or `GID ... will not be changed` — [check the existing account](#fix-an-existing-kolla-account).
- `exit status 13` — [check the keyring and pool permissions](#rbd-query-failed-with-info-exit-status-13).

If the check passes, apply the binary and restart.

```bash
sudo ./install.sh --systemd --ceph-config /etc/libvirt-exporter/clusters.yml
```

Binary rollback does not undo an edited drop-in. Restore the previous
service settings if needed.

**If A4b succeeded, skip to step 5.**

#### A4c. Manual installation of a new unit

Copy the binary to the service directory so the account can execute it
even if the checkout is under /root. Stop if the check fails.

```bash
sudo install -d -m 0755 /opt/prometheus-libvirt-exporter
sudo install -m 0755 prometheus-libvirt-exporter \
  /opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter
sudo -u libvirt-exporter /opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter --check-config \
  --libvirt.uri=/run/libvirt/libvirt-sock-ro --collector.ceph-rbd \
  --ceph.config.file=/etc/libvirt-exporter/clusters.yml
```

**If the check fails**, fix the reported error and repeat the check before continuing.

- `Action org.libvirt.unix.monitor is not registered` — [check the Kolla host policy](#missing-libvirt-monitor-action-on-kolla).
- `exit status 13` — [check the keyring and pool permissions](#rbd-query-failed-with-info-exit-status-13).

Create `/etc/systemd/system/prometheus-libvirt-exporter.service` with these settings.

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

Ensure port 9000 is free.
Then start the host service.

```sh
sudo systemctl daemon-reload
sudo systemctl enable prometheus-libvirt-exporter
sudo systemctl restart prometheus-libvirt-exporter
sudo systemctl is-active prometheus-libvirt-exporter
sudo journalctl -u prometheus-libvirt-exporter -n 20 --no-pager
```

### 5. Verify systemd and RBD metrics

Run on the compute. For authenticated HTTPS use the configured URL, CA
and credentials. The first scrape starts an asynchronous RBD scan.

```bash
sudo systemctl is-active prometheus-libvirt-exporter
curl --noproxy '*' -fsS http://127.0.0.1:9000/metrics | grep -E '^libvirt_exporter_scrape_success |^libvirt_domain_rbd_(collector_disks|collector_errors|collector_skipped|routing_errors|last_update_timestamp_seconds|used_bytes)'
```

Expect `libvirt_exporter_scrape_success 1` for libvirt. Repeat the curl
command until each configured cluster reports `last_update_timestamp_seconds`.
The first request can return before the scan finishes. With YAML, expect
zero routing errors. For each cluster, check the disk, error and skipped
counts and look for a `used_bytes` sample from a running VM.

If data is missing after the scan finishes, follow the matching check.

- No `used_bytes` samples — [verify active disks and skipped images](#verify-collection).
- `routing_errors` above zero — [compare the monitor endpoints](#how-disks-are-matched-to-clusters).
- `collector_errors` above zero — [check failed queries](#libvirt_domain_rbd_collector_errors).

For errors run `sudo journalctl -u prometheus-libvirt-exporter -n 30`.

Once the checks pass, installation is complete. For a new scrape job, continue to [Prometheus and dashboards](#prometheus-and-dashboards).

## Option B (Docker)

Run these commands on the compute host. Docker can run the exporter
even when libvirt runs in a separate Kolla container. Both methods need
the same Ceph credentials and access to the read-only libvirt socket.

| Method | What you need | Who starts the container? |
| --- | --- | --- |
| [Automatic](#b4a-automatic-installation) for a new container | Ceph-enabled image and `install.sh` on the compute | The script checks access, mounts the files, runs Docker and verifies startup. |
| [Manual](#b4b-manual-installation) for a new or existing container | Ceph-enabled image, no installer | You run Docker with the UID/GID and mounts shown below. |

**Both methods** follow **steps 1–3** to get the image, identify the user and
prepare the Ceph files. In **step 4**, run **only** the method you chose.
Finish with **step 5** to verify disk usage. Neither method requires Go or
Ceph packages on the host.

### 1. Select and check one image

Run on the compute, outside any Kolla containers. Use Bash and keep
the same shell open. Restrict TCP port 9000 to trusted scrapers. Stop
if an unrelated service owns it or the socket check fails.

```bash
sudo ss -H -ltnp 'sport = :9000'
sudo test -S /run/libvirt/libvirt-sock-ro && echo "Socket found" || echo "STOP: check the socket path"
```

No output from `ss` means port 9000 is free. An existing exporter can
keep serving while you run the access check. Only one process can listen
on the same address and port. `test -S` checks that the path is a socket.
The access check in **step 4** verifies that the exporter can use it.

Choose **B1a** or **B1b** to set `$image`, then verify the image.

#### B1a. Pull from your registry

On the compute, replace the example registry, repository and tag with
your published Ceph-enabled image. For a private registry, authenticate
first with `sudo docker login registry.example.com` using your registry
hostname. Use a versioned tag or a pinned digest for repeatable deployments.

```sh
image='registry.example.com/monitoring/prometheus-libvirt-exporter:VERSION-ceph'
sudo docker pull "$image"
```

The image is now on the compute. Skip the build and continue with **B1c**.
For automatic installation, you will get `install.sh` in **step 4**.
For manual installation, you need no script or source checkout.

#### B1b. Build the Ceph image from source

If you already have the source files, open the directory containing
`docker/Dockerfile` and skip the clone. The build commands work without
a `.git` directory. Otherwise replace `BRANCH_OR_TAG` and run the following.

```bash
git clone -b BRANCH_OR_TAG https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter
```

##### Ceph image versions

Build the `ceph` target to include the exporter and the Ceph tools.
These settings select the **client inside the image**. They leave the
compute's packages and the Ceph cluster unchanged. If you monitor several
clusters, the same client must work with all of them.

| Build argument | What to choose |
| --- | --- |
| `CEPH_SOURCE` | `distro` (default) installs `ceph-common` from Debian or Ubuntu. `official` uses a Ceph image from Quay.io. |
| `CEPH_RELEASE` | For `distro`, choose a series from the table below. For `official`, omit it unless you want the build to check the release name too. |
| `CEPH_VERSION` | For `distro`, omit it to use the latest matching package available at build time, or specify a package version. For `official`, use a version like `20.2.5` without the leading `v`. The official default is `20.2.5`. |

**Need Ceph 20.2.5?** Use [Official Ceph](#official-ceph).
**Want the default Squid client?** Use [Distribution packages](#distribution-packages).
Build only one image. For a series such as 20.x, use `CEPH_RELEASE=tentacle`
with `distro`. A wildcard like `CEPH_VERSION=20.x.x` will fail.

The following table applies to **distribution packages**. The tested
versions are examples. Available packages can change.

| `CEPH_RELEASE` | Client series | Base image for the package check | Tested client on linux/amd64 |
| --- | --- | --- | --- |
| `reef` | 18.x | [`debian:trixie-slim`](https://packages.debian.org/trixie/ceph-common) | 18.2.7 |
| `squid` (default) | 19.x | [`ubuntu:24.04`](https://packages.ubuntu.com/noble-updates/ceph-common) | 19.2.3 |
| `tentacle` | 20.x | [`ubuntu:26.04`](https://packages.ubuntu.com/resolute/ceph-common) | 20.2.0 |

**Check availability before pinning a version.** Run only the check for
your chosen source on the build host.

- **Official Ceph** — check that Docker can pull the exact tag. A successful
  pull confirms the image is available. It does not test your keyring.

```bash
sudo docker pull quay.io/ceph/ceph:v20.2.5
```

- **Distribution packages** — set `base` from the table. This temporary
  container lists available versions of `ceph-common` in the second column.
  It does not install anything on the host.

```bash
base=ubuntu:26.04
sudo docker run --rm --network host "$base" sh -ec \
  'apt-get -o APT::Update::Error-Mode=any update -qq && apt-cache madison ceph-common'
```

**Package check with a proxy.** Use this block instead of the previous
one. Keep the same shell open for the build. Skip the three `export`
lines if these lowercase variables are already set. Otherwise replace
the example values with your own. Set `base` to match your release.

```bash
export http_proxy='http://proxy.example.com:3128'
export https_proxy='http://proxy.example.com:3128'
export no_proxy='localhost,127.0.0.1,::1,registry.example.com'

base=ubuntu:26.04
sudo --preserve-env=http_proxy,https_proxy,no_proxy \
  docker run --rm --network host -e http_proxy -e https_proxy -e no_proxy \
  "$base" sh -ec \
  'apt-get -o APT::Update::Error-Mode=any update -qq && apt-cache madison ceph-common'
```

If the update fails, check network and proxy access before drawing a
conclusion about the version. If the update succeeds but the version
is missing, choose a listed package or use an available official tag.

##### Official Ceph

This example builds the exporter on the [official Ceph image](https://docs.ceph.com/en/latest/install/containers/)
`quay.io/ceph/ceph:v20.2.5`. Enter the version without the leading `v`.
Docker must be able to pull from Quay.io and Docker Hub. This path skips
`apt-get` and uses the full Ceph image, which includes additional tools.

```bash
version=20.2.5
image="libvirt-exporter:ceph-$version"
sudo docker build --network=host -f docker/Dockerfile --target ceph \
  --build-arg CEPH_SOURCE=official \
  --build-arg CEPH_VERSION="$version" \
  -t "$image" .
```

The build checks the exact versions of `rbd`, `ceph-conf` and
`ceph-authtool`. Omit `CEPH_RELEASE` unless you also want to verify
the release name. **Continue to [B1c](#b1c-verify-the-image-from-either-source).**

##### Distribution packages

Choose **one** example below. Set `release` to the series you want.
The examples use `--network=host` because some Kolla hosts disable the
Docker bridge. The build stops with `No ceph-common package` if the
requested version is missing from the selected repository.

###### Without a proxy

```sh
release=squid
image="libvirt-exporter:$release"
sudo docker build --network=host -f docker/Dockerfile --target ceph \
  --build-arg CEPH_RELEASE="$release" \
  -t "$image" .
```

###### With a proxy

Use the shell where you exported the proxy variables during the
[package check](#ceph-image-versions). Each `--build-arg` without a value reads the
matching variable from your shell so `apt-get` can use the proxy.
If Docker requires `sudo`, use
`sudo --preserve-env=http_proxy,https_proxy,no_proxy docker build`
in place of `docker build`. Set `release` to the series you need.
The proxy example below uses Tentacle.

```bash
release=tentacle
image="libvirt-exporter:$release"
docker build --network=host -f docker/Dockerfile --target ceph \
  --build-arg http_proxy \
  --build-arg https_proxy \
  --build-arg no_proxy \
  --build-arg CEPH_RELEASE="$release" \
  -t "$image" .
```

###### Pin a distribution package

Use the version from the package check. For example, `19.2.3` accepts
any available Ubuntu build of that patch. A full version such as
`19.2.3-0ubuntu0.24.04.3` selects one specific package build. Use the
full value only if it appears in your package list.

```bash
release=squid
version=19.2.3
image="libvirt-exporter:$release-$version"
sudo docker build --network=host -f docker/Dockerfile --target ceph \
  --build-arg CEPH_RELEASE="$release" \
  --build-arg CEPH_VERSION="$version" \
  -t "$image" .
```

If you use a proxy, run the [proxy build](#with-a-proxy) instead.
For Squid, set `release=squid` and add `--build-arg CEPH_VERSION=19.2.3`
before `-t "$image"`.

**Timeout pulling `docker/dockerfile:1` or a base image?** Docker needs
registry access before it can run `apt-get`. The [proxy build arguments](https://docs.docker.com/build/building/variables/#proxy-arguments)
apply to commands inside the build. For the default Docker builder, test
registry access on the same host with `sudo docker pull docker/dockerfile:1`.
If that also times out, check the [Docker daemon proxy](https://docs.docker.com/engine/daemon/proxy/)
and network access. On a running Kolla compute, avoid restarting Docker
just to build an image. You can build on another host instead.

#### B1c. Verify the image from either source

If you built elsewhere, transfer the image to the compute and set
`image` to its local tag. Bring the matching `install.sh` only for
automatic installation.

On the compute, `$image` is the Docker tag or digest from **B1a** or **B1b**.
These temporary containers print their versions, then exit. They do not
connect to Ceph. Check the exporter version and confirm both Ceph tools
report the intended client version. If either tool is missing, check that
you built the `ceph` target or pulled a Ceph-enabled image.

```bash
sudo docker run --rm --network none "$image" --version
sudo docker run --rm --network none --entrypoint rbd "$image" --version
sudo docker run --rm --network none --entrypoint ceph-conf "$image" --version
```

For example, an official 20.2.5 build should print `ceph version 20.2.5`
for both tools. The exporter reports its own version separately.

**Distribution packages only.** To see the full Debian or Ubuntu package
version, including its revision, run this additional check.

```bash
sudo docker run --rm --network none --entrypoint dpkg-query "$image" -W ceph-common
```

Once the versions match, continue to **step 2**.

### 2. Select the container identity

Choose **B2a** for Kolla or **B2b** for native libvirt. Keep this Bash session open for the
following steps. The shell variables hold numeric IDs, never Ceph secrets.

#### B2a. Kolla with nova_libvirt

Kolla [sets UID:GID `42472:42472` by default](https://github.com/openstack/kolla/blob/master/kolla/common/users.py#L264-L267)
for `prometheus` inside `nova_libvirt`. Custom images can override either
ID. Use the values reported below. `install.sh` detects them automatically.

Use Docker below, or substitute Podman if it runs Nova. These examples
assume shared user namespaces. Check translated IDs separately if remapped.

```bash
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
If either lookup prints an existing record, verify its owner and group
members before granting access to Ceph keyrings. Stop if an unrelated
account or group would gain access.

For manual installation, `--user "$exporter_user"` expands to
`--user 42472:42472` with the default IDs. Docker can run with numeric IDs
even if `id` inside the exporter container cannot display their names.
A host Polkit rule that matches a username still needs the host to resolve
that UID. If access fails, [check the host policy](#missing-libvirt-monitor-action-on-kolla).

#### B2b. Native libvirt

Skip this section for Kolla. Use a local account authorized for read-only access.

```sh
id libvirt-exporter >/dev/null 2>&1 || sudo useradd --system --user-group --no-create-home \
  --shell /usr/sbin/nologin libvirt-exporter
monitor_uid=$(id -u libvirt-exporter) || exit 1
monitor_gid=$(id -g libvirt-exporter) || exit 1
exporter_user="$monitor_uid:$monitor_gid"
```

The account must be authorized for read-only monitoring
(`org.libvirt.unix.monitor` with Polkit). The Linux identity and
the Ceph client ID are independent.

### 3. Copy the Ceph files and configure collection

If replacing an exporter with working Ceph configuration, keep those files
and skip to **step 4**. Check that the detected ID pair can still read them.

Use a dedicated read-only Ceph client. The examples use pools
`volumes` and `vms`. Replace both names with your actual pools.
If the client already exists, skip the administration block.

#### B3a. Create a read-only client if needed on the Ceph administration host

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

#### B3b. Install the config and keyring on the compute

Return to the **compute host**. Place the config and keyring in a private
source directory such as `/root/ceph-input`. Keep the originals unchanged.
The examples use `primary.conf` and `primary.client.libvirt-exporter.keyring`.
Replace the source filenames with your own. The destination paths must
match the YAML below.

- `src` is the directory you copy **from**. `cfg` is where the exporter reads files.
- `install -d` creates directories. `install` without `-d` copies a file.
  These commands can replace existing files. [Back up first](#before-changing-an-existing-installation).
- `-o root` sets the owner. `-g "$monitor_gid"` gives the group from **step 2**
  access. `-m 0750` lets the group list and enter directories. `-m 0640`
  lets it read files. Only root can change them.

```bash
src=/root/ceph-input
cfg=/etc/libvirt-exporter
sudo install -d -o root -g "${monitor_gid:?resolve the monitoring GID first}" -m 0750 "$cfg" "$cfg/ceph"
sudo install -o root -g "$monitor_gid" -m 0640 "$src/primary.conf" "$cfg/ceph/primary.conf"
sudo install -o root -g "$monitor_gid" -m 0640 "$src/primary.client.libvirt-exporter.keyring" "$cfg/ceph/primary.client.libvirt-exporter.keyring"
```

Docker mounts `$cfg` read-only at `/etc/libvirt-exporter`. Keep unrelated secrets outside it.
Choose **B3c** for one cluster or **B3d** for two. Run just one YAML block,
then go to **step 4**. Each block replaces `$cfg/clusters.yml`.

**How to fill in the YAML**

| Field | Value to use |
| --- | --- |
| `name` | A unique label you choose, such as `primary`. It appears as `ceph_cluster`. Keep it consistent across computes. It need not match the config filename. |
| `conf` | Path to the copied Ceph configuration as seen by the exporter. |
| `user` | Ceph client ID. For a keyring section named `[client.libvirt-exporter]`, enter `libvirt-exporter`. This is separate from the Linux account. |
| `keyring` | Path to the matching keyring file. Keep the key itself out of the YAML. |
| `pools` | Pool names to include. An empty list includes all accessible pools. The list does not grant Ceph permissions. |
| `monitors` | Optional list of monitor addresses and ports. Omit it to read `mon_host` from `conf`. See [monitor matching](#how-disks-are-matched-to-clusters). |
| `refresh_interval` | Minimum time between scan starts for this cluster. The default is `10m`. |
| `timeout` | Time allowed for each Ceph command. The default is `20s` per command. |

#### B3c. One cluster

```bash
sudo install -o root -g "$monitor_gid" -m 0640 /dev/null "$cfg/clusters.yml" &&
sudo tee "$cfg/clusters.yml" >/dev/null <<'YAML'
clusters:
  - name: primary
    conf: /etc/libvirt-exporter/ceph/primary.conf
    user: libvirt-exporter
    keyring: /etc/libvirt-exporter/ceph/primary.client.libvirt-exporter.keyring
    pools: [volumes, vms]
    refresh_interval: 10m
    timeout: 20s
YAML
```

**Continue to step 4.** Skip **B3d** if you used **B3c**.

#### B3d. Two clusters

Keep the primary files from **B3b**. Put the second cluster's config
and keyring in `$src` under the two `secondary` filenames below.
Check the pool names for each cluster separately. The exporter uses
monitor addresses from the VM disk to choose the cluster. The two
clusters must have distinct monitor endpoints.

```bash
sudo install -o root -g "$monitor_gid" -m 0640 "$src/secondary.conf" "$cfg/ceph/secondary.conf"
sudo install -o root -g "$monitor_gid" -m 0640 "$src/secondary.client.libvirt-exporter.keyring" "$cfg/ceph/secondary.client.libvirt-exporter.keyring"
sudo install -o root -g "$monitor_gid" -m 0640 /dev/null "$cfg/clusters.yml" &&
sudo tee "$cfg/clusters.yml" >/dev/null <<'YAML'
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
YAML
```

### 4. Start or replace the container

Run **B4a or B4b**, never both. Keep the Bash session from **steps 1–3** open.

#### B4a. Automatic installation

Use this method for a **new container**. Run `install.sh` on the compute
host. It detects Kolla's UID/GID, checks libvirt and Ceph access, mounts
the socket and configuration, and starts the container. You still need
the GID in **step 3** to set file permissions.

**Get the script.** If you built the image from source, stay in the
repository directory and skip this download.

If you pulled an image, use the matching installer from its publisher.
For images built from this branch, the command below downloads the current
script to your working directory. Check that the script matches your
image before running it with `sudo`. If unsure, use [B4b](#b4b-manual-installation).
Run the following commands from the same directory.

```bash
curl -fsSL "https://raw.githubusercontent.com/nguyenhuukhoi/prometheus-libvirt-exporter/feat/modernize-exporter/install.sh" \
  -o install.sh && chmod +x install.sh
```

**Check access.** Run this from the directory containing `install.sh`.
It checks libvirt and runs `rbd info` on at most one eligible disk per
cluster without starting a persistent container. Stop if the check fails.

For TLS or authentication, add `--web-config /etc/libvirt-exporter/web.yml`
to both script commands. The startup check then verifies only the listener.
Use the configured credentials in **step 5**.

```bash
sudo ./install.sh --docker --image "${image:?select the Ceph image}" \
  --check-only --ceph-config /etc/libvirt-exporter/clusters.yml
```

**If the check fails**, fix the reported error and repeat the check before continuing.

- `Action org.libvirt.unix.monitor is not registered` — [check the Kolla host policy](#missing-libvirt-monitor-action-on-kolla).
- `rbd info: exit status 5` — [run the query inside the image](#docker-check-reports-rbd-info-exit-status-5).
- `exit status 13` — [check the keyring and pool permissions](#rbd-query-failed-with-info-exit-status-13).

**Start the exporter.** The script repeats the checks before starting Docker.

```bash
sudo ./install.sh --docker --image "${image:?select the Ceph image}" \
  --ceph-config /etc/libvirt-exporter/clusters.yml
```

The script uses `ss` and `curl` on the host. It sets the restart policy to
`unless-stopped` after verification. If the image flag is omitted it uses
`prometheus-libvirt-exporter:local-ceph`.

**Continue to step 5. Skip B4b.**

#### B4b. Manual installation

Use this method for a **new container or a replacement**. You do not need
`install.sh`. The commands use `$image` from **step 1**, `$exporter_user` from
**step 2** and the Ceph files from **step 3**. For HTTPS, add
`--web.config.file=/etc/libvirt-exporter/web.yml` after `"$image"` in
**both** Docker commands and include the certificates in the mount.
Keep any custom listener and metrics path when replacing a container.

| Docker option | Why it is here |
| --- | --- |
| `--rm` | Remove the temporary check container on exit. |
| `--network host` | Use the compute's network to reach Ceph. The running exporter also uses the host port directly. |
| `--user` | Run with the numeric UID and GID selected in **step 2**. |
| `--mount ... readonly` | Make the host socket and config files available at the shown paths. Libvirt still checks access to its socket. |
| `--read-only`, `--cap-drop ALL`, `--security-opt no-new-privileges` | Keep the container filesystem read-only, drop Linux capabilities and prevent the process from gaining privileges. |
| `-d`, `--restart unless-stopped` | Run in the background and restart after a reboot unless manually stopped. |

**Check access.** This temporary container checks libvirt and Ceph, then
exits without opening port 9000. Stop if the check fails. If no eligible
image was available, verify access with a running VM in **step 5**.

```sh
sudo docker run --rm --network host --read-only \
  --cap-drop ALL --security-opt no-new-privileges \
  --user "${exporter_user:?resolve UID and GID first}" \
  --mount type=bind,src=/run/libvirt/libvirt-sock-ro,dst=/run/libvirt/libvirt-sock-ro,readonly \
  --mount type=bind,src=/etc/libvirt-exporter,dst=/etc/libvirt-exporter,readonly \
  "$image" --check-config --libvirt.uri=/run/libvirt/libvirt-sock-ro \
  --collector.ceph-rbd --ceph.config.file=/etc/libvirt-exporter/clusters.yml
```

**If the check fails**, fix the reported error and repeat the check before continuing.

- `Action org.libvirt.unix.monitor is not registered` — [check the Kolla host policy](#missing-libvirt-monitor-action-on-kolla).
- `rbd info: exit status 5` — [run the query inside the image](#docker-check-reports-rbd-info-exit-status-5).
- `exit status 13` — [check the keyring and pool permissions](#rbd-query-failed-with-info-exit-status-13).

If you use TLS, Basic Auth, a different port or a different socket, check
the [Docker health options](#docker-health-check) before starting the container.

**Replacement only.** Skip to **Start the container** for a new install.
[Back up any host files](#before-changing-an-existing-installation) before
editing them. Check `sudo docker ps -a` first. The old container must be
named `prometheus-libvirt-exporter` and the backup name must be free.
The commands below briefly interrupt scrapes. Run them only after the
access check passes. If the rename fails, start the original container again.

```bash
sudo docker stop prometheus-libvirt-exporter &&
  sudo docker rename prometheus-libvirt-exporter prometheus-libvirt-exporter-backup
```

**Start the container.** Keep the backup until **step 5** succeeds.
If startup or verification fails, [restore the original container](#docker-rollback).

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

### 5. Verify Docker and RBD metrics

#### Docker health check

Both images run `--healthcheck` automatically. If your container uses an
older image, [replace the container](#b4b-manual-installation) using a new image
to get the check. Restarting the old container keeps its original settings.

```sh
sudo docker ps --filter name=prometheus-libvirt-exporter
sudo docker inspect --format '{{if .State.Health}}{{range .State.Health.Log}}{{println .End .ExitCode .Output}}{{end}}{{else}}No health check configured{{end}}' prometheus-libvirt-exporter
```

The first command shows the current status. The second shows recent checks.
Exit code `0` means success. On failure, read the message for the web or
libvirt error.

| Status | Meaning |
| --- | --- |
| `starting` | Docker is waiting for the first successful check or enough failures. |
| `healthy` | The web check passed and libvirt returned the compute hostname. |
| `unhealthy` | Three consecutive checks failed after startup. Docker keeps the container running. The next successful check restores `healthy`. |

Docker checks every 30 seconds with a 10-second timeout and a 15-second
startup grace period. The probe runs inside the container. It does not
check whether a remote Prometheus server can reach the compute.

**Manual Docker setup.** The commands above use the defaults. If you
change the settings, add the matching options before `"$image"` in
`docker run -d`. The probe runs separately from the exporter.

| If you change | Add this Docker option |
| --- | --- |
| Web address or port | `--env LIBVIRT_HEALTH_ADDRESS=127.0.0.1:9105` using an address the exporter listens on |
| Libvirt socket | `--env LIBVIRT_HEALTH_SOCKET=/run/libvirt/virtqemud-sock-ro` using the same path as `--libvirt.uri` inside the container |
| Basic Auth, TLS or mTLS | `--env LIBVIRT_HEALTH_MODE=tcp` |

By default the probe expects HTTP 200 and `OK` from
`http://127.0.0.1:9000/-/healthy`. TCP mode only checks that the web port
accepts a connection. It does not validate credentials or certificates.
Both modes check libvirt. The installer sets the socket automatically and
selects TCP mode when you pass `--web-config`.

#### Verify VM and RBD collection

The health check never requests `/metrics` or contacts Ceph. Verify
collection separately even if Docker reports `healthy`.

Run on the compute. For authenticated HTTPS use the configured URL, CA
and credentials. The first scrape starts an asynchronous RBD scan.

```bash
sudo docker logs --tail 20 prometheus-libvirt-exporter
curl --noproxy '*' -fsS http://127.0.0.1:9000/metrics | grep -E '^libvirt_exporter_scrape_success |^libvirt_domain_rbd_(collector_disks|collector_errors|collector_skipped|routing_errors|last_update_timestamp_seconds|used_bytes)'
```

Expect `libvirt_exporter_scrape_success 1` for libvirt. Repeat the curl
command until each configured cluster reports `last_update_timestamp_seconds`.
The first request can return before the scan finishes. With YAML, expect
zero routing errors. For each cluster, check the disk, error and skipped
counts and look for a `used_bytes` sample from a running VM.

If data is missing after the scan finishes, follow the matching check.

- No `used_bytes` samples — [verify active disks and skipped images](#verify-collection).
- `routing_errors` above zero — [compare the monitor endpoints](#how-disks-are-matched-to-clusters).
- `collector_errors` above zero — [check failed queries](#libvirt_domain_rbd_collector_errors).

Once the checks pass, installation is complete. For a new scrape job, continue to [Prometheus and dashboards](#prometheus-and-dashboards).

## Upgrade an existing systemd service

[Save the current files](#before-changing-an-existing-installation) before
upgrading. Leave the account, keyrings, YAML, unit and overrides in place.

### 1. Inspect the current unit

```bash
sudo systemctl cat prometheus-libvirt-exporter
id libvirt-exporter
```

If the unit already enables `--collector.ceph-rbd`, continue.
If you need to add Ceph for the first time, use Option A instead.
Check that `ExecStart` runs
`/opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter` directly.
Note the user, port and web settings. Use the existing deployment
procedure for wrappers, environment-expanded arguments or other paths.

### 2. Prepare the new binary

Use a checkout of the desired revision. Replace `BRANCH_OR_TAG` and
skip cloning if you already have that checkout.

```bash
git clone -b BRANCH_OR_TAG https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter
```

Build on Linux with Go 1.26 or 1.27 for the compute architecture.
If building elsewhere, copy both the binary and matching `install.sh`
to the compute and run the remaining commands in their directory.

```bash
CGO_ENABLED=0 go build -trimpath -mod=vendor \
  -ldflags="-s -w -X main.revision=$(git rev-parse --short HEAD)" \
  -o prometheus-libvirt-exporter .
./prometheus-libvirt-exporter --version
```

### 3. Check and upgrade

```bash
# Check the candidate as the service user without restarting.
sudo ./install.sh --systemd --check-only
```

**If the check fails**, fix the reported error and repeat the check before continuing.

- `Action org.libvirt.unix.monitor is not registered` — [check the Kolla host policy](#missing-libvirt-monitor-action-on-kolla).
- `exit status 13` — [check the keyring and pool permissions](#rbd-query-failed-with-info-exit-status-13).

If the check reports `Existing libvirt-exporter UID 901 will not be changed`
or a GID mismatch, follow [Fix an existing Kolla account](#fix-an-existing-kolla-account)
before retrying. Repeating the install command alone cannot fix this.

If it passes, run the next command during a restart window. Omitting
the config flags inherits existing Ceph and web settings. If the
service user differs, pass `--user NAME` to both commands.

```bash
sudo ./install.sh --systemd
```

No `--upgrade` flag is required. The installer prints a backup path,
replaces the binary atomically and restarts the service. It preserves
boot enablement. A stopped unit starts on success. If startup or
verification fails, it restores the previous binary and restarts it
if previously active. Inspect failures with
`sudo journalctl -u prometheus-libvirt-exporter -n 30`.

If a supplied config path conflicts with
the unit, the installer stops before replacing the binary.

### 4. Verify the upgrade

Use the address, port and metrics path from **step 1** if they differ.
Run on the compute. For authenticated HTTPS use the configured URL, CA
and credentials. The first scrape starts an asynchronous RBD scan.

```bash
sudo systemctl is-active prometheus-libvirt-exporter
curl --noproxy '*' -fsS http://127.0.0.1:9000/metrics | grep -E '^libvirt_exporter_scrape_success |^libvirt_domain_rbd_(collector_disks|collector_errors|collector_skipped|routing_errors|last_update_timestamp_seconds|used_bytes)'
```

Expect `libvirt_exporter_scrape_success 1` for libvirt. Repeat the curl
command until each configured cluster reports `last_update_timestamp_seconds`.
The first request can return before the scan finishes. With YAML, expect
zero routing errors. For each cluster, check the disk, error and skipped
counts and look for a `used_bytes` sample from a running VM.

If data is missing after the scan finishes, follow the matching check.

- No `used_bytes` samples — [verify active disks and skipped images](#verify-collection).
- `routing_errors` above zero — [compare the monitor endpoints](#how-disks-are-matched-to-clusters).
- `collector_errors` above zero — [check failed queries](#libvirt_domain_rbd_collector_errors).

If the checks pass and the scrape target is unchanged, the upgrade is complete.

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
size mismatch between `rbd info` and `rbd du`. For a nonzero value, check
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
In YAML mode an attachment removed since the last scan can disappear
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

## Troubleshooting and rollback

- **Existing UID or GID will not be changed**. Follow the
  [Kolla account migration and recovery steps](#fix-an-existing-kolla-account)
  for a dedicated systemd account. Docker can use the detected pair directly.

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

### Restore the previous exporter

Use this section for an existing installation after a failed change.
Keep the backup until Prometheus and disk usage have both been verified.
If the access check failed before deployment and no files changed,
leave the existing exporter running.

**Restore edited files first.** On the compute, set `saved` to the
directory printed at [backup time](#before-changing-an-existing-installation).
The example restores one file. Repeat only for files you changed, using
their original absolute paths. Do not restore a retired credential.

```bash
saved=/root/libvirt-exporter-backup.REPLACE_ME
path=/etc/libvirt-exporter/clusters.yml
sudo test -f "$saved$path" && sudo cp -a "$saved$path" "$path"
```

If a new systemd override did not exist before, move only that new file
out of the unit directory. Restore any changed web files and the matching
Prometheus job. For a policy you added on the host, confirm no other
service needs it before moving it out of the Polkit actions directory.
Do not remove a policy that was already present.

#### Systemd rollback

The installer attempts to restore the previous binary if its startup
check fails. It does not undo changes to the unit, credentials or account.
After restoring the original unit and overrides, check the installed
version. If you still need to restore the binary, run the following
with the same `saved` value as above. Skip this block for package installs.

```bash
bin=/opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter
sudo test -f "$saved$bin" &&
  sudo install -m 0755 "$saved$bin" "$bin.restore" &&
  sudo mv "$bin.restore" "$bin"
```

Confirm the copy succeeded before restarting. If the service was previously
running, run `sudo systemctl daemon-reload` followed by
`sudo systemctl restart prometheus-libvirt-exporter`. Leave a previously
stopped service stopped. If you changed account IDs, use the
[account recovery instructions](#fix-an-existing-kolla-account).

#### Docker rollback

For a replacement in **B4b**, inspect `sudo docker ps -a`. Confirm the
backup exists and the name ending in `-failed` is free. If the new
container exists, stop it and keep it for diagnosis.

```bash
sudo docker stop prometheus-libvirt-exporter &&
  sudo docker rename prometheus-libvirt-exporter prometheus-libvirt-exporter-failed
```

Once the original name is free, restore the saved container.

```bash
sudo docker rename prometheus-libvirt-exporter-backup prometheus-libvirt-exporter &&
  sudo docker start prometheus-libvirt-exporter
```

**After either rollback**, check the original URL and Prometheus target.
Repeat [collection verification](#verify-collection) for the collectors
that were enabled before the change.

### Missing libvirt monitor action on Kolla

Run these checks only for `Action org.libvirt.unix.monitor is not registered`.
The **host** may be missing a registration even when the **container**
has the policy file. Check both in one Bash session on the compute.
The first three checks only read settings. The copy in **step 4** changes
the host's access policy for all clients using that Polkit service.

**1. Check whether libvirt uses the host's system D-Bus socket.**
Libvirt asks Polkit for authorization over D-Bus. Check the socket on
both sides before changing Polkit on the host.

```bash
# Identify the socket on the compute host.
stat -Lc '%d:%i' /run/dbus/system_bus_socket

# Identify the socket as seen by libvirt inside the Kolla container.
sudo docker exec nova_libvirt stat -Lc '%d:%i' /run/dbus/system_bus_socket
```

`-L` follows symbolic links. `-c '%d:%i'` prints the filesystem device
number and inode number. Compare the entire pair. For example, if both
commands print `25:1234`, they refer to the same socket. Your numbers
can differ from this example. If either command fails or the pairs
differ, stop and check which system bus the container uses.

**2. Check which libvirt actions the host already knows.**

```bash
# List registered Polkit actions and show only libvirt Unix socket actions.
pkaction | grep '^org\.libvirt\.unix\.'
```

| Result | Next step |
| --- | --- |
| No output and no error from `pkaction` | Neither action is registered. Continue to **step 3**. |
| `org.libvirt.unix.monitor` appears | Monitoring is registered. Skip the copy and check the exporter's identity and authorization rules. |
| Only `org.libvirt.unix.manage` appears | Stop and review the existing management policy before adding a monitor action. |
| `pkaction` reports an error | Stop and resolve the Polkit or D-Bus error first. |

**3. Read the policy supplied by Kolla.**

```bash
# Save the file path for this check and the copy in step 4.
policy=/usr/share/polkit-1/actions/org.libvirt.unix.policy

# Print the policy XML from nova_libvirt for review.
sudo docker exec nova_libvirt cat "$policy"
```

In the **container XML**, find the `<action id="org.libvirt.unix.monitor">`
block. This is the [read-only action](https://libvirt.org/auth.html) the
exporter uses. Also inspect `org.libvirt.unix.manage` if present. Copying
the file installs every action it contains.

| What you see in the container XML | What it means for the host after copying |
| --- | --- |
| No `org.libvirt.unix.monitor` block | Stop. This file cannot register the missing action. |
| `allow_any`, `allow_inactive` and `allow_active` all set to `yes` for `monitor` | By default, every process that can connect to the socket can monitor domains. This includes processes outside a login session. |
| `auth_admin_keep` for `manage` | Full management requires administrator authentication by default. Polkit can remember authorization briefly for the same caller and action. |

For exporter-only access, use a restrictive monitor policy with a rule
for the exporter identity. A rule allowing one user does not restrict
other users when the default already grants access.

**4. Copy the reviewed policy and verify registration.**

Continue only when all three conditions hold.

- The **host and container** share the D-Bus socket from **step 1**.
- The **host** registered neither action in **step 2**.
- The **container file** contains `org.libvirt.unix.monitor` and you accept
  all its defaults on the host, including any management defaults.

The following commands copy the file into the
[host action directory](https://polkit.pages.freedesktop.org/polkit/polkit.8.html)
and ask Polkit to confirm registration.

```bash
# Copy from the container to the same path on the host only if absent.
if sudo test -e "$policy" || sudo test -L "$policy"; then
  echo "Policy path already exists. Review it before making changes."
else
  sudo docker cp "nova_libvirt:$policy" "$policy"
fi

# Ask the host's Polkit service to show the registered monitor action.
pkaction --action-id org.libvirt.unix.monitor --verbose
```

Once the action appears, repeat the exporter access check from
**step 4 of your systemd or Docker installation**. If the
action exists but access is denied, check the caller's identity and
authorization rules. Copying the file again will not resolve a denial.

### Docker check reports rbd info exit status 5

The check tries `rbd info` on at most one eligible disk per cluster.
Exit status 5 alone cannot tell you whether the client can read the
keyring or reach the image. First test the keyring offline. Then test
access to an attached disk. Both commands below hide the raw Ceph output
because malformed keyring errors can include the key itself.

Use the Docker image and UID/GID from **steps 1–2**. For Kolla, list
attached disks and select a `pool/image` belonging to the affected cluster.

```bash
sudo docker exec nova_libvirt virsh -r list
# Replace DOMAIN with a running domain from the previous command.
sudo docker exec nova_libvirt virsh -r domblklist DOMAIN
```

**1. Check the keyring with the exporter image.** Use the real paths from
`clusters.yml`. The `client` variable is the YAML `user` value. The Docker
tag belongs in `image` and the Ceph source belongs in `disk`.
For explicit monitors, replace `mon_args=()` with the matching endpoints,
for example `mon_args=(-m 'v2:192.0.2.11:3300,192.0.2.11:6789')`.

```bash
conf=/etc/libvirt-exporter/ceph/primary.conf
client=libvirt-exporter
keyring=/etc/libvirt-exporter/ceph/primary.client.libvirt-exporter.keyring
disk='volumes/volume-example'
mon_args=()
sudo docker run --rm --network none --read-only \
  --user "${exporter_user:?run step 2 first}" \
  --mount type=bind,src=/etc/libvirt-exporter,dst=/etc/libvirt-exporter,readonly \
  --entrypoint sh "${image:?select the Ceph image first}" -c '
    command -v ceph-authtool >/dev/null || { echo "Missing ceph-authtool"; exit 1; }
    test -r "$1" && test -r "$2" || { echo "Check paths and permissions"; exit 1; }
    ceph-authtool "$2" --list >/dev/null 2>&1
  ' sh "$conf" "$keyring"
echo "Keyring check exit=$?"
```

Exit 0 means this client parsed the file. It does not verify pool access.
If parsing fails, compare the copy with the trusted original using
`sudo cmp -s /path/to/original.keyring "$keyring"` and immediately run
`echo "$?"`. A result of 0 means identical files, 1 means different files
and 2 means a comparison error. If identical files work with one Ceph
client but fail with another, [check the client versions](#b1c-verify-the-image-from-either-source)
and test a compatible image before changing credentials.

**2. Check network access and image permissions.** Use the same variables
and the exporter network settings. This read-only query discards both
the image metadata and raw error text.

```bash
sudo docker run --rm --network host --read-only \
  --cap-drop ALL --security-opt no-new-privileges \
  --user "${exporter_user:?run step 2 first}" \
  --mount type=bind,src=/etc/libvirt-exporter,dst=/etc/libvirt-exporter,readonly \
  --entrypoint rbd "${image:?select the Ceph image first}" \
  --conf "$conf" --id "$client" --keyring "$keyring" \
  "${mon_args[@]}" info "$disk" --format json >/dev/null 2>&1
echo "exit=$?"
```

Exit 0 confirms access to this image only. Retry the image named in the
exporter log if it differs. For a nonzero result, check the client ID,
the selected cluster's monitors and pool access. Use
[the access checks below](#rbd-query-failed-with-info-exit-status-13)
for exit 13. Never paste raw Ceph diagnostics or keyring contents into a ticket.

### RBD query failed with info exit status 13

At startup the exporter checks the config and explicit keyring paths.
File errors include the effective UID and GID. A failed monitor lookup
prevents startup. Other file warnings allow healthy collectors to continue.
Run `--check-only` with the chosen installer mode and Ceph configuration
to check that the keyring contains the configured `[client.ID]` section.

For `ceph-conf`, `rbd info` and `rbd du`, known errors include a short
diagnosis. Raw stderr and keyring contents are excluded. Each cluster
scan logs one example per pool and error, up to five examples, then a
summary of additional failures. The error gauge still counts every
failed attachment. Log fields such as `path`, `uid`, `gid` and `suppressed`
are not Prometheus labels.

The exporter reached the [RBD image metadata request](https://docs.ceph.com/en/latest/man/8/rbd/)
before the usage query. Exit status 13 suggests an access problem. It
does not identify whether local file access, authentication or pool
permissions failed. No restart is required for these checks.

**1. Identify the failing image and the exact client.** Read the cluster
name and `pool/image` from the warning if available. A preflight check
may omit the disk name. In that case [find an active disk](#verify-collection).

**Docker users** can use the [temporary container checks](#docker-check-reports-rbd-info-exit-status-5)
above for exit 13 as well. The following commands are for **systemd**.
Check the active unit for the service user and YAML path.

```bash
sudo systemctl show prometheus-libvirt-exporter -p User -p Group -p ExecStart
```

**2. Run the same read-only query as the service user.** The example
uses the primary cluster from this guide with automatic monitor discovery.
Replace the paths, client ID and image with the values for the failing
cluster. Use the ID without the `client.` prefix. If YAML sets
`monitors`, replace `mon_args=()` with the matching list, for example
`mon_args=(-m 'v2:192.0.2.11:3300,192.0.2.11:6789')`.

```bash
svc=libvirt-exporter
conf=/etc/libvirt-exporter/ceph/primary.conf
keyring=/etc/libvirt-exporter/ceph/primary.client.libvirt-exporter.keyring
client=libvirt-exporter
disk=volumes/volume-UUID
mon_args=()

# Inspect permissions along the entire path without reading the secrets.
sudo namei -l "$conf" "$keyring"
sudo -u "$svc" test -r "$conf" && echo 'Config readable' || echo 'STOP: config unreadable'
sudo -u "$svc" test -r "$keyring" && echo 'Keyring readable' || echo 'STOP: keyring unreadable'
```

Continue only when both files are readable. This test hides raw Ceph
errors because they can include key material.

```bash
sudo -u "$svc" rbd --conf "$conf" --id "$client" "${mon_args[@]}" \
  --keyring "$keyring" info "$disk" --format json >/dev/null 2>&1
echo "exit=$?"
```

**3. Follow the first failing check.**

| Result | Next step |
| --- | --- |
| Config or keyring unreadable | Check parent directory traversal, file ownership, group access and any read-only container mounts. Keep the keyring private. |
| Missing key or authentication error | Check the client name, keyring section and selected monitors against the intended Ceph cluster. |
| Access denied on one pool | Ask the Ceph administrator to verify the [read-only RBD capabilities](https://docs.ceph.com/en/latest/rados/operations/user-management/) for that exact pool and client. The YAML pool list only filters collection. |
| Exit 0 | Compare the actual service arguments, identity, mounts and monitor endpoints with the test. Check for a new warning after the next scan. |

A successful `--check-only` may have sampled a different image from
the same cluster. Always retry the image named in the warning.

### Fix an existing Kolla account

**Only for systemd on Kolla when the existing UID or GID differs.**

Both `--check-only` and installation stop at the same identity check.
The installer found the service account by **name**. A previous “No host
user found” only means the **target number** was free. Reinstalling the
binary cannot fix this mismatch.

Use this procedure only for a dedicated local `libvirt-exporter` user
and private group on a compute sharing the container's user namespace.
It changes the host account. Leave `nova_libvirt`, the VMs and the Ceph
client unchanged. For a Docker exporter, skip this procedure entirely.

**1. Inspect the current state before stopping anything.** Run from the
checkout in one Bash session. Substitute Podman if it runs libvirt.

```bash
account=libvirt-exporter
service=prometheus-libvirt-exporter
cfg=/etc/libvirt-exporter
old_uid=$(id -u "$account")
old_gid=$(id -g "$account")
monitor_uid=$(sudo docker exec nova_libvirt id -u prometheus)
monitor_gid=$(sudo docker exec nova_libvirt id -g prometheus)
printf 'Host %s:%s -> Kolla %s:%s\n' "$old_uid" "$old_gid" "$monitor_uid" "$monitor_gid"
getent group "$account"
getent passwd | awk -F: -v g="$old_gid" '$4 == g {print $1}'
systemctl show "$service" -p LoadState -p ActiveState -p User -p Group
if sudo test -d "$cfg"; then sudo find "$cfg" -xdev -printf '%U:%G %m %p\n'; fi
```

Example output starts with `Host 901:902 -> Kolla 42472:42472`. Use
the detected numbers. Stop if the group is shared, another service uses
the account, or the unit uses numeric IDs. Check for files outside
`/etc/libvirt-exporter`, including TLS files, and named ACLs or policies
that reference the old IDs. Handle those separately before proceeding.
If the directory does not exist yet, the migration skips file changes.

**2. Back up permissions and migrate the IDs.** The block below requires
`getfacl` and `setfacl` (Ubuntu package `acl`). It checks both target IDs
before stopping the exporter. Keep the printed backup path. Only files
and directories matching the previous owner or group are updated.

```bash
backup=$(sudo mktemp -d /root/libvirt-exporter-ids.XXXXXXXX)
echo "Recovery directory: $backup"
(
  set -eu
  [[ $backup == /root/libvirt-exporter-ids.???????? ]]
  for number in "$old_uid" "$old_gid" "$monitor_uid" "$monitor_gid"; do
    [[ $number =~ ^[1-9][0-9]*$ ]]
  done
  grep -q "^$account:" /etc/passwd
  grep -q "^$account:[^:]*:$old_gid:$" /etc/group
  test "$(id -gn "$account")" = "$account"
  test "$(getent passwd | awk -F: -v g="$old_gid" '$4 == g {print $1}')" = "$account"
  check_free() {
    if getent "$1" "$2" >/dev/null; then
      echo "STOP: $1 ID $2 already belongs to another identity" >&2
      return 1
    else
      test "$?" -eq 2
    fi
  }
  if [[ $old_uid != "$monitor_uid" ]]; then check_free passwd "$monitor_uid"; fi
  if [[ $old_gid != "$monitor_gid" ]]; then check_free group "$monitor_gid"; fi
  printf '%s %s\n' "$old_uid" "$old_gid" | sudo tee "$backup/ids" >/dev/null
  if sudo test -d "$cfg"; then
    command -v setfacl >/dev/null
    sudo sh -c 'getfacl -R -P -p -n "$1" > "$2/permissions"' sh "$cfg" "$backup"
  fi
  if systemctl is-active --quiet "$service"; then
    sudo touch "$backup/was-active"
  fi
  if [[ $(systemctl show "$service" -p LoadState --value) == loaded ]]; then
    sudo systemctl stop "$service"
  fi
  if pgrep -u "$old_uid" >/dev/null; then echo "STOP: account still in use"; exit 1; fi
  if [[ $old_gid != "$monitor_gid" ]]; then sudo groupmod -g "$monitor_gid" "$account"; fi
  sudo usermod -u "$monitor_uid" -g "$monitor_gid" "$account"
  if sudo test -d "$cfg"; then
    sudo find "$cfg" -xdev ! -type l -uid "$old_uid" -exec chown "$monitor_uid" {} +
    sudo find "$cfg" -xdev ! -type l -gid "$old_gid" -exec chgrp "$monitor_gid" {} +
  fi
  id "$account"
  echo "ID migration complete"
)
```

Continue only after `ID migration complete`. If a check failed before
the service stopped, resolve that error first. If a change failed after
the stop, use the recovery block below.

**3. Verify before continuing.** For an existing unit, run the check
from the directory containing the candidate binary and installer.

```bash
sudo ./install.sh --systemd --check-only
```

If the existing unit already has Ceph enabled and the check passes,
run `sudo ./install.sh --systemd` to finish the upgrade and start the
service. To keep the existing binary instead, run
`sudo systemctl start prometheus-libvirt-exporter`. Confirm the metrics
on the service's configured port. For a new unit or when enabling Ceph
for the first time, return to [**systemd step 3**](#3-copy-the-ceph-files-and-configure-collection).

**Recovery only.** Automatic binary rollback does not revert account
changes. Use the original recovery directory from this compute, before
the old IDs are reused. If opening a new shell, set `backup` to the
printed absolute path first. Restore only after confirming the original
IDs are free or still belong to the exporter.

```bash
(
  set -eu
  service=prometheus-libvirt-exporter
  account=libvirt-exporter
  read -r uid_before gid_before < <(sudo cat "${backup:?set the recovery directory}/ids")
  if systemctl is-active --quiet "$service"; then sudo systemctl stop "$service"; fi
  if [[ $(getent group "$account" | cut -d: -f3) != "$gid_before" ]]; then
    sudo groupmod -g "$gid_before" "$account"
  fi
  sudo usermod -u "$uid_before" -g "$gid_before" "$account"
  if sudo test -f "$backup/permissions"; then
    sudo setfacl --restore="$backup/permissions"
  fi
  if sudo test -f "$backup/was-active"; then sudo systemctl start "$service"; fi
  id "$account"
)
```

Restoring the old IDs also restores any previous libvirt access problem.
See [groupmod](https://man7.org/linux/man-pages/man8/groupmod.8.html),
[usermod](https://man7.org/linux/man-pages/man8/usermod.8.html) and
[setfacl](https://man7.org/linux/man-pages/man1/setfacl.1.html) for the
effects on file ownership and permission restoration.

## Reference

### Installer options

For both modes use the same flags when checking and installing.
Run `bash ./install.sh --help` to see all flags. If the executable bit
was lost during file transfer, use `chmod +x ./install.sh`. The script
looks for a running `nova_libvirt` in Docker, then Podman, and assumes
native libvirt if neither lookup succeeds.

| Option | When to use it |
| --- | --- |
| `--runtime host`, `--runtime docker`, `--runtime podman` | Specify where libvirt runs. For example, `--docker --runtime podman` starts the exporter with Docker and looks for libvirt in Podman. |
| `--container NAME` | Select a Kolla daemon other than `nova_libvirt`. |
| `--socket PATH` | Use a different read-only socket ending in `-sock-ro`. |
| `--user NAME` | Select a different local service account. Adjust file permissions accordingly. |
| `--uid N --gid N` | Override both IDs together. Existing service accounts must match. Docker uses the pair directly. |
| `--binary PATH` | Specify a different candidate binary for systemd. |
| `--web-config PATH` | Enable [web authentication or TLS](web-config.md) on a new installation. Keep Docker configs and certificates under /etc/libvirt-exporter. |

### Multiple Ceph clusters

The one-cluster and two-cluster examples are included in **step 3** of
each installation. Keep cluster names consistent across computes.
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
or `--ceph.config.file`. The installation examples use YAML throughout.

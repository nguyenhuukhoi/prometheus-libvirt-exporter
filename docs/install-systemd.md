# Install the exporter with systemd

**English** | [Tiếng Việt](vi/install-systemd.md)

Choose your steps in the [overview](ceph-rbd.md#overview) first.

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
monitor_uid=$(sudo docker exec nova_libvirt id -u prometheus)
monitor_gid=$(sudo docker exec nova_libvirt id -g prometheus)
if [[ $monitor_uid =~ ^[1-9][0-9]*$ && $monitor_gid =~ ^[1-9][0-9]*$ ]]; then
  exporter_user="$monitor_uid:$monitor_gid"
  echo "Kolla prometheus UID:GID = $exporter_user"
  # Look up the numeric IDs on the compute host, outside nova_libvirt.
  getent passwd "$monitor_uid" || echo "No host user found for UID $monitor_uid"
  getent group "$monitor_gid" || echo "No host group found for GID $monitor_gid"
else
  unset monitor_uid monitor_gid exporter_user
  echo "STOP: cannot read the prometheus UID and GID from nova_libvirt"
fi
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
  echo "Host user name libvirt-exporter is available"
fi
getent group libvirt-exporter || echo "Host group name libvirt-exporter is available"
```

| Host result | Next step for systemd |
| --- | --- |
| Both names and both numeric IDs are available | Create the account and group below before the standalone check. |
| The existing account has the same UID and primary GID as Kolla | Reuse it and skip creation. |
| The account has different IDs, for example `901:902` while Kolla reports `42472:42472` | Skip account creation. Follow [Fix an existing Kolla account](troubleshooting.md#fix-an-existing-kolla-account). |
| Only the group name exists, or another identity owns either ID | Resolve the conflict before creating the account. Do not reassign IDs or change an unrelated group. |

Run these commands **only for the first row**. `useradd` warns that the UID is
greater than `SYS_UID_MAX`. This is expected with the Kolla IDs.

```sh
sudo groupadd --system --gid "${monitor_gid:?read the Kolla IDs first}" libvirt-exporter &&
  sudo useradd --system --uid "$monitor_uid" --gid "$monitor_gid" \
    --no-create-home --shell /usr/sbin/nologin libvirt-exporter
```

#### A2b. Native libvirt

Skip this section for Kolla. Use a local account authorized for read-only access.

```sh
id libvirt-exporter >/dev/null 2>&1 || sudo useradd --system --user-group --no-create-home \
  --shell /usr/sbin/nologin libvirt-exporter
if monitor_uid=$(id -u libvirt-exporter) && monitor_gid=$(id -g libvirt-exporter); then
  exporter_user="$monitor_uid:$monitor_gid"
  echo "Exporter UID:GID = $exporter_user"
else
  unset monitor_uid monitor_gid exporter_user
  echo "STOP: the libvirt-exporter account does not exist"
fi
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
  These commands can replace existing files. [Back up first](ceph-rbd.md#before-changing-an-existing-installation).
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
| `monitors` | Optional list of monitor addresses and ports. Omit it to read `mon_host` from `conf`. See [monitor matching](rbd-metrics.md#how-disks-are-matched-to-clusters). |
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

- `Action org.libvirt.unix.monitor is not registered` — [check the Kolla host policy](troubleshooting.md#missing-libvirt-monitor-action-on-kolla).
- `access denied by policy` — [check the account the policy allows](troubleshooting.md#common-problems).
- `UID` or `GID ... will not be changed` — [check the existing account](troubleshooting.md#fix-an-existing-kolla-account).
- `exit status 13` — [check the keyring and pool permissions](troubleshooting.md#rbd-query-failed-with-info-exit-status-13).

If the check passes, install the binary and enable the new unit.

```bash
sudo ./install.sh --systemd --ceph-config /etc/libvirt-exporter/clusters.yml
```

The installer backs up an old binary and creates the missing unit.
It checks the listener and plain HTTP scrape before enabling the service.

**If A4a succeeded, skip to step 5.**

#### A4b. Enable Ceph on an existing unit

[Back up the unit and its overrides](ceph-rbd.md#before-changing-an-existing-installation)
before editing. This path assumes the unit runs the static binary in
`/opt/prometheus-libvirt-exporter` directly.

```bash
sudo systemctl cat prometheus-libvirt-exporter
sudo systemctl edit prometheus-libvirt-exporter
```

In the editor, write above the line `### Edits below this comment will be discarded`.
systemd drops everything below it. Reset `ExecStart` and copy the current full command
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

- `Action org.libvirt.unix.monitor is not registered` — [check the Kolla host policy](troubleshooting.md#missing-libvirt-monitor-action-on-kolla).
- `access denied by policy` — [check the account the policy allows](troubleshooting.md#common-problems).
- `UID` or `GID ... will not be changed` — [check the existing account](troubleshooting.md#fix-an-existing-kolla-account).
- `exit status 13` — [check the keyring and pool permissions](troubleshooting.md#rbd-query-failed-with-info-exit-status-13).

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

- `Action org.libvirt.unix.monitor is not registered` — [check the Kolla host policy](troubleshooting.md#missing-libvirt-monitor-action-on-kolla).
- `access denied by policy` — [check the account the policy allows](troubleshooting.md#common-problems).
- `exit status 13` — [check the keyring and pool permissions](troubleshooting.md#rbd-query-failed-with-info-exit-status-13).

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

- No `used_bytes` samples — [verify active disks and skipped images](rbd-metrics.md#verify-collection).
- `routing_errors` above zero — [compare the monitor endpoints](rbd-metrics.md#how-disks-are-matched-to-clusters).
- `collector_errors` above zero — [check failed queries](rbd-metrics.md#libvirt_domain_rbd_collector_errors).

For errors run `sudo journalctl -u prometheus-libvirt-exporter -n 30`.

Once the checks pass, installation is complete. For a new scrape job, continue to [Prometheus and dashboards](rbd-metrics.md#prometheus-and-dashboards).

## Upgrade an existing systemd service

[Save the current files](ceph-rbd.md#before-changing-an-existing-installation) before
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

- `Action org.libvirt.unix.monitor is not registered` — [check the Kolla host policy](troubleshooting.md#missing-libvirt-monitor-action-on-kolla).
- `access denied by policy` — [check the account the policy allows](troubleshooting.md#common-problems).
- `exit status 13` — [check the keyring and pool permissions](troubleshooting.md#rbd-query-failed-with-info-exit-status-13).

If the check reports `Existing libvirt-exporter UID 901 will not be changed`
or a GID mismatch, follow [Fix an existing Kolla account](troubleshooting.md#fix-an-existing-kolla-account)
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

- No `used_bytes` samples — [verify active disks and skipped images](rbd-metrics.md#verify-collection).
- `routing_errors` above zero — [compare the monitor endpoints](rbd-metrics.md#how-disks-are-matched-to-clusters).
- `collector_errors` above zero — [check failed queries](rbd-metrics.md#libvirt_domain_rbd_collector_errors).

If the checks pass and the scrape target is unchanged, the upgrade is complete.

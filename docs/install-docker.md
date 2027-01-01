# Install the exporter with Docker

Choose your steps in the [overview](ceph-rbd.md#overview) first.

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

For manual installation, `--user "$exporter_user"` expands to
`--user 42472:42472` with the default IDs. Docker can run with numeric IDs
even if `id` inside the exporter container cannot display their names.
A host Polkit rule that matches a username still needs the host to resolve
that UID. If access fails, [check the host policy](troubleshooting.md#missing-libvirt-monitor-action-on-kolla).

#### B2b. Native libvirt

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
| `monitors` | Optional list of monitor addresses and ports. Omit it to read `mon_host` from `conf`. See [monitor matching](rbd-metrics.md#how-disks-are-matched-to-clusters). |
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
Set `ref` to the release tag or commit your image was built from. The command
downloads the script to your working directory. Check that it matches your
image before running it with `sudo`. If unsure, use [B4b](#b4b-manual-installation).
Run the following commands from the same directory.

```bash
ref=TAG_OR_COMMIT
curl -fsSL "https://raw.githubusercontent.com/nguyenhuukhoi/prometheus-libvirt-exporter/$ref/install.sh" \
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

- `Action org.libvirt.unix.monitor is not registered` — [check the Kolla host policy](troubleshooting.md#missing-libvirt-monitor-action-on-kolla).
- `rbd info: exit status 5` — [run the query inside the image](troubleshooting.md#docker-check-reports-rbd-info-exit-status-5).
- `exit status 13` — [check the keyring and pool permissions](troubleshooting.md#rbd-query-failed-with-info-exit-status-13).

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
| `--mount ... readonly` | Make the libvirt socket directory and config files available at the shown paths. Mount the whole `/run/libvirt` directory. A mount of the socket file alone stops working when libvirt restarts. Libvirt still checks access to each socket, including the read-write one. |
| `--read-only`, `--cap-drop ALL`, `--security-opt no-new-privileges` | Keep the container filesystem read-only, drop Linux capabilities and prevent the process from gaining privileges. |
| `-d`, `--restart unless-stopped` | Run in the background and restart after a reboot unless manually stopped. |

**Check access.** This temporary container checks libvirt and Ceph, then
exits without opening port 9000. Stop if the check fails. If no eligible
image was available, verify access with a running VM in **step 5**.

```sh
sudo docker run --rm --network host --read-only \
  --cap-drop ALL --security-opt no-new-privileges \
  --user "${exporter_user:?resolve UID and GID first}" \
  --mount type=bind,src=/run/libvirt,dst=/run/libvirt,readonly \
  --mount type=bind,src=/etc/libvirt-exporter,dst=/etc/libvirt-exporter,readonly \
  "$image" --check-config --libvirt.uri=/run/libvirt/libvirt-sock-ro \
  --collector.ceph-rbd --ceph.config.file=/etc/libvirt-exporter/clusters.yml
```

**If the check fails**, fix the reported error and repeat the check before continuing.

- `Action org.libvirt.unix.monitor is not registered` — [check the Kolla host policy](troubleshooting.md#missing-libvirt-monitor-action-on-kolla).
- `rbd info: exit status 5` — [run the query inside the image](troubleshooting.md#docker-check-reports-rbd-info-exit-status-5).
- `exit status 13` — [check the keyring and pool permissions](troubleshooting.md#rbd-query-failed-with-info-exit-status-13).

If you use TLS, Basic Auth, a different port or a different socket, check
the [Docker health options](#docker-health-check) before starting the container.

**Replacement only.** Skip to **Start the container** for a new install.
[Back up any host files](ceph-rbd.md#before-changing-an-existing-installation) before
editing them. Check `sudo docker ps -a` first. The old container must be
named `prometheus-libvirt-exporter` and the backup name must be free.
The commands below briefly interrupt scrapes. Run them only after the
access check passes. If the rename fails, start the original container again.

```bash
sudo docker stop prometheus-libvirt-exporter &&
  sudo docker rename prometheus-libvirt-exporter prometheus-libvirt-exporter-backup
```

**Start the container.** Keep the backup until **step 5** succeeds.
If startup or verification fails, [restore the original container](troubleshooting.md#docker-rollback).

```sh
sudo docker run -d --name prometheus-libvirt-exporter \
  --restart unless-stopped --network host --read-only \
  --cap-drop ALL --security-opt no-new-privileges \
  --user "${exporter_user:?resolve UID and GID first}" \
  --mount type=bind,src=/run/libvirt,dst=/run/libvirt,readonly \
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

- No `used_bytes` samples — [verify active disks and skipped images](rbd-metrics.md#verify-collection).
- `routing_errors` above zero — [compare the monitor endpoints](rbd-metrics.md#how-disks-are-matched-to-clusters).
- `collector_errors` above zero — [check failed queries](rbd-metrics.md#libvirt_domain_rbd_collector_errors).

Once the checks pass, installation is complete. For a new scrape job, continue to [Prometheus and dashboards](rbd-metrics.md#prometheus-and-dashboards).

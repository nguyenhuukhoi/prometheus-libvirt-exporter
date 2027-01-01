# prometheus-libvirt-exporter deployment guide

**English** | [Tiếng Việt](vi/deployment-guide.md)

Every step from cloning the repository and building the image to seeing metrics, with explanations. If you already have the image and the Ceph key, use "Quick start" in the [README](../README.md#quick-start). The variables are listed in [variables.md](variables.md).

| Component | Version |
|---|---|
| Exporter | 1.3.0 |
| Ceph client in the image | 20.2.6 |
| Base image | `ubuntu:24.04` |
| Ansible | see [requirements](../README.md#requirements) |

Not tested yet: multiple Ceph clusters, Podman, aes256k Ceph keys, libvirt installed directly on the host.

Replace these values with your own:

| In this guide | Replace with |
|---|---|
| `<branch-or-tag>` | The playbook version you want, for example `master` |
| `harbor.example.com` | Registry address |
| `monitoring` | Project in the registry. It must already exist |
| `192.0.2.11` | IP of a compute |
| `volumes`, `vms` | Ceph pools that hold VM disks |

## Overview

```
 Build machine (Docker)          Ansible machine                   Compute
 build.sh ──► image ──► Harbor   libvirt-exporter.sh ──Ansible──► container prometheus_libvirt_exporter_k :9000
                          │      /etc/libvirt-exporter/               ▲
                          │      (ceph.conf + keyring) ── copy ──► /etc/prometheus-libvirt-exporter/
                          └────────── the compute pulls it ───────────┘
```

The exporter asks two places: **libvirt** (CPU, memory, network and disk of each VM) and **Ceph** (how much space each volume really takes). For example, a VM has a 1 GiB disk (`provisioned_bytes` = 1073741824) but has used only 108 MiB of it (`used_bytes` = 113246208). Libvirt does not know the 108 MiB figure, so the exporter also needs `ceph.conf` and a keyring.

## Step 1. Build the image and push it to Harbor (build machine)

You need Docker and internet access. The registry project must already exist.

```bash
git clone -b <branch-or-tag> https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter/docker

docker login harbor.example.com
REGISTRY=harbor.example.com NAMESPACE=monitoring CEPH_VERSION=20.2.6 PUSH=yes ./build.sh
```

| Part | Meaning |
|---|---|
| `REGISTRY`, `NAMESPACE` | Registry and project that receive the image. Required |
| `CEPH_VERSION=20.2.6` | Selects the Ceph client version. Without it you get the version in Ubuntu 24.04 (19.2.3) |
| `PUSH=yes` | Pushes after building. Without it the image stays on the build machine |
| `./build.sh` | Compiles the exporter from this clone, installs `ceph-common`, checks the image and tags it |

**Variables must come before `./build.sh`.** In `./build.sh PUSH=yes` the variable is ignored without an error.

If you reach the internet through a proxy, see [Build behind a proxy](build-image.md#build-behind-a-proxy).

On success the last line is:

```
IMAGE=harbor.example.com/monitoring/prometheus-libvirt-exporter-k:1.3.0-ceph20.2.6
```

The tag reads: exporter `1.3.0`, Ceph client `20.2.6`. You will use the part after the last `:` in step 4.

## Step 2. Create a read-only Ceph key (Ceph admin machine, once)

```bash
umask 077
ceph auth get-or-create client.libvirt-exporter \
  mon 'allow r' \
  osd 'profile rbd-read-only pool=volumes, profile rbd-read-only pool=vms' \
  -o primary.client.libvirt-exporter.keyring
```

The exporter only reads, so do not share the Cinder or Nova key with it: those keys can write to volumes. `umask 077` makes the key file readable only by its owner.

## Step 3. Place ceph.conf and the keyring (Ansible machine, once)

Copy `ceph.conf` and the keyring from step 2 to the Ansible machine, then:

```bash
sudo install -d -o "$USER" -m 0750 /etc/libvirt-exporter
install -m 0600 ceph.conf /etc/libvirt-exporter/primary.conf
install -m 0600 primary.client.libvirt-exporter.keyring /etc/libvirt-exporter/
ls -l /etc/libvirt-exporter
```

| Part | Meaning |
|---|---|
| `install -d -o "$USER" -m 0750` | Creates the directory for the account that runs Ansible. Others cannot enter it |
| `install -m 0600` | Copies the file and sets its mode in one command, readable only by that account. The keyring is the password to Ceph |
| `primary` | A cluster name of your choice, matching `name: "primary"` in step 4 |

During deployment the role copies both files to `/etc/prometheus-libvirt-exporter/ceph/` on each compute. The role manages that directory. Do not edit it by hand, because the next deployment overwrites it.

## Step 4. Install the collection and set the variables (Ansible machine)

```bash
git clone -b <branch-or-tag> https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter/deploy/ansible
```

Install the `community.docker` collection, which Ansible uses to control Docker. Do this once, only on the Ansible machine:

```bash
ansible-galaxy collection install -r requirements.yml
ansible-galaxy collection list community.docker    # must be 3.6.0 or later
```

If you installed Ansible with `pip install ansible` (the full package), the collection is already included. With `ansible-core` you must run the command above.

Create the inventory and variable files from the samples:

```bash
cp inventory.example.ini inventory.ini
cp vars/site.example.yml vars/site.yml
```

Edit `inventory.ini`: the name and IP of each compute. `ansible_user` is the SSH account, either root or an account with sudo.

Edit `vars/site.yml`:

```yaml
libvirt_exporter_registry: "harbor.example.com"
libvirt_exporter_namespace: "monitoring"
libvirt_exporter_tag: "1.3.0-ceph20.2.6"     # the tag built in step 1

libvirt_exporter_hosts: "compute"            # host group in the inventory
libvirt_exporter_port: 9000
libvirt_exporter_interface: ""               # for example "bond0": listen only on the IP of this interface
libvirt_exporter_install_polkit_action: true # install libvirt's view-only permission if the compute lacks it

libvirt_exporter_enable_ceph: true
libvirt_exporter_ceph_clusters:
  - name: "primary"
    conf: "/etc/libvirt-exporter/primary.conf"
    user: "libvirt-exporter"                 # key name, without "client."
    keyring: "/etc/libvirt-exporter/primary.client.libvirt-exporter.keyring"
    pools: ["volumes", "vms"]                # pools that hold VM disks
```

Git ignores `inventory.ini` and `vars/site.yml`, so `git pull` does not overwrite them and you cannot commit them by accident. After building a new version you usually only change `libvirt_exporter_tag`.

## Step 5. Deploy (Ansible machine)

```bash
./libvirt-exporter.sh precheck -i inventory.ini -e @vars/site.yml
./libvirt-exporter.sh pull     -i inventory.ini -e @vars/site.yml
./libvirt-exporter.sh deploy   -i inventory.ini -e @vars/site.yml
```

| Part | Meaning |
|---|---|
| `-i inventory.ini` | The inventory, meaning the list of machines |
| `-e @vars/site.yml` | Loads variables from a file. The `@` means "read this file" |

**`precheck`** only checks: whether the variables are valid, the Ceph files exist, the port is free and libvirt can be read. On success it shows `changed=0 failed=0`.

**`pull`** downloads the image to the computes in advance, so the container is down only briefly during deployment.

**`deploy`** does the following in order:

1. Checks the variables, port and permissions again.
2. Writes the new configuration to a temporary directory on the compute and runs a temporary container to test access to libvirt and Ceph. **If this fails it stops, and the running container and its configuration are not touched.**
3. After the test passes, writes the real configuration, including `ceph.conf` and the keyring.
4. Creates or replaces the container.
5. Calls the exporter port and waits until both libvirt and Ceph metrics are available.

In item 5 you will often see a few `FAILED - RETRYING ... (29 retries left)` lines. That is the wait for the first Ceph scan, not an error. Look only at the final summary:

```
compute01 : ok=36  changed=5  unreachable=0  failed=0
```

| You see | It means |
|---|---|
| `failed=0`, `unreachable=0` | Success |
| `changed` above 0 | Something changed. A first installation usually shows 5 |
| `changed=0` | Nothing new, the container was left alone |

### Deploy while Ceph does not work

By default a wrong Ceph key or an unreachable cluster stops `deploy` before the container is replaced. To deploy anyway and collect at least the libvirt metrics, set this in `vars/site.yml`, or add `-e libvirt_exporter_ceph_required=false` for one run:

```yaml
libvirt_exporter_ceph_required: false    # default true
```

| Error | `true` (default) | `false` |
|---|---|---|
| Wrong key, no permission on the pool, Ceph unreachable | Stops | Warns and deploys |
| libvirt cannot be read, `web.yml` is invalid | Stops | Stops |
| `ceph.conf` is broken or has no `mon_host` | Stops | Stops, because the exporter cannot start with it |
| `ceph.conf` or the keyring is missing on the Ansible machine | Stops | Stops |

RBD usage appears by itself at the next scan once Ceph works again. If the key was wrong, replace the keyring and run `deploy` again. With `false`, `deploy` and `check` no longer report RBD errors, so alert on `libvirt_domain_rbd_collector_errors > 0` in Prometheus.

## Step 6. Verify (Ansible machine)

```bash
./libvirt-exporter.sh check -i inventory.ini -e @vars/site.yml

curl -s --noproxy "*" http://192.0.2.11:9000/metrics | grep rbd_collector
```

`--noproxy "*"` makes curl call the compute directly instead of through the proxy. Sample results from one compute:

| Metric | Value | Meaning |
|---|---|---|
| `libvirt_domain_rbd_collector_disks` | 47 | RBD disks found |
| `libvirt_domain_rbd_collector_errors` | 0 | Disks that could not be read |
| `libvirt_domain_rbd_collector_skipped` | 0 | Disks skipped |

See the container and its log on every compute at once:

```bash
A="ansible -i inventory.ini compute -b -m command -a"
$A "docker ps --filter name=prometheus_libvirt_exporter_k"
$A "docker logs --tail 3 prometheus_libvirt_exporter_k"
$A "docker exec prometheus_libvirt_exporter_k rbd --version"
```

You should see `(healthy)` and `ceph version 20.2.6`. Ansible prints `CHANGED` for every command of this kind, including read-only ones.

Finally, add the computes to Prometheus:

```yaml
  - job_name: libvirt
    scrape_interval: 30s
    static_configs:
      - targets: ['192.0.2.11:9000', '192.0.2.12:9000']
```

## Enable a password and HTTPS (optional)

By default the exporter listens on every IP of the compute. Anyone who can reach port 9000 can read the metrics, including VM and project names. Set `libvirt_exporter_interface` to the management interface. To restrict access further, enable a password (basic auth), HTTPS (TLS) or both.

| Choice | Blocks people without the password | Encrypts traffic |
|---|---|---|
| Password only | Yes | No, the password crosses the network in almost readable form |
| HTTPS only | No | Yes |
| **Both (recommended)** | Yes | Yes |

The image already contains `htpasswd` and `openssl`, so nothing needs to be installed on the host.

### 1. Hash the password

Run this on a machine with Docker, such as the build machine. Skip it if you only use HTTPS.

```bash
docker run --rm -it --entrypoint htpasswd \
  harbor.example.com/monitoring/prometheus-libvirt-exporter-k:1.3.0-ceph20.2.6 \
  -nBC 10 prometheus
```

The command asks for the password and prints `prometheus:$2y$10$...`. The part after the `:` is the hash. The password cannot be read back from it.

### 2. Prepare the certificate

Skip this if you only use a password. Put the files in `/etc/libvirt-exporter/` on the Ansible machine, in one of two forms:

| Form | Files |
|---|---|
| Two files | `server.crt` (certificate) and `server.key` (key) |
| One `.pem` file | `server.pem` containing the certificate, the intermediate CA certificate (if any) and the key |

Both forms must be PEM, meaning the file starts with `-----BEGIN ...`. The key must not have a passphrase.

**With an internal CA:** request a certificate that lists the IP of every compute. Keep the two files, or join them into one:

```bash
cat server.crt intermediate-ca.crt server.key | install -m 0600 /dev/stdin /etc/libvirt-exporter/server.pem
```

The server certificate must come before the CA certificate. The key can be first or last.

**Without a CA:** create a self-signed certificate valid for 825 days:

```bash
openssl req -x509 -newkey rsa:2048 -nodes -days 825 \
  -subj "/CN=libvirt-exporter" \
  -addext "subjectAltName=IP:192.0.2.11,IP:192.0.2.12" \
  -keyout /etc/libvirt-exporter/server.key \
  -out /etc/libvirt-exporter/server.crt
```

`subjectAltName` must contain the IP of **every** compute. Prometheus cannot connect to a compute whose IP is missing. When you add a compute, create the certificate again.

### 3. Create `web.yml`

The file is `/etc/libvirt-exporter/web.yml` on the Ansible machine. Write file names only, without paths:

```yaml
basic_auth_users:                 # remove this part if you only use HTTPS
  prometheus: "$2y$10$..."        # the hash from section 1
tls_server_config:                # remove this part if you only use a password
  cert_file: server.crt
  key_file: server.key
```

With a single `.pem` file, use the same name on both lines:

```yaml
tls_server_config:
  cert_file: server.pem
  key_file: server.pem
```

```bash
chmod 0600 /etc/libvirt-exporter/web.yml
```

### 4. Set the variables and deploy

Add this to `vars/site.yml`, then run `deploy`:

```yaml
libvirt_exporter_web_config: "/etc/libvirt-exporter/web.yml"
libvirt_exporter_web_files:                   # remove this variable if you only use a password
  - "/etc/libvirt-exporter/server.crt"
  - "/etc/libvirt-exporter/server.key"
# With one .pem file you only need: ["/etc/libvirt-exporter/server.pem"]
```

### 5. Verify

Once this is enabled, `deploy` and `check` only test whether the port is open, because the playbook does not know the password. Test it yourself with `curl`. `ca.crt` is the CA certificate. For a self-signed certificate use `server.crt` itself:

```bash
U=https://192.0.2.11:9000/metrics
curl -s --noproxy "*" --cacert ca.crt -o /dev/null -w "%{http_code}\n" $U
curl -s --noproxy "*" --cacert ca.crt -u prometheus $U | grep scrape_success
```

If you only use a password, change `https` to `http` and drop `--cacert ca.crt`. Expected results:

| Choice | No password | Correct password | Called over `http://` |
|---|---|---|---|
| Password only | 401 | 200 | Works |
| HTTPS only | 200 | 200 | 400 |
| Both | 401 | 200 | 400 |

On success the second command prints `libvirt_exporter_scrape_success 1`.

### 6. Update Prometheus

Do this together with section 4, otherwise Prometheus loses the metrics. Write the real password to the `.pass` file on the Prometheus machine:

```yaml
  - job_name: libvirt
    scrape_interval: 30s
    scheme: https                 # use http if you only use a password
    basic_auth:                   # remove this part if you only use HTTPS
      username: prometheus
      password_file: /etc/prometheus/libvirt_exporter.pass
    tls_config:                   # remove this part if you only use a password
      ca_file: /etc/prometheus/libvirt_exporter_ca.crt
    static_configs:
      - targets: ['192.0.2.11:9000', '192.0.2.12:9000']
```

### Later changes

| To | Do this |
|---|---|
| Change the password | Change the hash in `web.yml` → `deploy` → change the `.pass` file of Prometheus |
| Replace the certificate | Overwrite the certificate files → `deploy` |
| Turn it off | Remove the two variables from section 4 → `deploy` → remove `scheme`, `basic_auth` and `tls_config` in Prometheus. The role deletes the certificates on the computes |

## Day-to-day tasks

| To | Do this |
|---|---|
| Move to a new exporter or Ceph version | Step 1 → change `libvirt_exporter_tag` → step 5 |
| Update the playbook | On a branch: `git pull`. On a tag: `git fetch --tags`, then `git checkout <new tag>`. Then `precheck` → `deploy` |
| Change the port, pools or Ceph user | Edit `vars/site.yml` → `precheck` → `deploy` |
| Change how often Ceph is scanned (default `10m`) | Set `libvirt_exporter_ceph_refresh_interval: "5m"` in `vars/site.yml` → `deploy`. For one cluster only, set `refresh_interval` in its entry. See [how it works](../../../docs/rbd-metrics.md#how-refresh-intervals-work) |
| Replace the keyring | Overwrite the file from step 3 → `deploy` |
| Go back to the previous version | Set `libvirt_exporter_tag` to the old tag → `deploy` |
| Try one compute first | Add `--limit <host name>` |
| Remove everything | See [Uninstall](#uninstall) |

## Uninstall

Remove the computes from Prometheus first. Otherwise `up` drops to 0 and may trigger alerts. Then run on the Ansible machine:

```bash
./libvirt-exporter.sh destroy -i inventory.ini -e @vars/site.yml
```

Use the same `vars/site.yml` as for the deployment, so that the role finds the right container and directory. To remove one compute only, add `--limit <host name>`.

`destroy` deletes the container and `/etc/prometheus-libvirt-exporter` on the compute, including the keyring, `web.yml` and certificates in it. It does not touch VMs, libvirt or Ceph data. The items below stay. Remove them if you no longer need them:

| What stays | How to remove it |
|---|---|
| Image on the compute | `docker image rm`, see below |
| Registry login in `/root/.docker/config.json`, if you set `libvirt_exporter_registry_username` | `docker logout`, see below. Skip it if other containers pull from the same registry |
| `/usr/share/polkit-1/actions/org.libvirt.unix.monitor.policy`, if the role installed it | Usually leave it. Other libvirt monitoring tools may need it, and it may belong to a libvirt package |
| `/etc/libvirt-exporter` on the Ansible machine | Delete it by hand. It holds the source keyring |
| The `client.libvirt-exporter` key in Ceph | `ceph auth rm client.libvirt-exporter` on the Ceph admin machine, once no compute uses it |

```bash
A="ansible -i inventory.ini compute -b -m command -a"
$A "docker image rm harbor.example.com/monitoring/prometheus-libvirt-exporter-k:1.3.0-ceph20.2.6"
$A "docker logout harbor.example.com"
```

These two commands run on every compute in the inventory. Add `--limit` here too if you removed only one.

## Common errors

| Symptom | Cause and fix |
|---|---|
| `REGISTRY: set REGISTRY, for example ...` | `REGISTRY` was not set for the build |
| The build reports `no usable Ceph repository` | That Ceph version has no packages for the operating system of the base image. Choose another version |
| The tag is the same but the container is recreated | Building again produced a new image under the same tag. To keep the old one use your own tag, for example put `TAG=1.3.0-ceph20.2.6-r2` before `./build.sh` |
| `ansible-playbook not found` | Ansible is not installed. If it is in a virtualenv, run `export ANSIBLE_VENV=/path/to/venv` |
| `couldn't resolve module/action 'community.docker...'` | The collection is missing: `ansible-galaxy collection install -r requirements.yml` |
| `is not a complete image name` | `libvirt_exporter_registry`, `_namespace` or `_tag` is missing in `vars/site.yml` |
| `401 Unauthorized` when pulling | The registry refuses anonymous pulls. Set `libvirt_exporter_registry_username` and `_password`, see [variables.md](variables.md) |
| `The host has no polkit action org.libvirt.unix.monitor` | The compute lacks the file that declares libvirt's view permission, which is common when libvirt runs in a container. Set `libvirt_exporter_install_polkit_action: true` in `vars/site.yml` and run again, see [variables.md](variables.md) |
| `port 9000 is used by pid ...` | Another program holds the port, usually the old exporter. Stop it with `systemctl stop`, even if it is a container managed by systemd (after a plain `docker stop`, systemd starts it again), or change `libvirt_exporter_port` |
| `port 9000 is used by pid ...` shows an exporter that an older version of this role deployed | That container was named `libvirt-exporter`. Run `docker rm -f libvirt-exporter` on the compute, then deploy. The metrics pause until the new container is up |
| `read mon_host: ceph-conf for ... exit status 1` | The file in `conf` has no `mon_host`, is empty, has a syntax error, or is really a keyring. Check with `grep mon_host <file>`. The cluster `name` does not have to match anything |
| It stops at the access test | Wrong user, keyring or pool. The old container and configuration are intact. Fix it and deploy again. To deploy without Ceph, see [Deploy while Ceph does not work](#deploy-while-ceph-does-not-work) |
| You changed a variable but still get the old version | You edited the wrong file. Check `cat vars/site.yml` before deploying |

# Monitor Ceph RBD with the libvirt exporter

**English** | [Tiếng Việt](vi/ceph-rbd.md)

## Overview

Run one exporter per compute for both libvirt and Ceph. Start with
[the installation check](#check-which-exporter-is-installed), then choose
one row below. Use the compute host's Bash shell unless a step names
another machine. Keep the same shell open so later commands can reuse
the variables you set. If a command fails, fix it before continuing.

Already collecting metrics? See [what each RBD metric measures](rbd-metrics.md#rbd-metrics)
and [how to interpret a partial scan](rbd-metrics.md#example-of-a-partial-scan).

| What is installed now? | Which steps should I follow? |
| --- | --- |
| You want systemd and have no unit yet, even if a binary exists under /opt | [A. Install on the host](install-systemd.md#option-a-systemd) |
| A systemd service that needs Ceph enabled for the first time | [A. Configure the host](install-systemd.md#option-a-systemd) and choose **A4b** |
| A new or existing Docker exporter | [B. Install or replace the container](install-docker.md#option-b-docker) |
| An existing systemd service already configured for Ceph | [Upgrade only the binary](install-systemd.md#upgrade-an-existing-systemd-service) |

**Kolla users** can choose either A or B. Decide where to run the
**exporter**. Libvirt can stay in `nova_libvirt` in both cases.

**Which steps do I need on Kolla?** These examples assume one Ceph
cluster and an existing read-only Ceph client. Follow just one row.

| I have | Steps to follow |
| --- | --- |
| A Docker image in a registry | [B1a](install-docker.md#b1a-pull-from-your-registry) → **B1c → B2a → B3b → B3c**. Choose **B4a** for the installer or **B4b** for manual setup. |
| Source code for a Docker build | [B1b](install-docker.md#b1b-build-the-ceph-image-from-source) → **B1c → B2a → B3b → B3c**. Choose **B4a** or **B4b**. |
| A new host service | [Systemd step 1](install-systemd.md#1-prepare-the-compute-and-binary) → **A2a → A3b → A3c**. Choose **A4a** for the installer or **A4c** for manual setup. |

Finish with **step 5** for [Docker](install-docker.md#5-verify-docker-and-rbd-metrics)
or [systemd](install-systemd.md#5-verify-systemd-and-rbd-metrics). Replacing a Docker container always uses **B4b**.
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
[Restore the previous exporter](troubleshooting.md#restore-the-previous-exporter) if verification fails.

## Guides

| Guide | Contents |
| --- | --- |
| [Install with systemd](install-systemd.md) | New host service, enabling Ceph on an existing unit and binary upgrades |
| [Install with Docker](install-docker.md) | Pulling or building the Ceph image, starting, replacing and checking the container |
| [RBD metrics](rbd-metrics.md) | Meaning of each metric, labels, PromQL, Grafana, refresh timing and multiple clusters |
| [Troubleshooting and rollback](troubleshooting.md) | Access errors, Kolla account IDs and restoring the previous exporter |
| [Web authentication and TLS](web-config.md) | Passwords, certificates and the Prometheus side |

## Installer options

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

# Deploy with Ansible

**English** | [Tiếng Việt](README.vi.md)

This playbook runs the exporter as a Docker container on your compute hosts. The exporter tells Prometheus how much CPU, memory, network and disk each VM uses, and how much space each Ceph volume really takes. For a single host see [Install the exporter with Docker](../../docs/install-docker.md).

- Needs only Ansible and Docker.
- You build the image from this repository and push it to your own registry. You can choose the Ceph client version.
- Access to libvirt and Ceph is tested before the container is replaced. If the test fails, the running container and its configuration stay as they are.
- The container runs as an unprivileged user with a read-only filesystem and no capabilities.

## Requirements

| Machine | Needs |
|---|---|
| Ansible machine | Ansible and the `community.docker` collection 3.6.0 or later. The full `ansible` package includes it. With `ansible-core`, install it from `requirements.yml` |
| Compute | Docker, Python 3 and `python3-requests`, libvirt with the `/run/libvirt/libvirt-sock-ro` socket |
| Build machine | Docker, git, internet access or a proxy |

## Quick start

For when the image is already in your registry and the Ceph files are in `/etc/libvirt-exporter/`. Otherwise follow the [deployment guide](docs/deployment-guide.md).

```bash
git clone -b <branch-or-tag> https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter/deploy/ansible
ansible-galaxy collection install -r requirements.yml
cp inventory.example.ini inventory.ini    # set the compute IPs
cp vars/site.example.yml vars/site.yml    # set the registry, tag and Ceph clusters

./libvirt-exporter.sh precheck -i inventory.ini -e @vars/site.yml
./libvirt-exporter.sh deploy   -i inventory.ini -e @vars/site.yml
```

The metrics are at `http://<compute IP>:9000/metrics`.

## Commands

| Command | What it does |
|---|---|
| `precheck` | Checks variables, Ceph files, Docker, the port and libvirt access. Changes nothing on the computes |
| `pull` | Pulls the image on every compute |
| `config` | Only writes the configuration files, without testing access |
| `deploy` | Tests access with the new configuration, writes it, creates or replaces the container and checks the metrics. Safe to run again at any time |
| `check` | Checks the running exporter |
| `stop` | Stops the container |
| `destroy` | Removes the container and the configuration directory on the computes. See [what stays](docs/deployment-guide.md#uninstall) |

To try one compute first, add `--limit <host>`.

## Documentation

| Page | Contents |
|---|---|
| [Deployment guide](docs/deployment-guide.md) | Every step explained: build, Ceph key, deploy, verify, upgrade, common errors |
| [Variables](docs/variables.md) | Commonly used variables and their defaults |
| [Build the image](docs/build-image.md) | Build variables, choosing a Ceph version, building behind a proxy |
| [Release notes](../../RELEASE_NOTES.md) | Exporter changes by version |

## License

This directory uses the [Apache License 2.0](LICENSE). The rest of the repository uses MIT. Author: Nguyen Huu Khoi.

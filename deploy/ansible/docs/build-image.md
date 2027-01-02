# Build the image

**English** | [Tiếng Việt](vi/build-image.md)

Run these commands on a machine that has Docker and is logged in to the registry. Variables must come before `./build.sh`.

## Examples

```bash
cd docker

# 1. Ceph client shipped with Ubuntu 24.04 (19.2.3)
REGISTRY=harbor.example.com NAMESPACE=monitoring PUSH=yes ./build.sh

# 2. A specific Ceph client version
REGISTRY=harbor.example.com NAMESPACE=monitoring CEPH_VERSION=20.2.6 PUSH=yes ./build.sh

# 3. Your own tag
REGISTRY=harbor.example.com NAMESPACE=monitoring CEPH_VERSION=20.2.6 TAG=1.3.0-ceph20.2.6-r2 PUSH=yes ./build.sh
```

- `REGISTRY` is the Harbor address and `NAMESPACE` is the Harbor project. Both are required, and the project must already exist.
- `CEPH_VERSION` must have packages for the operating system of the base image (Ubuntu 24.04 `noble`). Otherwise the build stops with an error; see [Choose another base image](#choose-another-base-image). Ceph keys that start with `Ag…` (aes256k) need client 19.2.6 or later in the 19.2 series, or 20.2.4 or later.
- Without `TAG`, the build uses `<exporter version>-ceph<Ceph version>`. Example 2 gives `1.3.0-ceph20.2.6`. Building again overwrites the image with the same tag in the registry. To keep the old one, set your own `TAG` as in example 3.

## Choose a version from the official Ceph repository

List the versions you can choose, meaning those with packages for Ubuntu 24.04 `noble`:

```bash
for v in $(curl -s https://download.ceph.com/ | grep -oE 'debian-(19|20|21)\.[0-9]+\.[0-9]+' | sort -Vu); do
  curl -fsI -o /dev/null "https://download.ceph.com/$v/dists/noble/Release" 2>/dev/null && echo "${v#debian-}"
done
```

Available on 2027-01-01: 20.1.0, 20.1.1, 20.2.1, 20.2.2, 20.2.4, 20.2.5, 20.2.6, 21.1.0, 21.1.1, 21.1.2, 21.2.0, 21.2.1, 21.2.2. A middle number of `2` means a stable release, `1` means a release candidate (RC).

Pick one and set it in `CEPH`:

```bash
CEPH=20.2.6    # or 21.2.2, ...

REGISTRY=harbor.example.com NAMESPACE=monitoring CEPH_VERSION=$CEPH CEPH_REPO=https://download.ceph.com/debian-$CEPH TAG=1.3.0-ceph$CEPH PUSH=yes ./build.sh
```

The build log must contain `Adding Ceph repository https://download.ceph.com/debian-20.2.6 (noble)`.

Without `CEPH_REPO`, the build looks in the Ubuntu repository first and only then in `download.ceph.com`. For example, 19.2.3 is in the Ubuntu repository, so you get the Ubuntu package.

## Choose another base image

The default base image is `ubuntu:24.04`. Some Ceph versions have no packages for it, for example 19.2.5 and 20.2.0. The build then stops with `no usable Ceph repository for noble`. Set `BASE_IMAGE` to a system that has them:

| Ceph client | `BASE_IMAGE` | Package source |
| --- | --- | --- |
| 19.2.3 | Leave unset (`ubuntu:24.04`) | Ubuntu |
| Other 19.2.x | `ubuntu:22.04` or `debian:bookworm-slim` | `download.ceph.com` |
| 20.2.0, the same version as Kolla 2026.1 on Ubuntu | `ubuntu:26.04` | Ubuntu |
| 20.2.1, 20.2.2, 20.2.4, 20.2.5, 20.2.6 | Leave unset (`ubuntu:24.04`) | `download.ceph.com` |

```bash
# Ceph 19.2.5
REGISTRY=harbor.example.com NAMESPACE=monitoring BASE_IMAGE=ubuntu:22.04 CEPH_VERSION=19.2.5 PUSH=yes ./build.sh

# Ceph 20.2.0
REGISTRY=harbor.example.com NAMESPACE=monitoring BASE_IMAGE=ubuntu:26.04 CEPH_VERSION=20.2.0 PUSH=yes ./build.sh
```

- The base image does not have to match the operating system of the compute nodes.
- The tag does not contain the base image. Building 19.2.5 on `ubuntu:22.04` and then on `debian:bookworm-slim` gives the same tag, `1.3.0-ceph19.2.5`, and the second build overwrites the first. To keep both, set `TAG`, for example `TAG=1.3.0-ceph19.2.5-jammy`.
- To list the versions for another base image, replace `noble` in the loop above with `jammy` (Ubuntu 22.04) or `bookworm` (Debian 12).

## Build behind a proxy

```bash
export http_proxy=http://proxy.example.com:3128
export https_proxy=http://proxy.example.com:3128
export no_proxy=localhost,127.0.0.1,::1,.example.com

REGISTRY=harbor.example.com NAMESPACE=monitoring CEPH_VERSION=20.2.6 PUSH=yes ./build.sh
```

- Use lowercase variable names. `build.sh` does not pass an uppercase `HTTPS_PROXY` to the step that installs the Ceph packages.
- To cover a whole domain in `no_proxy`, write `.example.com`. `git` and `curl` ignore `*.example.com` and still go through the proxy.
- With sudo, use `sudo -E ./build.sh` to keep these variables.

These variables apply to `git clone` and to installing the Ceph packages. The Docker service itself pulls the base images and pushes to the registry, so it needs its own proxy settings in `/etc/systemd/system/docker.service.d/http-proxy.conf`:

```ini
[Service]
Environment="HTTP_PROXY=http://proxy.example.com:3128"
Environment="HTTPS_PROXY=http://proxy.example.com:3128"
Environment="NO_PROXY=localhost,127.0.0.1,::1,harbor.example.com"
```

Load the settings with the command below. It restarts Docker, which may stop containers running on the build machine:

```bash
sudo systemctl daemon-reload && sudo systemctl restart docker
```

Common errors when cloning the repository or downloading images:

| Message | What to do |
|---|---|
| `Failed to connect to <proxy>` | The build machine cannot reach the proxy. Check the address, port and firewall |
| `curl 92 HTTP/2 stream ... was not closed cleanly`, `early EOF` | The connection was cut. Try again. If it still fails, run `git config --global http.version HTTP/1.1` and retry |

## Environment variables

| Variable | Default |
|---|---|
| `REGISTRY`, `NAMESPACE`, `IMAGE_NAME` | required, required, `prometheus-libvirt-exporter-k` |
| `BASE_IMAGE` | `ubuntu:24.04` from Docker Hub. Another Ubuntu or Debian image also works, for example a copy on Harbor: `harbor.example.com/library/ubuntu:24.04` |
| `GO_IMAGE` | `golang:1.27-bookworm`, used only for compiling |
| `CEPH_VERSION` | empty = the default version in the repository of `BASE_IMAGE`; `20.2.6` = exactly that version, taken from `download.ceph.com` when the Ubuntu repository does not have it |
| `CEPH_REPO` | empty = `https://download.ceph.com/debian-<version>`; set it for an internal mirror (requires `CEPH_VERSION`) |
| `TAG` | generated as `<version>-ceph<Ceph version>`, for example `1.3.0-ceph20.2.6`. The commit is in the image label `org.opencontainers.image.revision` |

The image contains the source currently checked out in the clone. To build another exporter version, `git checkout` its branch or tag first. If you only need libvirt metrics, build the small image without Ceph: `docker build -f docker/Dockerfile -t prometheus-libvirt-exporter:local .` in the repository root.

#!/usr/bin/env bash
# Build the image with the Ceph tools from this checkout and optionally push it.
# Every setting can be overridden from the environment, for example:
#   REGISTRY=harbor.example.com NAMESPACE=monitoring PUSH=yes ./build.sh
set -euo pipefail

REGISTRY=${REGISTRY:?set REGISTRY, for example REGISTRY=harbor.example.com}
NAMESPACE=${NAMESPACE:?set NAMESPACE, the project on the registry, for example NAMESPACE=monitoring}
IMAGE_NAME=${IMAGE_NAME:-prometheus-libvirt-exporter-k}
BASE_IMAGE=${BASE_IMAGE:-ubuntu:24.04}
GO_IMAGE=${GO_IMAGE:-golang:1.27-bookworm}
CEPH_VERSION=${CEPH_VERSION:-}                 # e.g. 20.2.6, empty = the one BASE_IMAGE offers
CEPH_REPO=${CEPH_REPO:-}                       # empty = download.ceph.com, used only when needed
TAG=${TAG:-}                                   # empty = <version>-ceph<X.Y.Z>
PUSH=${PUSH:-no}
DOCKER=${DOCKER:-docker}

if [ -n "$CEPH_REPO" ] && [ -z "$CEPH_VERSION" ]; then
  echo "ERROR: CEPH_REPO needs CEPH_VERSION" >&2
  exit 1
fi

root=$(cd "$(dirname "$0")/.." && pwd)
version=$(tr -d '[:space:]' < "$root/VERSION")
# A source archive has no .git directory.
revision=$(git -C "$root" describe --always --dirty --exclude '*' --abbrev=7 2>/dev/null || echo unknown)

candidate="$IMAGE_NAME:build-$revision-$$"
# Proxy variables are taken from the calling shell when they are set.
"$DOCKER" build --network=host -f "$root/docker/Dockerfile" --target ceph \
  --build-arg http_proxy --build-arg https_proxy --build-arg no_proxy \
  --build-arg BASE_IMAGE="$BASE_IMAGE" --build-arg GO_IMAGE="$GO_IMAGE" \
  --build-arg CEPH_VERSION="$CEPH_VERSION" --build-arg CEPH_REPO="$CEPH_REPO" \
  --build-arg REVISION="$revision" \
  -t "$candidate" "$root"

run() { "$DOCKER" run --rm --network none --entrypoint "$1" "$candidate" "${@:2}"; }
run prometheus-libvirt-exporter --version
run ceph-conf --version
ceph=$(run rbd --version | awk '{print $3}')
test -n "$ceph"
if [ -n "$CEPH_VERSION" ] && [ "${CEPH_VERSION%%-*}" != "$ceph" ]; then
  echo "ERROR: asked for Ceph $CEPH_VERSION but the image has $ceph" >&2
  exit 1
fi

image="$REGISTRY/$NAMESPACE/$IMAGE_NAME:${TAG:-$version-ceph$ceph}"
"$DOCKER" tag "$candidate" "$image"
"$DOCKER" rmi "$candidate" >/dev/null
if [ "$PUSH" = yes ]; then
  "$DOCKER" push "$image"
fi
echo "IMAGE=$image"

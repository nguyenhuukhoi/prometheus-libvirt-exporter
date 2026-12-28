# syntax=docker/dockerfile:1
ARG CEPH_RELEASE=squid

FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY . .
ARG REVISION=unknown
RUN CGO_ENABLED=0 go build -trimpath -mod=vendor -ldflags="-s -w -X main.revision=$REVISION" -o /exporter .

# Use the distribution's signed repositories for each client major.
FROM debian:trixie-slim AS ceph-base-reef
FROM ubuntu:24.04 AS ceph-base-squid
FROM ubuntu:26.04 AS ceph-base-tentacle

FROM ceph-base-${CEPH_RELEASE} AS ceph
ARG CEPH_RELEASE
ARG CEPH_VERSION
RUN <<'EOF'
set -eu
case "$CEPH_RELEASE" in
  reef) major=18 ;;
  squid) major=19 ;;
  tentacle) major=20 ;;
  *) echo "CEPH_RELEASE must be reef, squid or tentacle" >&2; exit 1 ;;
esac
apt-get update
# Match the upstream version or the complete Debian/Ubuntu package version.
version=$(apt-cache madison ceph-common | awk -v want="${CEPH_VERSION:-}" -v major="$major" '
  $3 ~ ("^" major "[.]") {
    split($3, parts, /[+-]/)
    if (want == "" || want == $3 || want == parts[1]) { print $3; exit }
  }')
if [ -z "$version" ]; then
  echo "No ceph-common package for $CEPH_RELEASE (CEPH_VERSION=${CEPH_VERSION:-latest})" >&2
  apt-cache madison ceph-common >&2
  exit 1
fi
DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends "ceph-common=$version"
for tool in rbd ceph-conf; do
  actual=$("$tool" --version)
  echo "$tool: $actual"
  case "$actual" in
    "ceph version $major."*" $CEPH_RELEASE "*) ;;
    *) echo "Unexpected $tool version for $CEPH_RELEASE" >&2; exit 1 ;;
  esac
done
rm -rf /var/lib/apt/lists/*
EOF
LABEL org.nguyenhuukhoi.libvirt-exporter.ceph-release="${CEPH_RELEASE}"
COPY --from=build /exporter /usr/bin/prometheus-libvirt-exporter
USER 65534:65534
EXPOSE 9000
ENTRYPOINT ["/usr/bin/prometheus-libvirt-exporter"]

FROM scratch AS default
COPY --from=build /exporter /usr/bin/prometheus-libvirt-exporter
USER 65534:65534
EXPOSE 9000
ENTRYPOINT ["/usr/bin/prometheus-libvirt-exporter"]

# syntax=docker/dockerfile:1
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY . .
ARG REVISION=unknown
RUN CGO_ENABLED=0 go build -trimpath -mod=vendor -ldflags="-s -w -X main.revision=$REVISION" -o /exporter .

FROM debian:trixie-slim AS ceph
RUN apt-get update && apt-get install -y --no-install-recommends ceph-common && rm -rf /var/lib/apt/lists/*
COPY --from=build /exporter /usr/bin/prometheus-libvirt-exporter
USER 65534:65534
EXPOSE 9000
ENTRYPOINT ["/usr/bin/prometheus-libvirt-exporter"]

FROM scratch AS default
COPY --from=build /exporter /usr/bin/prometheus-libvirt-exporter
USER 65534:65534
EXPOSE 9000
ENTRYPOINT ["/usr/bin/prometheus-libvirt-exporter"]

#!/usr/bin/env bash
# Check package scripts against a fake systemctl without touching the host.
set -euo pipefail
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir -p "$tmp/bin" "$tmp/systemd"
printf '#!/bin/sh\necho "$*" >> "%s/log"\nexit 1\n' "$tmp" > "$tmp/bin/systemctl"
chmod +x "$tmp/bin/systemctl"
for script in postinstall preremove; do
    sed "s|/run/systemd/system|$tmp/systemd|" "debian/$script.sh" > "$tmp/$script"
done
run() { : > "$tmp/log"; PATH="$tmp/bin:$PATH" sh "$tmp/$1" "${@:2}"; }
# DEB and RPM arguments for an upgrade. A failing systemctl must not matter.
for version in 'configure 1.2.0' 2; do
    # shellcheck disable=SC2086
    run postinstall $version
    grep -Fx 'daemon-reload' "$tmp/log"
    grep -Fx 'try-restart prometheus-libvirt-exporter.service' "$tmp/log"
done
for action in remove 0; do
    run preremove "$action"
    grep -Fx 'disable --now prometheus-libvirt-exporter.service' "$tmp/log"
done
for action in upgrade 1 ''; do
    run preremove "$action"
    test ! -s "$tmp/log"
done
rmdir "$tmp/systemd"
run postinstall configure
test ! -s "$tmp/log"

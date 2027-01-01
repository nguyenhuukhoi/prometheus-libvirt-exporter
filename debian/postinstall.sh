#!/bin/sh
# Shared by the DEB, RPM and APK packages. Never fail the package transaction
# and never start a service that the administrator left stopped.
if [ -d /run/systemd/system ] && command -v systemctl >/dev/null; then
    systemctl daemon-reload || true
    systemctl try-restart prometheus-libvirt-exporter.service || true
fi
exit 0

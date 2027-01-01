#!/bin/sh
# DEB passes "remove" and RPM passes 0 on removal. Upgrades pass other values.
case "${1:-}" in
    remove|0)
        if [ -d /run/systemd/system ] && command -v systemctl >/dev/null; then
            systemctl disable --now prometheus-libvirt-exporter.service || true
        fi ;;
esac
exit 0

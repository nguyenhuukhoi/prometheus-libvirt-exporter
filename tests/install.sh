#!/usr/bin/env bash
# Run without privileges. Redirect installation paths and mock host commands.
set -euo pipefail
(( EUID != 0 )) || { echo "Run as a non-root user"; exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir -p "$tmp"/{bin,opt,etc/systemd/system}
sed -e "s|/opt/|$tmp/opt/|g;s|/etc/systemd/|$tmp/etc/systemd/|g;s/EUID == 0/EUID != 0/" install.sh > "$tmp/install"
export PATH="$tmp/bin:$PATH" LOG="$tmp/actions"
cd "$tmp"
python3 -c 'import socket; socket.socket(socket.AF_UNIX).bind("libvirt-sock-ro")'
cat > bin/mock <<'EOF'
#!/usr/bin/env bash
echo "${0##*/} $*" >> "$LOG"
case ${0##*/} in
    docker|podman)
        [[ $RUNTIME == "${0##*/}" ]] || exit 1
        case "$1 $3" in
            inspect*) echo true ;;
            "exec id") echo 42472 ;;
            "exec getent") [[ $5 == 42472 ]] ;;
        esac ;;
    id)
        if [[ $1 == -g ]]; then echo 986; else echo "$TEST_UID"; fi ;;
    getent) exit 2 ;;
    useradd) exit 99 ;;
    runuser) shift 3; exec "$@" ;;
    ss) if [[ $2 == -ltnp ]]; then echo 'users:(("exporter",pid=123,fd=3))'; fi ;;
    systemctl)
        case "$*" in
            *LoadState*) echo not-found ;;
            *MainPID*) echo 123 ;;
        esac ;;
    curl) echo "libvirt_exporter_scrape_success $HEALTH" ;;
esac
EOF
chmod +x bin/mock
for cmd in docker podman id getent useradd runuser ss systemctl curl; do ln -s mock "bin/$cmd"; done
cat > prometheus-libvirt-exporter <<'EOF'
#!/usr/bin/env bash
echo "$*" >> "$LOG"
[[ $1 == --check-config && $TEST_UID == 42472 ]]
EOF
export TEST_UID=42472 HEALTH=1 RUNTIME=host
run_install() { bash install --socket "$tmp/libvirt-sock-ro" "$@"; }
for RUNTIME in host docker podman; do
    run_install --check-only --ceph-config /etc/clusters.yml --web-config /etc/web.yml > output
    grep -F "detected: $RUNTIME," output
    grep -Fq -- '--collector.ceph-rbd --ceph.config.file=/etc/clusters.yml --web.config.file=/etc/web.yml' "$LOG"
done
if TEST_UID=996 run_install --check-only > output 2>&1; then exit 1; fi
grep -F 'Cannot resolve host UID 996' output
if run_install --check-only --uid 996; then exit 1; fi
if grep -E '^(useradd|systemctl) ' "$LOG"; then exit 1; fi
run_install
grep -Fx 'User=libvirt-exporter' etc/systemd/system/prometheus-libvirt-exporter.service
grep -Fx 'systemctl enable prometheus-libvirt-exporter' "$LOG"
if run_install; then exit 1; fi
rm etc/systemd/system/prometheus-libvirt-exporter.service opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter
rmdir opt/prometheus-libvirt-exporter
: > "$LOG"
if HEALTH=0 run_install; then exit 1; fi
grep -Fx 'systemctl stop prometheus-libvirt-exporter' "$LOG"
if grep -F 'systemctl enable' "$LOG"; then exit 1; fi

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
            "exec id") if [[ $4 == -g ]]; then echo "${MON_GID-43000}"; else echo 42472; fi ;;
            "exec getent") [[ $4:$5 == passwd:42472 || $4:$5 == group:43000 ]] ;;
        esac ;;
    id)
        if [[ ${NEW:-} == yes && ! -e $LOG.created ]]; then exit 1; fi
        if [[ $1 == -g ]]; then echo "$TEST_GID"; else echo "$TEST_UID"; fi ;;
    getent) [[ $1:$2 == "${TAKEN:-}" ]] || exit 2; echo 'occupied:x' ;;
    groupadd) [[ $* == '--system --gid 43000 libvirt-exporter' ]] ;;
    useradd) [[ $* == *'--uid 42472 --gid 43000 libvirt-exporter' ]] && touch "$LOG.created" ;;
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
for cmd in docker podman id getent groupadd useradd runuser ss systemctl curl; do ln -s mock "bin/$cmd"; done
cat > prometheus-libvirt-exporter <<'EOF'
#!/usr/bin/env bash
echo "$*" >> "$LOG"
[[ $1 == --check-config && $TEST_UID == 42472 && $TEST_GID == 43000 ]]
EOF
export TEST_UID=42472 TEST_GID=43000 HEALTH=1 RUNTIME=host
run_install() { bash install --socket "$tmp/libvirt-sock-ro" "$@"; }
for RUNTIME in host docker podman; do
    if [[ $RUNTIME == host ]]; then
        if bash install --print-container-user; then exit 1; fi
    else
        [[ $(bash install --print-container-user --binary /missing) == 42472:43000 ]]
        for gid in '' 0 bad 4294967295; do
            if MON_GID=$gid bash install --print-container-user; then exit 1; fi
        done
    fi
    run_install --check-only --ceph-config /etc/clusters.yml --web-config /etc/web.yml > output
    grep -F "detected: $RUNTIME," output
    grep -Fq -- '--collector.ceph-rbd --ceph.config.file=/etc/clusters.yml --web.config.file=/etc/web.yml' "$LOG"
done
if TEST_UID=996 run_install --check-only > output 2>&1; then exit 1; fi
grep -F 'Cannot resolve host UID 996' output
if TEST_GID=986 run_install --check-only > output 2>&1; then exit 1; fi
grep -F 'Cannot resolve host GID 986' output
if run_install --check-only --uid 996 --gid 43000; then exit 1; fi
if TEST_GID=986 run_install --check-only --use-kolla-ids; then exit 1; fi
if grep -E '^(groupadd|useradd|systemctl) ' "$LOG"; then exit 1; fi
for taken in passwd:42472 group:43000; do
    if NEW=yes TAKEN=$taken run_install --use-kolla-ids; then exit 1; fi
done
if grep -E '^(groupadd|useradd) ' "$LOG"; then exit 1; fi
NEW=yes run_install --use-kolla-ids
test -e "$LOG.created"
grep -Fx 'User=libvirt-exporter' etc/systemd/system/prometheus-libvirt-exporter.service
grep -Fx 'systemctl enable prometheus-libvirt-exporter' "$LOG"
if run_install; then exit 1; fi
rm etc/systemd/system/prometheus-libvirt-exporter.service opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter
rmdir opt/prometheus-libvirt-exporter
: > "$LOG"
if HEALTH=0 run_install; then exit 1; fi
grep -Fx 'systemctl stop prometheus-libvirt-exporter' "$LOG"
if grep -F 'systemctl enable' "$LOG"; then exit 1; fi

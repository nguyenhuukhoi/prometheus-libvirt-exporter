#!/usr/bin/env bash
# Run without privileges. Redirect installation paths and mock host commands.
set -euo pipefail
(( EUID != 0 )) || { echo "Run as a non-root user"; exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir -p "$tmp"/{bin,opt,etc/systemd/system}
sed -e "s|/opt/|$tmp/opt/|g;s|/etc/systemd/|$tmp/etc/systemd/|g;s/EUID == 0/EUID != 0/" \
    -e "s|/etc/libvirt-exporter|$tmp/config|g" install.sh > "$tmp/install"
export PATH="$tmp/bin:$PATH" LOG="$tmp/actions"
cd "$tmp"
python3 -c 'import socket; socket.socket(socket.AF_UNIX).bind("libvirt-sock-ro")'
cat > bin/mock <<'EOF'
#!/usr/bin/env bash
echo "${0##*/} $*" >> "$LOG"
case ${0##*/} in
    docker|podman)
        if [[ ${0##*/} == docker ]]; then
            case "$1 $2" in
                'image inspect') echo sha256:checked; exit 0 ;;
                'container inspect') [[ ${EXISTS:-} == yes ]]; exit $? ;;
                'run --rm') [[ ${FAIL_CHECK:-} != yes ]]; exit $? ;;
                'run -d') echo testcid; exit 0 ;;
                'inspect --format') if [[ $4 == testcid ]]; then echo 123; exit 0; fi ;;
                update*|stop*) exit 0 ;;
            esac
        fi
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
    if [[ $RUNTIME != host ]]; then
        for gid in '' 0 bad 4294967295; do
            if MON_GID=$gid run_install --systemd --check-only; then exit 1; fi
        done
    fi
    run_install --systemd --check-only --ceph-config /etc/clusters.yml --web-config /etc/web.yml > output
    grep -F "detected: $RUNTIME," output
    grep -Fq -- '--collector.ceph-rbd --ceph.config.file=/etc/clusters.yml --web.config.file=/etc/web.yml' "$LOG"
done
if run_install; then exit 1; fi
if TEST_UID=996 run_install --systemd --check-only > output 2>&1; then exit 1; fi
grep -F 'UID 996 will not be changed' output
if TEST_GID=986 run_install --systemd --check-only > output 2>&1; then exit 1; fi
grep -F 'GID 986 will not be changed' output
if run_install --systemd --check-only --uid 996 --gid 43000; then exit 1; fi
if grep -E '^(groupadd|useradd|systemctl) ' "$LOG"; then exit 1; fi
for taken in passwd:42472 group:43000; do
    if NEW=yes TAKEN=$taken run_install --systemd; then exit 1; fi
done
if grep -E '^(groupadd|useradd) ' "$LOG"; then exit 1; fi
NEW=yes run_install --systemd
test -e "$LOG.created"
grep -Fx 'User=libvirt-exporter' etc/systemd/system/prometheus-libvirt-exporter.service
grep -Fx 'systemctl enable prometheus-libvirt-exporter' "$LOG"
if run_install --systemd; then exit 1; fi
rm etc/systemd/system/prometheus-libvirt-exporter.service opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter
rmdir opt/prometheus-libvirt-exporter
: > "$LOG"
if HEALTH=0 run_install --systemd; then exit 1; fi
grep -Fx 'systemctl stop prometheus-libvirt-exporter' "$LOG"
if grep -F 'systemctl enable' "$LOG"; then exit 1; fi

# Native libvirt uses the host account. Kolla supplies both IDs, even
# when the host account differs or the daemon runs under Podman.
RUNTIME=host run_install --systemd --check-only
mkdir config
touch config/clusters.yml config/web.yml
for RUNTIME in host docker podman; do
    : > "$LOG"
    if [[ $RUNTIME == host ]]; then
        TEST_UID=998 TEST_GID=997 run_install --docker
        pair=998:997
    else
        TEST_UID=996 TEST_GID=986 run_install --docker
        pair=42472:43000
        if grep -E '^id ' "$LOG"; then exit 1; fi
    fi
    test "$(grep -Fc -- "--user $pair " "$LOG")" = 2
    grep -Fq 'sha256:checked --check-config' "$LOG"
    grep -Fq 'docker run -d --name prometheus-libvirt-exporter' "$LOG"
    grep -Fx 'docker update --restart unless-stopped testcid' "$LOG"
    if grep -E '^(useradd|groupadd|systemctl) ' "$LOG"; then exit 1; fi
done
: > "$LOG"
run_install --docker --check-only --ceph-config "$tmp/config/clusters.yml" --web-config "$tmp/config/web.yml"
grep -Fq 'prometheus-libvirt-exporter:local-ceph' "$LOG"
grep -Fq "src=$tmp/config,dst=$tmp/config,readonly" "$LOG"
grep -Fq -- "--collector.ceph-rbd --ceph.config.file=$tmp/config/clusters.yml --web.config.file=$tmp/config/web.yml" "$LOG"
if run_install --systemd --docker; then exit 1; fi
if MON_GID=0 run_install --docker; then exit 1; fi
if EXISTS=yes run_install --docker; then exit 1; fi
if FAIL_CHECK=yes run_install --docker; then exit 1; fi
if run_install --docker --web-config /etc/passwd; then exit 1; fi
if grep -F 'docker run -d' "$LOG"; then exit 1; fi
if HEALTH=0 run_install --docker --image example:v1; then exit 1; fi
grep -Fq 'example:v1' "$LOG"
grep -Fx 'docker stop testcid' "$LOG"
if grep -F 'docker update' "$LOG"; then exit 1; fi

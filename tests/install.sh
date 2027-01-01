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
            "exec id") if [[ $4 == -g ]]; then echo "${MON_GID-43000}"; else echo 32001; fi ;;
            "exec getent") [[ $4:$5 == passwd:32001 || $4:$5 == group:43000 ]] ;;
        esac ;;
    id)
        if [[ ${NEW:-} == yes && ! -e $LOG.created ]]; then exit 1; fi
        if [[ $1 == -g ]]; then echo "$TEST_GID"; else echo "$TEST_UID"; fi ;;
    getent) [[ $1:$2 == "${TAKEN:-}" ]] || exit 2; echo 'occupied:x' ;;
    groupadd) [[ $* == '--system --gid 43000 libvirt-exporter' ]] ;;
    useradd) [[ $* == *'--uid 32001 --gid 43000 libvirt-exporter' ]] && touch "$LOG.created" ;;
    runuser) shift 3; exec "$@" ;;
    ss) if [[ $2 == -ltnp ]]; then echo 'users:(("exporter",pid=123,fd=3))'; fi ;;
    systemctl)
        case "$*" in
            *LoadState*) if [[ -f $TEST_UNIT ]]; then echo loaded; else echo not-found; fi ;;
            *ExecStart*) echo "{ path=$TEST_DEST ; argv[]=$TEST_DEST ${TEST_ARGS:---web.listen-address=:9000 --libvirt.uri=$TEST_SOCKET} ; ignore_errors=no ; }" ;;
            *' User '*) echo libvirt-exporter ;;
            restart*) [[ ${FAIL_RESTART:-} != yes ]] ;;
            is-active*) [[ ${INACTIVE:-} != yes ]] ;;
            *MainPID*) echo 123 ;;
        esac ;;
    curl)
        if [[ ${FAIL_NEW:-} == yes ]] && grep -q 'version two' "$TEST_DEST"; then exit 1; fi
        echo "libvirt_exporter_scrape_success $HEALTH" ;;
esac
EOF
chmod +x bin/mock
for cmd in docker podman id getent groupadd useradd runuser ss systemctl curl; do ln -s mock "bin/$cmd"; done
cat > prometheus-libvirt-exporter <<'EOF'
#!/usr/bin/env bash
echo "$*" >> "$LOG"
[[ $1 == --check-config && $TEST_UID == 32001 && $TEST_GID == 43000 ]]
EOF
export TEST_UID=32001 TEST_GID=43000 HEALTH=1 RUNTIME=host
export TEST_UNIT="$tmp/etc/systemd/system/prometheus-libvirt-exporter.service"
export TEST_DEST="$tmp/opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter"
export TEST_SOCKET="$tmp/libvirt-sock-ro"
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
if TEST_UID=901 run_install --systemd --check-only > output 2>&1; then exit 1; fi
grep -F 'UID 901 will not be changed' output
if TEST_GID=902 run_install --systemd --check-only > output 2>&1; then exit 1; fi
grep -F 'GID 902 will not be changed' output
if run_install --systemd --check-only --uid 901 --gid 43000; then exit 1; fi
if grep -E '^(groupadd|useradd|systemctl (start|enable|restart|stop)) ' "$LOG"; then exit 1; fi
for taken in passwd:32001 group:43000; do
    if NEW=yes TAKEN=$taken run_install --systemd; then exit 1; fi
done
if grep -E '^(groupadd|useradd) ' "$LOG"; then exit 1; fi
NEW=yes run_install --systemd
test -e "$LOG.created"
grep -Fx 'User=libvirt-exporter' etc/systemd/system/prometheus-libvirt-exporter.service
grep -Fx 'systemctl enable prometheus-libvirt-exporter' "$LOG"
cp "$TEST_UNIT" original.unit
cp "$TEST_DEST" original.binary
echo '# version two' >> prometheus-libvirt-exporter
: > "$LOG"
run_install --systemd --check-only
if run_install --systemd --ceph-config /etc/other.yml; then exit 1; fi
if run_install --systemd --binary /bin/false; then exit 1; fi
cmp original.binary "$TEST_DEST"
if grep -E '^systemctl (stop|start|restart|enable)' "$LOG"; then exit 1; fi
if TEST_ARGS='--web.listen-address=$ADDRESS' run_install --systemd; then exit 1; fi
if TEST_ARGS="--libvirt.uri=$TEST_SOCKET --web.config.file=/etc/web.yml" run_install --systemd --web-config /etc/wrong.yml; then exit 1; fi
if grep -E '^systemctl (stop|start|restart|enable)' "$LOG"; then exit 1; fi
for failure in FAIL_NEW FAIL_RESTART; do
    : > "$LOG"
    if env "$failure=yes" bash install --systemd --socket "$TEST_SOCKET" > output 2>&1; then exit 1; fi
    grep -F 'Previous binary restored and service verified' output
    cmp original.binary "$TEST_DEST"
    cmp original.unit "$TEST_UNIT"
    grep -Fx 'systemctl start prometheus-libvirt-exporter' "$LOG"
done
: > "$LOG"
if INACTIVE=yes FAIL_RESTART=yes run_install --systemd; then exit 1; fi
if grep -F 'systemctl start ' "$LOG"; then exit 1; fi
cmp original.binary "$TEST_DEST"
: > "$LOG"
TEST_ARGS="--libvirt.uri=$TEST_SOCKET --collector.ceph-rbd --ceph.config.file=/etc/clusters.yml --web.config.file=/etc/web.yml" \
    run_install --systemd --ceph-config /etc/clusters.yml
grep -Fq -- "--check-config --libvirt.uri=$TEST_SOCKET --collector.ceph-rbd --ceph.config.file=/etc/clusters.yml --web.config.file=/etc/web.yml" "$LOG"
grep -Fx 'systemctl restart prometheus-libvirt-exporter' "$LOG"
if grep -F 'systemctl enable' "$LOG"; then exit 1; fi
cmp original.unit "$TEST_UNIT"
cmp original.binary "$TEST_DEST".bak.*
cmp prometheus-libvirt-exporter "$TEST_DEST"
rm "$TEST_UNIT"
cp original.binary "$TEST_DEST"
if HEALTH=0 run_install --systemd; then exit 1; fi
cmp original.binary "$TEST_DEST"
test ! -e "$TEST_UNIT"
run_install --systemd
cmp prometheus-libvirt-exporter "$TEST_DEST"
test -f "$TEST_UNIT"
rm "$TEST_UNIT" "$TEST_DEST"
: > "$LOG"
if HEALTH=0 run_install --systemd; then exit 1; fi
grep -Fx 'systemctl stop prometheus-libvirt-exporter' "$LOG"
test ! -e "$TEST_UNIT" && test ! -e "$TEST_DEST" || exit 1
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
        TEST_UID=901 TEST_GID=902 run_install --docker
        pair=32001:43000
        if grep -E '^id ' "$LOG"; then exit 1; fi
    fi
    test "$(grep -Fc -- "--user $pair " "$LOG")" = 2
    grep -Fq 'sha256:checked --check-config' "$LOG"
    grep -Fq 'docker run -d --name prometheus-libvirt-exporter' "$LOG"
    grep -Fq -- "--env LIBVIRT_HEALTH_SOCKET=$tmp/libvirt-sock-ro" "$LOG"
    # Mount the directory so the container sees a recreated socket.
    test "$(grep -Fc -- "--mount type=bind,src=$tmp,dst=$tmp,readonly" "$LOG")" = 2
    if grep -Fq 'LIBVIRT_HEALTH_MODE=tcp' "$LOG"; then exit 1; fi
    grep -Fx 'docker update --restart unless-stopped testcid' "$LOG"
    if grep -E '^(useradd|groupadd|systemctl) ' "$LOG"; then exit 1; fi
done
: > "$LOG"
run_install --docker --web-config "$tmp/config/web.yml"
grep -Fq -- '--env LIBVIRT_HEALTH_MODE=tcp' "$LOG"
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

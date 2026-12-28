#!/usr/bin/env bash
# First installation on a Linux compute. Never replace an existing service.
set -euo pipefail
die() { echo "ERROR: $*" >&2; exit 1; }
name=prometheus-libvirt-exporter
binary=./$name
account=libvirt-exporter
runtime=auto
container=nova_libvirt
check=no
uid_hint=
gid_hint=
print_user=no
use_kolla=no
socket=
ceph=
web=
while (($#)); do
    case "$1" in
        --help|-h)
            cat <<EOF
sudo bash install.sh [--check-only] [--binary PATH] [--user NAME]
    [--use-kolla-ids | --uid NEW_UID --gid NEW_GID]
    [--runtime auto|host|docker|podman] [--container NAME] [--socket PATH]
    [--ceph-config PATH] [--web-config PATH]
sudo bash install.sh --print-container-user [--runtime docker|podman] [--container NAME]
    Print the Kolla prometheus UID:GID and exit without installing.
Default: install a new host systemd service listening on :9000.
Restrict network access first. --check-only uses an existing account.
EOF
            exit 0 ;;
        --check-only) check=yes; shift; continue ;;
        --print-container-user) print_user=yes; shift; continue ;;
        --use-kolla-ids) use_kolla=yes; shift; continue ;;
    esac
    [[ -n ${2:-} ]] || die "Missing value for $1"
    case "$1" in
        --binary) binary=$2 ;;
        --user) account=$2 ;;
        --uid) uid_hint=$2 ;;
        --gid) gid_hint=$2 ;;
        --runtime) runtime=$2 ;;
        --container) container=$2 ;;
        --socket) socket=$2 ;;
        --ceph-config) ceph=$2 ;;
        --web-config) web=$2 ;;
        *) die "Unknown argument $1" ;;
    esac
    shift 2
done
(( EUID == 0 )) || die "Run with sudo"
[[ $account =~ ^[a-z_][a-z0-9_-]*$ ]] || die "Invalid account"
[[ $container =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || die "Invalid container"
valid_id() { [[ $1 =~ ^[1-9][0-9]{0,9}$ ]] && (( $1 < 4294967295 )); }
if [[ -n $uid_hint || -n $gid_hint ]]; then
    [[ $use_kolla == no ]] || die "Choose automatic or explicit IDs"
    valid_id "$uid_hint" && valid_id "$gid_hint" || die "Provide both --uid and --gid with non-root IDs"
fi
for path in "$ceph" "$web" "$socket"; do
    [[ -z $path || $path =~ ^/[a-zA-Z0-9_./-]+$ ]] || die "Use simple absolute paths"
done
case "$runtime" in
    auto) runtimes=(docker podman) ;;
    host) runtimes=() ;;
    docker|podman) runtimes=("$runtime") ;;
    *) die "Unknown runtime" ;;
esac
daemon=host
for rt in "${runtimes[@]}"; do
    if [[ $("$rt" inspect --format '{{.State.Running}}' "$container" 2>/dev/null || true) == true ]]; then
        daemon=$rt
        break
    fi
done
[[ $runtime == auto || $runtime == "$daemon" ]] || die "Cannot find running $container in $runtime"
if [[ $daemon != host ]]; then
    monitor_uid=$("$daemon" exec "$container" id -u prometheus 2>/dev/null) || monitor_uid=
    monitor_gid=$("$daemon" exec "$container" id -g prometheus 2>/dev/null) || monitor_gid=
    if valid_id "$monitor_uid" && valid_id "$monitor_gid"; then
        if [[ $print_user == yes ]]; then
            printf '%s:%s\n' "$monitor_uid" "$monitor_gid"
            exit 0
        fi
        echo "$container prometheus UID:GID $monitor_uid:$monitor_gid"
        if owner=$(getent passwd "$monitor_uid"); then echo "Host UID $monitor_uid belongs to ${owner%%:*}"; fi
        if group=$(getent group "$monitor_gid"); then echo "Host GID $monitor_gid belongs to ${group%%:*}"; fi
        if [[ $use_kolla == yes ]]; then
            uid_hint=$monitor_uid
            gid_hint=$monitor_gid
        fi
    fi
fi
if [[ $print_user == yes || ( $use_kolla == yes && -z $uid_hint ) ]]; then
    die "Cannot discover non-root prometheus UID and GID in a running $container"
fi
[[ -f $binary ]] || die "Build $binary first"
if [[ -z $socket ]]; then
    for path in /run/libvirt/{libvirt,virtqemud}-sock-ro /var/run/libvirt/libvirt-sock-ro; do
        if [[ -S $path ]]; then socket=$path; break; fi
    done
fi
[[ -S $socket && $socket == *-sock-ro ]] || die "Specify a read-only libvirt socket with --socket"
echo "Libvirt detected: $daemon, socket $socket"
unit=/etc/systemd/system/$name.service
dest=/opt/$name/$name
if [[ $check == no ]]; then
    [[ ! -e $unit && ! -L $unit && ! -e $dest && ! -L $dest ]] || die "Existing installation. Use --check-only and upgrade manually."
    state=$(systemctl show "$name.service" -p LoadState --value) || die "Cannot query systemd"
    [[ $state == not-found ]] || die "Service already registered"
    overrides=$(systemctl show "$name.service" -p DropInPaths --value)
    [[ -z $overrides ]] || die "Existing overrides"
    listeners=$(ss -H -ltn 'sport = :9000')
    [[ -z $listeners ]] || die "Port 9000 already in use"
    if [[ -z $web ]]; then command -v curl >/dev/null || die "Install curl"; fi
fi
if ! id -u "$account" >/dev/null 2>&1; then
    [[ $check == no ]] || die "Missing $account. --check-only never creates accounts."
    opts=(--user-group)
    if [[ -n $uid_hint ]]; then
        if getent passwd "$uid_hint" >/dev/null; then die "UID already in use"; fi
        if getent group "$gid_hint" >/dev/null; then die "GID already in use"; fi
        if [[ $daemon != host ]]; then
            "$daemon" exec "$container" getent passwd "$uid_hint" >/dev/null || die "Cannot resolve UID in $container"
            "$daemon" exec "$container" getent group "$gid_hint" >/dev/null || die "Cannot resolve GID in $container"
        fi
        groupadd --system --gid "$gid_hint" "$account"
        opts=(--uid "$uid_hint" --gid "$gid_hint")
    elif [[ $daemon != host ]]; then
        die "Verify the monitoring identity, then use --use-kolla-ids or --uid and --gid"
    fi
    useradd --system --no-create-home --shell /usr/sbin/nologin "${opts[@]}" "$account"
fi
uid=$(id -u "$account")
gid=$(id -g "$account")
valid_id "$uid" && valid_id "$gid" || die "Refusing root or invalid UID or GID"
[[ -z $uid_hint || $uid == "$uid_hint" ]] || die "Existing $account UID $uid will not be changed"
[[ -z $gid_hint || $gid == "$gid_hint" ]] || die "Existing $account GID $gid will not be changed"
if [[ $daemon != host ]] && ! "$daemon" exec "$container" getent group "$gid" >/dev/null; then
    echo "WARN: Cannot resolve host GID $gid in $container. Testing actual socket access." >&2
fi
if [[ $daemon != host ]] && ! "$daemon" exec "$container" getent passwd "$uid" >/dev/null; then
    echo "WARN: Cannot resolve host UID $uid in $container. Testing actual socket access." >&2
fi
args=(--web.listen-address=:9000 "--libvirt.uri=$socket")
if [[ -n $ceph ]]; then args+=(--collector.ceph-rbd "--ceph.config.file=$ceph"); fi
if [[ -n $web ]]; then args+=("--web.config.file=$web"); fi
# /run is often mounted noexec. Stage on the target filesystem.
stage=$(mktemp -d /opt/libvirt-exporter.XXXXXXXX)
trap 'rm -f -- "$stage/exporter" "$stage/unit"; rmdir "$stage"' EXIT
install -m 0755 "$binary" "$stage/exporter"
chmod 0755 "$stage"
cd /
runuser -u "$account" -- "$stage/exporter" --check-config "${args[@]}"
if [[ $check == yes ]]; then exit 0; fi

cat > "$stage/unit" <<EOF
[Unit]
Description=Prometheus Libvirt Exporter
Wants=network-online.target
After=network-online.target

[Service]
User=$account
ExecStart=$dest ${args[*]}
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF
mkdir -m 0755 "/opt/$name" || die "Target directory already exists. Inspect it before manual installation."
install -m 0755 "$stage/exporter" "$dest"
install -m 0644 "$stage/unit" "$unit"
systemctl daemon-reload
systemctl start "$name"
for attempt in {1..10}; do
    if systemctl is-active --quiet "$name"; then
        pid=$(systemctl show "$name" -p MainPID --value)
        if ss -H -ltnp 'sport = :9000' | grep -F "pid=$pid," >/dev/null; then
            if [[ -n $web ]] || curl -fsS --max-time 35 --noproxy '*' http://127.0.0.1:9000/metrics | grep -x 'libvirt_exporter_scrape_success 1' >/dev/null; then
                systemctl enable "$name"
                if [[ -n $web ]]; then echo "Listener ready. Verify /metrics with your configured credentials."; fi
                exit 0
            fi
            break
        fi
    fi
    sleep 1
done
systemctl stop "$name"
die "Startup or scrape failed. Files retained for inspection. See journalctl -u $name"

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
socket=
ceph=
web=
while (($#)); do
    case "$1" in
        --help|-h)
            cat <<EOF
sudo bash install.sh [--check-only] [--binary PATH] [--user NAME] [--uid NEW_UID]
    [--runtime auto|host|docker|podman] [--container NAME] [--socket PATH]
    [--ceph-config PATH] [--web-config PATH]
Default: install a new host systemd service listening on :9000.
Restrict network access first. --check-only uses an existing account.
EOF
            exit 0 ;;
        --check-only) check=yes; shift; continue ;;
    esac
    [[ -n ${2:-} ]] || die "Missing value for $1"
    case "$1" in
        --binary) binary=$2 ;;
        --user) account=$2 ;;
        --uid) uid_hint=$2 ;;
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
[[ -f $binary ]] || die "Build $binary first"
for path in "$ceph" "$web" "$socket"; do
    [[ -z $path || $path =~ ^/[a-zA-Z0-9_./-]+$ ]] || die "Use simple absolute paths"
done
if [[ -z $socket ]]; then
    for path in /run/libvirt/{libvirt,virtqemud}-sock-ro /var/run/libvirt/libvirt-sock-ro; do
        if [[ -S $path ]]; then socket=$path; break; fi
    done
fi
[[ -S $socket && $socket == *-sock-ro ]] || die "Specify a read-only libvirt socket with --socket"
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
echo "Libvirt detected: $daemon, socket $socket"
if [[ $daemon != host ]]; then
    candidate=$("$daemon" exec "$container" id -u prometheus 2>/dev/null || true)
    if [[ $candidate =~ ^[1-9][0-9]*$ ]]; then
        echo "$container prometheus UID: $candidate"
        if owner=$(getent passwd "$candidate"); then
            echo "Host UID $candidate belongs to ${owner%%:*}. Do not reassign it."
        else
            echo "No host record found. Verify identity and mapping before using --uid $candidate for a new account."
        fi
    fi
fi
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
    opts=()
    if [[ -n $uid_hint ]]; then
        [[ $uid_hint =~ ^[1-9][0-9]{0,9}$ ]] || die "Invalid UID"
        if getent passwd "$uid_hint" >/dev/null; then die "UID already in use"; fi
        if [[ $daemon != host ]]; then
            "$daemon" exec "$container" getent passwd "$uid_hint" >/dev/null || die "Cannot resolve UID in $container"
        fi
        opts=(-u "$uid_hint")
    elif [[ $daemon != host ]]; then
        die "Provision a matching monitoring account or specify a verified --uid"
    fi
    useradd --system --user-group --no-create-home --shell /usr/sbin/nologin "${opts[@]}" "$account"
fi
uid=$(id -u "$account")
[[ $uid != 0 && $(id -g "$account") != 0 ]] || die "Refusing root UID or GID"
[[ -z $uid_hint || $uid == "$uid_hint" ]] || die "Existing $account UID $uid will not be changed"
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

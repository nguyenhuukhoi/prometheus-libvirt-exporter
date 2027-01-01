#!/usr/bin/env bash
# Install on a Linux compute or upgrade an existing systemd binary in place.
set -euo pipefail
die() { echo "ERROR: $*" >&2; exit 1; }
name=prometheus-libvirt-exporter
mode=
image=
binary=./$name
account=libvirt-exporter
runtime=auto
container=nova_libvirt
check=no
uid_hint=
gid_hint=
socket=
ceph=
web=
while (($#)); do
    case "$1" in
        --help|-h)
            cat <<EOF
sudo bash install.sh (--systemd | --docker) [--check-only]
    [--binary PATH | --image LOCAL_IMAGE] [--user NAME]
    [--uid UID --gid GID]
    [--runtime auto|host|docker|podman] [--container NAME] [--socket PATH]
    [--ceph-config PATH] [--web-config PATH]
--systemd installs or upgrades the host binary, preserving existing units.
--docker runs a local Docker image
($name:local or $name:local-ceph). Both detect native or Kolla libvirt.
--runtime selects where libvirt runs. --check-only also works with --ceph-config.
Restrict :9000 first. --check-only never creates host accounts or services.
EOF
            exit 0 ;;
        --check-only) check=yes; shift; continue ;;
        --systemd|--docker)
            [[ -z $mode ]] || die "Choose one deployment mode"
            mode=${1#--}; shift; continue ;;
    esac
    [[ -n ${2:-} ]] || die "Missing value for $1"
    case "$1" in
        --binary) binary=$2 ;;
        --image) image=$2 ;;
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
[[ -n $mode ]] || die "Choose --systemd or --docker"
if [[ $mode == docker ]]; then
    [[ $binary == "./$name" ]] || die "--binary is for systemd"
    [[ -z $image || $image != -* ]] || die "Invalid image name"
else
    [[ -z $image ]] || die "--image requires --docker"
fi
[[ $account =~ ^[a-z_][a-z0-9_-]*$ ]] || die "Invalid account"
[[ $container =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || die "Invalid container"
valid_id() { [[ $1 =~ ^[1-9][0-9]{0,9}$ ]] && (( $1 < 4294967295 )); }
if [[ -n $uid_hint || -n $gid_hint ]]; then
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
if [[ $daemon != host && -z $uid_hint ]]; then
    uid_hint=$("$daemon" exec "$container" id -u prometheus) || die "Cannot find prometheus UID in $container"
    gid_hint=$("$daemon" exec "$container" id -g prometheus) || die "Cannot find prometheus GID in $container"
    valid_id "$uid_hint" && valid_id "$gid_hint" || die "Invalid prometheus UID or GID in $container"
    echo "$container prometheus UID:GID $uid_hint:$gid_hint"
    if owner=$(getent passwd "$uid_hint"); then echo "Host UID $uid_hint belongs to ${owner%%:*}"; fi
    if group=$(getent group "$gid_hint"); then echo "Host GID $gid_hint belongs to ${group%%:*}"; fi
fi
if [[ $mode != docker && ! -f $binary ]]; then die "Build $binary first"; fi
unit=/etc/systemd/system/$name.service
dest=/opt/$name/$name
existing=no
active=no
port=9000
address=127.0.0.1
metrics=/metrics
property() { systemctl show "$name.service" -p "$1" --value; }

# Read the effective command, including drop-ins. Never evaluate unit text as shell.
load_service() {
    local command line flag listen=:9000 saved_ceph= saved_web= saved_socket= service_user group
    command=$(property ExecStart)
    [[ $command == "{ path=$dest ; argv[]=$dest "* ]] ||
        die "Existing ExecStart must run $dest directly. Inspect systemctl cat $name"
    line=${command#*"argv[]="}
    line=${line%%" ; "*}
    read -r -a args <<< "$line"
    args=("${args[@]:1}")
    for flag in "${args[@]}"; do
        [[ $flag =~ ^--[a-zA-Z0-9._-]+(=[a-zA-Z0-9._/:,+-]+)?$ ]] ||
            die "Complex ExecStart. Upgrade manually to preserve service arguments."
        case "$flag" in
            --libvirt.uri=*) saved_socket=${flag#*=} ;;
            --ceph.config.file=*) saved_ceph=${flag#*=} ;;
            --web.config.file=*) saved_web=${flag#*=} ;;
            --web.listen-address=*) listen=${flag#*=} ;;
            --web.telemetry-path=*) metrics=${flag#*=} ;;
        esac
    done
    [[ -z $ceph || $ceph == "$saved_ceph" ]] || die "--ceph-config differs from ExecStart. Update the unit first or omit this option to keep current settings."
    [[ -z $web || $web == "$saved_web" ]] || die "--web-config differs from ExecStart. Update the unit first or omit this option."
    web=$saved_web
    saved_socket=${saved_socket:-/var/run/libvirt/libvirt-sock-ro}
    [[ -z $socket || $socket -ef $saved_socket ]] || die "--socket differs from ExecStart"
    socket=$saved_socket
    [[ $listen =~ ^([a-zA-Z0-9.-]*):([0-9]+)$ ]] || die "Cannot verify listener $listen automatically"
    port=${BASH_REMATCH[2]}
    if [[ -n ${BASH_REMATCH[1]} && ${BASH_REMATCH[1]} != 0.0.0.0 ]]; then address=${BASH_REMATCH[1]}; fi
    service_user=$(property User)
    [[ $service_user == "$account" ]] || die "Existing unit User=$service_user differs from $account. Verify --user."
    group=$(property Group)
    [[ -z $group || $group == "$(id -gn "$account")" || $group == "$(id -g "$account")" ]] ||
        die "Unit Group=$group differs from the primary group of $account"
    if systemctl is-active --quiet "$name"; then active=yes; fi
    echo "Preserving existing unit and checking its configured arguments."
}

if [[ $mode == systemd ]]; then
    state=$(property LoadState) || die "Cannot query systemd"
    case "$state" in
        loaded)
            [[ $(property NeedDaemonReload) != yes ]] || die "Unit changed on disk. Review it and run systemctl daemon-reload first."
            existing=yes
            load_service ;;
        not-found)
            [[ ! -e $unit && ! -L $unit && -z $(property DropInPaths) ]] ||
                die "Unloaded unit or overrides detected. Check systemctl daemon-reload." ;;
        *) die "Cannot upgrade service in state $state" ;;
    esac
fi
if [[ -z $socket ]]; then
    for path in /run/libvirt/{libvirt,virtqemud}-sock-ro /var/run/libvirt/libvirt-sock-ro; do
        if [[ -S $path ]]; then socket=$path; break; fi
    done
fi
[[ -S $socket && $socket == *-sock-ro ]] || die "Specify a read-only libvirt socket with --socket"
echo "Libvirt detected: $daemon, socket $socket"
if [[ $existing == no ]]; then
    args=(--web.listen-address=:9000 "--libvirt.uri=$socket")
    if [[ -n $ceph ]]; then args+=(--collector.ceph-rbd "--ceph.config.file=$ceph"); fi
    if [[ -n $web ]]; then args+=("--web.config.file=$web"); fi
fi
if [[ $mode == docker ]]; then
    if [[ -z $image ]]; then
        image=$name:local
        if [[ -n $ceph ]]; then image+=-ceph; fi
    fi
    # Pin the local image so the checked and deployed bytes are identical.
    image_id=$(docker image inspect --format '{{.Id}}' "$image") || die "Build or pull $image first"
    [[ $image_id == sha256:* ]] || die "Cannot resolve local image $image"
    # Mount the directory. A bind-mounted socket file keeps pointing at the old
    # socket after libvirt restarts and recreates it.
    socket_dir=${socket%/*}
    case "$socket_dir" in
        ""|/run|/var/run) die "Mounting $socket_dir would expose unrelated sockets. Put the libvirt socket in its own directory." ;;
    esac
    mounts=(--mount "type=bind,src=$socket_dir,dst=$socket_dir,readonly")
    if [[ -n $ceph || -n $web ]]; then
        for path in "$ceph" "$web"; do
            [[ -n $path ]] || continue
            [[ -f $path && $(realpath "$path") == /etc/libvirt-exporter/* ]] ||
                die "Docker config files must exist under /etc/libvirt-exporter"
            [[ $path == /etc/libvirt-exporter/* && $path != */../* ]] || die "Invalid container path"
        done
        mounts+=(--mount type=bind,src=/etc/libvirt-exporter,dst=/etc/libvirt-exporter,readonly)
    fi
    if [[ $check == no ]] && docker container inspect "$name" >/dev/null 2>&1; then
        die "Container $name already exists. Use --check-only and upgrade manually."
    fi
fi
if [[ $check == no ]]; then
    if [[ $active == no ]]; then
        listeners=$(ss -H -ltn "sport = :$port")
        [[ -z $listeners ]] || die "Port $port already in use"
    fi
    if [[ -z $web ]]; then command -v curl >/dev/null || die "Install curl"; fi
fi
if [[ $mode == docker && -n $uid_hint ]]; then
    uid=$uid_hint
    gid=$gid_hint
else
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
fi

verify_listener() {
    local pid=$1
    [[ $pid =~ ^[1-9][0-9]*$ ]] || return 1
    ss -H -ltnp "sport = :$port" | grep -F "pid=$pid," >/dev/null || return 1
    if [[ -n $web ]]; then
        echo "Listener ready. Verify /metrics with your configured credentials."
        return 0
    fi
    curl -fsS --max-time 35 --noproxy '*' "http://$address:$port$metrics" |
        grep -x 'libvirt_exporter_scrape_success 1' >/dev/null || return 2
}

if [[ $mode == docker ]]; then
    options=(--network host --read-only --cap-drop ALL --security-opt no-new-privileges
        --user "$uid:$gid" "${mounts[@]}")
    docker run --rm "${options[@]}" "$image_id" --check-config "${args[@]}"
    if [[ $check == yes ]]; then exit 0; fi
    options+=(--env "LIBVIRT_HEALTH_SOCKET=$socket")
    if [[ -n $web ]]; then options+=(--env LIBVIRT_HEALTH_MODE=tcp); fi
    cid=$(docker run -d --name "$name" "${options[@]}" "$image_id" "${args[@]}")
    for attempt in {1..10}; do
        pid=$(docker inspect --format '{{.State.Pid}}' "$cid") || break
        if verify_listener "$pid"; then
            docker update --restart unless-stopped "$cid" || break
            exit 0
        elif [[ $? == 2 ]]; then
            break
        fi
        sleep 1
    done
    docker stop "$cid"
    die "Startup or scrape failed. Container retained for docker logs $cid"
fi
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
wait_for_service() {
    local pid attempt
    for attempt in {1..10}; do
        if systemctl is-active --quiet "$name"; then
            pid=$(property MainPID) || return 1
            if verify_listener "$pid"; then
                return 0
            elif [[ $? == 2 ]]; then
                return 1
            fi
        fi
        sleep 1
    done
    return 1
}

dir=${dest%/*}
if [[ ! -e $dir ]]; then mkdir -m 0755 "$dir"; fi
[[ -d $dir && ! -L $dir && $(stat -c %u "$dir") == "$EUID" && ! -L $dest ]] ||
    die "Expected a trusted installation directory and a non-symlink binary at $dest"
permissions=$(stat -c %a "$dir")
(( (8#$permissions & 022) == 0 )) || die "Unsafe write permissions on $dir"
exec 9< "$dir"
flock -n 9 || die "An installation is already running"
[[ ! -e $dest || -f $dest ]] || die "Expected a regular file at $dest"
[[ $active == no || -f $dest ]] || die "Missing running binary at $dest. Cannot back it up."
backup=
pending=no
created_unit=no
candidate=
finish_install() {
    local status=$?
    trap - EXIT INT TERM
    set +e
    if [[ $pending == yes ]]; then
        echo "Installation failed. Rolling back $dest" >&2
        systemctl stop "$name"
        if [[ -n $backup ]]; then
            if mv -fT "$backup" "$dest"; then
                if [[ $active == yes ]]; then
                    systemctl reset-failed "$name"
                    if systemctl start "$name" && wait_for_service; then
                        echo "Previous binary restored and service verified." >&2
                    else
                        echo "ERROR: Previous binary restored but service verification failed. See journalctl -u $name" >&2
                    fi
                fi
            else
                echo "ERROR: Restore failed. Previous binary retained at $backup" >&2
            fi
        else
            rm -f -- "$dest"
        fi
        status=1
    fi
    if [[ $created_unit == yes && $status != 0 ]]; then
        rm -f -- "$unit"
        systemctl daemon-reload
    fi
    if [[ -n $candidate ]]; then rm -f -- "$candidate"; fi
    rm -f -- "$stage/exporter" "$stage/unit"
    rmdir "$stage"
    exit "$status"
}
trap finish_install EXIT
trap 'exit 1' INT TERM
candidate=$(mktemp "$dir/.exporter.XXXXXXXX")
install -m 0755 "$stage/exporter" "$candidate"
if [[ -f $dest ]]; then
    backup=$(mktemp "$dest.bak.XXXXXXXX")
    cp -p "$dest" "$backup"
    echo "Backup: $backup"
fi
if [[ $existing == no ]]; then
    # Never overwrite a unit that appeared while the checks ran.
    (set -C; umask 022; cat "$stage/unit" > "$unit")
    created_unit=yes
fi
mv -fT "$candidate" "$dest"
pending=yes
if [[ $existing == yes ]]; then
    systemctl restart "$name"
else
    systemctl daemon-reload
    systemctl start "$name"
fi
wait_for_service || die "Startup or scrape failed. See journalctl -u $name"
if [[ $existing == no ]]; then systemctl enable "$name"; fi
pending=no
echo "Verified $name on port $port."

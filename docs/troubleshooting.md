# Troubleshooting and rollback

**English** | [Tiếng Việt](vi/troubleshooting.md)

## Common problems

- **Existing UID or GID will not be changed**. Follow the
  [Kolla account migration and recovery steps](#fix-an-existing-kolla-account)
  for a dedicated systemd account. Docker can use the detected pair directly.

- **Unknown UID or GID**. Compare both values with `docker exec nova_libvirt id prometheus`.
  A valid UID alone can still produce `Failed to find group record for gid`.
- **`access denied by policy`**. The host knows the monitor action but a Polkit rule
  refuses this account. Look for the allowed user name with
  `sudo grep -r org.libvirt.unix.monitor /etc/polkit-1/rules.d`. The host must have
  that user with the UID of the exporter, also when the exporter runs in Docker.
- **Libvirt access denied**. Check socket access and the service identity against
  the libvirt authorization policy. If a container mounts the
  socket file itself, every libvirt restart breaks it with `connection refused`.
  [Recreate it](install-docker.md#b4b-manual-installation) with the `/run/libvirt` directory mount.
- **`scrape_success 0` and a log entry saying libvirt did not answer in time**.
  The QEMU process of the named domain does not answer libvirt. Check it with
  `virsh -r domstats --nowait DOMAIN` and inspect its storage. The exporter
  keeps collecting the other domains. It omits the memory and disk statistics
  that libvirt cannot read from the affected one.
- **No disk usage**. Check the cluster label, pool allowlist, fast-diff,
  monitor matching and keyring permissions. Test the CLI using the same
  account and files as the exporter.
- **Startup fails**. Check for port conflicts, mixed legacy flags and YAML,
  missing `ceph-conf`, empty monitor lists or duplicate endpoints.

### Restore the previous exporter

Use this section for an existing installation after a failed change.
Keep the backup until Prometheus and disk usage have both been verified.
If the access check failed before deployment and no files changed,
leave the existing exporter running.

**Restore edited files first.** On the compute, set `saved` to the
directory printed at [backup time](ceph-rbd.md#before-changing-an-existing-installation).
The example restores one file. Repeat only for files you changed, using
their original absolute paths. Do not restore a retired credential.

```bash
saved=/root/libvirt-exporter-backup.REPLACE_ME
path=/etc/libvirt-exporter/clusters.yml
sudo test -f "$saved$path" && sudo cp -a "$saved$path" "$path"
```

If a new systemd override did not exist before, move only that new file
out of the unit directory. Restore any changed web files and the matching
Prometheus job. For a policy you added on the host, confirm no other
service needs it before moving it out of the Polkit actions directory.
Do not remove a policy that was already present.

#### Systemd rollback

The installer attempts to restore the previous binary if its startup
check fails. It does not undo changes to the unit, credentials or account.
After restoring the original unit and overrides, check the installed
version. If you still need to restore the binary, run the following
with the same `saved` value as above. Skip this block for package installs.

```bash
bin=/opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter
sudo test -f "$saved$bin" &&
  sudo install -m 0755 "$saved$bin" "$bin.restore" &&
  sudo mv "$bin.restore" "$bin"
```

Confirm the copy succeeded before restarting. If the service was previously
running, run `sudo systemctl daemon-reload` followed by
`sudo systemctl restart prometheus-libvirt-exporter`. Leave a previously
stopped service stopped. If you changed account IDs, use the
[account recovery instructions](#fix-an-existing-kolla-account).

#### Docker rollback

For a replacement in **B4b**, inspect `sudo docker ps -a`. Confirm the
backup exists and the name ending in `-failed` is free. If the new
container exists, stop it and keep it for diagnosis.

```bash
sudo docker stop prometheus-libvirt-exporter &&
  sudo docker rename prometheus-libvirt-exporter prometheus-libvirt-exporter-failed
```

Once the original name is free, restore the saved container.

```bash
sudo docker rename prometheus-libvirt-exporter-backup prometheus-libvirt-exporter &&
  sudo docker start prometheus-libvirt-exporter
```

**After either rollback**, check the original URL and Prometheus target.
Repeat [collection verification](rbd-metrics.md#verify-collection) for the collectors
that were enabled before the change.

### Missing libvirt monitor action on Kolla

Run these checks only for `Action org.libvirt.unix.monitor is not registered`.
The **host** may be missing a registration even when the **container**
has the policy file. Check both in one Bash session on the compute.
The first three checks only read settings. The copy in **step 4** changes
the host's access policy for all clients using that Polkit service.

**1. Check whether libvirt uses the host's system D-Bus socket.**
Libvirt asks Polkit for authorization over D-Bus. Check the socket on
both sides before changing Polkit on the host.

```bash
# Identify the socket on the compute host.
stat -Lc '%d:%i' /run/dbus/system_bus_socket

# Identify the socket as seen by libvirt inside the Kolla container.
sudo docker exec nova_libvirt stat -Lc '%d:%i' /run/dbus/system_bus_socket
```

`-L` follows symbolic links. `-c '%d:%i'` prints the filesystem device
number and inode number. Compare the entire pair. For example, if both
commands print `25:1234`, they refer to the same socket. Your numbers
can differ from this example. If either command fails or the pairs
differ, stop and check which system bus the container uses.

**2. Check which libvirt actions the host already knows.**

```bash
# List registered Polkit actions and show only libvirt Unix socket actions.
pkaction | grep '^org\.libvirt\.unix\.'
```

| Result | Next step |
| --- | --- |
| No output and no error from `pkaction` | Neither action is registered. Continue to **step 3**. |
| `org.libvirt.unix.monitor` appears | Monitoring is registered. Skip the copy and check the exporter's identity and authorization rules. |
| Only `org.libvirt.unix.manage` appears | Stop and review the existing management policy before adding a monitor action. |
| `pkaction` reports an error | Stop and resolve the Polkit or D-Bus error first. |

**3. Read the policy supplied by Kolla.**

```bash
# Save the file path for this check and the copy in step 4.
policy=/usr/share/polkit-1/actions/org.libvirt.unix.policy

# Print the policy XML from nova_libvirt for review.
sudo docker exec nova_libvirt cat "$policy"
```

In the **container XML**, find the `<action id="org.libvirt.unix.monitor">`
block. This is the [read-only action](https://libvirt.org/auth.html) the
exporter uses. Also inspect `org.libvirt.unix.manage` if present. Copying
the file installs every action it contains.

| What you see in the container XML | What it means for the host after copying |
| --- | --- |
| No `org.libvirt.unix.monitor` block | Stop. This file cannot register the missing action. |
| `allow_any`, `allow_inactive` and `allow_active` all set to `yes` for `monitor` | By default, every process that can connect to the socket can monitor domains. This includes processes outside a login session. |
| `auth_admin_keep` for `manage` | Full management requires administrator authentication by default. Polkit can remember authorization briefly for the same caller and action. |

For exporter-only access, use a restrictive monitor policy with a rule
for the exporter identity. A rule allowing one user does not restrict
other users when the default already grants access.

**4. Copy the reviewed policy and verify registration.**

Continue only when all three conditions hold.

- The **host and container** share the D-Bus socket from **step 1**.
- The **host** registered neither action in **step 2**.
- The **container file** contains `org.libvirt.unix.monitor` and you accept
  all its defaults on the host, including any management defaults.

The following commands copy the file into the
[host action directory](https://polkit.pages.freedesktop.org/polkit/polkit.8.html)
and ask Polkit to confirm registration.

```bash
# Copy from the container to the same path on the host only if absent.
if sudo test -e "$policy" || sudo test -L "$policy"; then
  echo "Policy path already exists. Review it before making changes."
else
  sudo docker cp "nova_libvirt:$policy" "$policy"
fi

# Ask the host's Polkit service to show the registered monitor action.
pkaction --action-id org.libvirt.unix.monitor --verbose
```

Once the action appears, repeat the exporter access check from
**step 4 of your systemd or Docker installation**. If the
action exists but access is denied, check the caller's identity and
authorization rules. Copying the file again will not resolve a denial.

### Docker check reports rbd info exit status 5

The check tries `rbd info` on at most one eligible disk per cluster.
Exit status 5 alone cannot tell you whether the client can read the
keyring or reach the image. First test the keyring offline. Then test
access to an attached disk. Both commands below hide the raw Ceph output
because malformed keyring errors can include the key itself.

Use the Docker image and UID/GID from **steps 1–2**. For Kolla, list
attached disks and select a `pool/image` belonging to the affected cluster.

```bash
sudo docker exec nova_libvirt virsh -r list
# Replace DOMAIN with a running domain from the previous command.
sudo docker exec nova_libvirt virsh -r domblklist DOMAIN
```

**1. Check the keyring with the exporter image.** Use the real paths from
`clusters.yml`. The `client` variable is the YAML `user` value. The Docker
tag belongs in `image` and the Ceph source belongs in `disk`.
For explicit monitors, replace `mon_args=()` with the matching endpoints,
for example `mon_args=(-m 'v2:192.0.2.11:3300,192.0.2.11:6789')`.

```bash
conf=/etc/libvirt-exporter/ceph/primary.conf
client=libvirt-exporter
keyring=/etc/libvirt-exporter/ceph/primary.client.libvirt-exporter.keyring
disk='volumes/volume-example'
mon_args=()
sudo docker run --rm --network none --read-only \
  --user "${exporter_user:?run step 2 first}" \
  --mount type=bind,src=/etc/libvirt-exporter,dst=/etc/libvirt-exporter,readonly \
  --entrypoint sh "${image:?select the Ceph image first}" -c '
    command -v ceph-authtool >/dev/null || { echo "Missing ceph-authtool"; exit 1; }
    test -r "$1" && test -r "$2" || { echo "Check paths and permissions"; exit 1; }
    ceph-authtool "$2" --list >/dev/null 2>&1
  ' sh "$conf" "$keyring"
echo "Keyring check exit=$?"
```

Exit 0 means this client parsed the file. It does not verify pool access.
If parsing fails, compare the copy with the trusted original using
`sudo cmp -s /path/to/original.keyring "$keyring"` and immediately run
`echo "$?"`. A result of 0 means identical files, 1 means different files
and 2 means a comparison error. If identical files work with one Ceph
client but fail with another, [check the client versions](install-docker.md#b1c-verify-the-image-from-either-source)
and test a compatible image before changing credentials.

**2. Check network access and image permissions.** Use the same variables
and the exporter network settings. This read-only query discards both
the image metadata and raw error text.

```bash
sudo docker run --rm --network host --read-only \
  --cap-drop ALL --security-opt no-new-privileges \
  --user "${exporter_user:?run step 2 first}" \
  --mount type=bind,src=/etc/libvirt-exporter,dst=/etc/libvirt-exporter,readonly \
  --entrypoint rbd "${image:?select the Ceph image first}" \
  --conf "$conf" --id "$client" --keyring "$keyring" \
  "${mon_args[@]}" info "$disk" --format json >/dev/null 2>&1
echo "exit=$?"
```

Exit 0 confirms access to this image only. Retry the image named in the
exporter log if it differs. For a nonzero result, check the client ID,
the selected cluster's monitors and pool access. Use
[the access checks below](#rbd-query-failed-with-info-exit-status-13)
for exit 13. Never paste raw Ceph diagnostics or keyring contents into a ticket.

### RBD query failed with info exit status 13

At startup the exporter checks the config and explicit keyring paths.
File errors include the effective UID and GID. A failed monitor lookup
prevents startup. Other file warnings allow healthy collectors to continue.
Run `--check-only` with the chosen installer mode and Ceph configuration
to check that the keyring contains the configured `[client.ID]` section.

For `ceph-conf`, `rbd info` and `rbd du`, known errors include a short
diagnosis. Raw stderr and keyring contents are excluded. Each cluster
scan logs one example per pool and error, up to five examples, then a
summary of additional failures. The error gauge still counts every
failed attachment. Log fields such as `path`, `uid`, `gid` and `suppressed`
are not Prometheus labels.

The exporter reached the [RBD image metadata request](https://docs.ceph.com/en/latest/man/8/rbd/)
before the usage query. Exit status 13 suggests an access problem. It
does not identify whether local file access, authentication or pool
permissions failed. No restart is required for these checks.

**1. Identify the failing image and the exact client.** Read the cluster
name and `pool/image` from the warning if available. A preflight check
may omit the disk name. In that case [find an active disk](rbd-metrics.md#verify-collection).

**Docker users** can use the [temporary container checks](#docker-check-reports-rbd-info-exit-status-5)
above for exit 13 as well. The following commands are for **systemd**.
Check the active unit for the service user and YAML path.

```bash
sudo systemctl show prometheus-libvirt-exporter -p User -p Group -p ExecStart
```

**2. Run the same read-only query as the service user.** The example
uses the primary cluster from the installation guides with automatic monitor discovery.
Replace the paths, client ID and image with the values for the failing
cluster. Use the ID without the `client.` prefix. If YAML sets
`monitors`, replace `mon_args=()` with the matching list, for example
`mon_args=(-m 'v2:192.0.2.11:3300,192.0.2.11:6789')`.

```bash
svc=libvirt-exporter
conf=/etc/libvirt-exporter/ceph/primary.conf
keyring=/etc/libvirt-exporter/ceph/primary.client.libvirt-exporter.keyring
client=libvirt-exporter
disk=volumes/volume-UUID
mon_args=()

# Inspect permissions along the entire path without reading the secrets.
sudo namei -l "$conf" "$keyring"
sudo -u "$svc" test -r "$conf" && echo 'Config readable' || echo 'STOP: config unreadable'
sudo -u "$svc" test -r "$keyring" && echo 'Keyring readable' || echo 'STOP: keyring unreadable'
```

Continue only when both files are readable. This test hides raw Ceph
errors because they can include key material.

```bash
sudo -u "$svc" rbd --conf "$conf" --id "$client" "${mon_args[@]}" \
  --keyring "$keyring" info "$disk" --format json >/dev/null 2>&1
echo "exit=$?"
```

**3. Follow the first failing check.**

| Result | Next step |
| --- | --- |
| Config or keyring unreadable | Check parent directory traversal, file ownership, group access and any read-only container mounts. Keep the keyring private. |
| Missing key or authentication error | Check the client name, keyring section and selected monitors against the intended Ceph cluster. |
| Access denied on one pool | Ask the Ceph administrator to verify the [read-only RBD capabilities](https://docs.ceph.com/en/latest/rados/operations/user-management/) for that exact pool and client. The YAML pool list only filters collection. |
| Exit 0 | Compare the actual service arguments, identity, mounts and monitor endpoints with the test. Check for a new warning after the next scan. |

A successful `--check-only` may have sampled a different image from
the same cluster. Always retry the image named in the warning.

### Fix an existing Kolla account

**Only for systemd on Kolla when the existing UID or GID differs.**

Both `--check-only` and installation stop at the same identity check.
The installer found the service account by **name**. A previous “No host
user found” only means the **target number** was free. Reinstalling the
binary cannot fix this mismatch.

Use this procedure only for a dedicated local `libvirt-exporter` user
and private group on a compute sharing the container's user namespace.
It changes the host account. Leave `nova_libvirt`, the VMs and the Ceph
client unchanged. For a Docker exporter, skip this procedure entirely.

**1. Inspect the current state before stopping anything.** Run from the
checkout in one Bash session. Substitute Podman if it runs libvirt.

```bash
account=libvirt-exporter
service=prometheus-libvirt-exporter
cfg=/etc/libvirt-exporter
old_uid=$(id -u "$account")
old_gid=$(id -g "$account")
monitor_uid=$(sudo docker exec nova_libvirt id -u prometheus)
monitor_gid=$(sudo docker exec nova_libvirt id -g prometheus)
printf 'Host %s:%s -> Kolla %s:%s\n' "$old_uid" "$old_gid" "$monitor_uid" "$monitor_gid"
getent group "$account"
getent passwd | awk -F: -v g="$old_gid" '$4 == g {print $1}'
systemctl show "$service" -p LoadState -p ActiveState -p User -p Group
if sudo test -d "$cfg"; then sudo find "$cfg" -xdev -printf '%U:%G %m %p\n'; fi
```

Example output starts with `Host 901:902 -> Kolla 42472:42472`. Use
the detected numbers. Stop if the group is shared, another service uses
the account, or the unit uses numeric IDs. Check for files outside
`/etc/libvirt-exporter`, including TLS files, and named ACLs or policies
that reference the old IDs. Handle those separately before proceeding.
If the directory does not exist yet, the migration skips file changes.

**2. Back up permissions and migrate the IDs.** The block below requires
`getfacl` and `setfacl` (Ubuntu package `acl`). It checks both target IDs
before stopping the exporter. Keep the printed backup path. Only files
and directories matching the previous owner or group are updated.

```bash
backup=$(sudo mktemp -d /root/libvirt-exporter-ids.XXXXXXXX)
echo "Recovery directory: $backup"
(
  set -eu
  [[ $backup == /root/libvirt-exporter-ids.???????? ]]
  for number in "$old_uid" "$old_gid" "$monitor_uid" "$monitor_gid"; do
    [[ $number =~ ^[1-9][0-9]*$ ]]
  done
  grep -q "^$account:" /etc/passwd
  grep -q "^$account:[^:]*:$old_gid:$" /etc/group
  test "$(id -gn "$account")" = "$account"
  test "$(getent passwd | awk -F: -v g="$old_gid" '$4 == g {print $1}')" = "$account"
  check_free() {
    if getent "$1" "$2" >/dev/null; then
      echo "STOP: $1 ID $2 already belongs to another identity" >&2
      return 1
    else
      test "$?" -eq 2
    fi
  }
  if [[ $old_uid != "$monitor_uid" ]]; then check_free passwd "$monitor_uid"; fi
  if [[ $old_gid != "$monitor_gid" ]]; then check_free group "$monitor_gid"; fi
  printf '%s %s\n' "$old_uid" "$old_gid" | sudo tee "$backup/ids" >/dev/null
  if sudo test -d "$cfg"; then
    command -v setfacl >/dev/null
    sudo sh -c 'getfacl -R -P -p -n "$1" > "$2/permissions"' sh "$cfg" "$backup"
  fi
  if systemctl is-active --quiet "$service"; then
    sudo touch "$backup/was-active"
  fi
  if [[ $(systemctl show "$service" -p LoadState --value) == loaded ]]; then
    sudo systemctl stop "$service"
  fi
  if pgrep -u "$old_uid" >/dev/null; then echo "STOP: account still in use"; exit 1; fi
  if [[ $old_gid != "$monitor_gid" ]]; then sudo groupmod -g "$monitor_gid" "$account"; fi
  sudo usermod -u "$monitor_uid" -g "$monitor_gid" "$account"
  if sudo test -d "$cfg"; then
    sudo find "$cfg" -xdev ! -type l -uid "$old_uid" -exec chown "$monitor_uid" {} +
    sudo find "$cfg" -xdev ! -type l -gid "$old_gid" -exec chgrp "$monitor_gid" {} +
  fi
  id "$account"
  echo "ID migration complete"
)
```

Continue only after `ID migration complete`. If a check failed before
the service stopped, resolve that error first. If a change failed after
the stop, use the recovery block below.

**3. Verify before continuing.** For an existing unit, run the check
from the directory containing the candidate binary and installer.

```bash
sudo ./install.sh --systemd --check-only
```

If the existing unit already has Ceph enabled and the check passes,
run `sudo ./install.sh --systemd` to finish the upgrade and start the
service. To keep the existing binary instead, run
`sudo systemctl start prometheus-libvirt-exporter`. Confirm the metrics
on the service's configured port. For a new unit or when enabling Ceph
for the first time, return to [**systemd step 3**](install-systemd.md#3-copy-the-ceph-files-and-configure-collection).

**Recovery only.** Automatic binary rollback does not revert account
changes. Use the original recovery directory from this compute, before
the old IDs are reused. If opening a new shell, set `backup` to the
printed absolute path first. Restore only after confirming the original
IDs are free or still belong to the exporter.

```bash
(
  set -eu
  service=prometheus-libvirt-exporter
  account=libvirt-exporter
  read -r uid_before gid_before < <(sudo cat "${backup:?set the recovery directory}/ids")
  if systemctl is-active --quiet "$service"; then sudo systemctl stop "$service"; fi
  if [[ $(getent group "$account" | cut -d: -f3) != "$gid_before" ]]; then
    sudo groupmod -g "$gid_before" "$account"
  fi
  sudo usermod -u "$uid_before" -g "$gid_before" "$account"
  if sudo test -f "$backup/permissions"; then
    sudo setfacl --restore="$backup/permissions"
  fi
  if sudo test -f "$backup/was-active"; then sudo systemctl start "$service"; fi
  id "$account"
)
```

Restoring the old IDs also restores any previous libvirt access problem.
See [groupmod](https://man7.org/linux/man-pages/man8/groupmod.8.html),
[usermod](https://man7.org/linux/man-pages/man8/usermod.8.html) and
[setfacl](https://man7.org/linux/man-pages/man1/setfacl.1.html) for the
effects on file ownership and permission restoration.

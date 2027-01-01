# Xử lý lỗi và quay lại bản cũ

[English](../troubleshooting.md) | **Tiếng Việt**

## Lỗi thường gặp

- **Existing UID or GID will not be changed**. Với tài khoản riêng của systemd, làm theo
  [cách đổi UID/GID và khôi phục](#sửa-tài-khoản-kolla-đang-có). Docker thì dùng thẳng cặp
  số tìm được.

- **Unknown UID or GID**. So cả hai số với `docker exec nova_libvirt id prometheus`. UID đúng
  mà GID sai vẫn báo `Failed to find group record for gid`.
- **`access denied by policy`**. Host đã có action monitor nhưng luật Polkit không cho user này.
  Xem luật cho phép user nào bằng `sudo grep -r org.libvirt.unix.monitor /etc/polkit-1/rules.d`.
  Host phải có user đó với đúng UID của exporter, kể cả khi exporter chạy Docker.
- **Libvirt từ chối quyền**. Kiểm quyền vào socket và so user của service với policy của
  libvirt. Nếu container mount đúng file socket thì mỗi lần libvirt khởi động lại sẽ lỗi
  `connection refused`. [Tạo lại container](install-docker.md#b4b-cài-thủ-công) và mount
  cả thư mục `/run/libvirt`.
- **`scrape_success 0` và log báo libvirt không trả lời kịp**. Tiến trình QEMU của VM ghi trong
  log không trả lời libvirt. Thử bằng `virsh -r domstats --nowait DOMAIN` và kiểm phần lưu trữ
  của VM. Exporter vẫn thu thập các VM khác, chỉ thiếu số liệu RAM và đĩa mà libvirt không đọc
  được của VM đó.
- **Không có dung lượng đĩa**. Kiểm nhãn cụm, danh sách pool, fast-diff, địa chỉ monitor và
  quyền đọc keyring. Thử lệnh Ceph bằng đúng tài khoản và file của exporter.
- **Không khởi động được**. Kiểm trùng cổng, dùng lẫn cờ cũ với YAML, thiếu `ceph-conf`, danh
  sách monitor rỗng hoặc địa chỉ trùng.

### Khôi phục exporter cũ

Dùng mục này khi thay đổi trên một bản đang chạy bị hỏng. Giữ bản sao lưu tới khi cả Prometheus
và dung lượng đĩa đều kiểm xong. Nếu kiểm tra quyền hỏng trước khi triển khai và chưa file nào
đổi thì cứ để exporter cũ chạy.

**Khôi phục file đã sửa trước.** Trên compute, đặt `saved` là thư mục in ra lúc
[sao lưu](ceph-rbd.md#trước-khi-sửa-một-bản-đang-chạy). Ví dụ dưới khôi phục một file.
Chỉ lặp lại với file bạn đã sửa, dùng đúng đường dẫn gốc. Đừng khôi phục key đã thu hồi.

```bash
saved=/root/libvirt-exporter-backup.REPLACE_ME
path=/etc/libvirt-exporter/clusters.yml
sudo test -f "$saved$path" && sudo cp -a "$saved$path" "$path"
```

Nếu override systemd mới trước đó không có, chỉ chuyển file mới đó ra khỏi thư mục unit. Khôi
phục các file web đã đổi và job Prometheus tương ứng. Với policy bạn đã thêm trên host, kiểm
không service nào khác cần rồi mới chuyển khỏi thư mục actions của Polkit. Policy có sẵn từ
trước thì đừng xoá.

#### Quay lại với systemd

Installer tự thử khôi phục binary cũ nếu khởi động hỏng. Nó không hoàn tác thay đổi ở unit, key
hay tài khoản. Khôi phục unit và override xong thì kiểm phiên bản đang cài. Nếu vẫn cần trả lại
binary, chạy lệnh dưới với cùng giá trị `saved`. Cài bằng gói thì bỏ qua.

```bash
bin=/opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter
sudo test -f "$saved$bin" &&
  sudo install -m 0755 "$saved$bin" "$bin.restore" &&
  sudo mv "$bin.restore" "$bin"
```

Chép thành công rồi mới khởi động lại. Nếu trước đó service đang chạy, chạy
`sudo systemctl daemon-reload` rồi `sudo systemctl restart prometheus-libvirt-exporter`. Trước
đó đang dừng thì để nguyên. Đã đổi UID/GID của tài khoản thì theo
[phần khôi phục tài khoản](#sửa-tài-khoản-kolla-đang-có).

#### Quay lại với Docker

Đã thay container ở **B4b** thì xem `sudo docker ps -a`. Kiểm có bản sao lưu và tên kết thúc
bằng `-failed` còn trống. Nếu có container mới, dừng và giữ lại để tìm lỗi.

```bash
sudo docker stop prometheus-libvirt-exporter &&
  sudo docker rename prometheus-libvirt-exporter prometheus-libvirt-exporter-failed
```

Khi tên gốc đã trống, khôi phục container đã lưu.

```bash
sudo docker rename prometheus-libvirt-exporter-backup prometheus-libvirt-exporter &&
  sudo docker start prometheus-libvirt-exporter
```

**Quay lại theo cách nào cũng phải** kiểm URL cũ và target Prometheus. Làm lại
[phần kiểm tra thu thập](rbd-metrics.md#kiểm-tra-thu-thập) cho các phần đã bật trước khi sửa.

### Thiếu action monitor của libvirt trên Kolla

Chỉ làm mục này khi gặp `Action org.libvirt.unix.monitor is not registered`. **Host** có thể
thiếu đăng ký dù **container** đã có file policy. Kiểm cả hai trong một cửa sổ Bash trên compute.
Ba bước đầu chỉ đọc. Lệnh chép ở **bước 4** đổi policy của host cho mọi tiến trình dùng Polkit
đó.

**1. Kiểm libvirt có dùng D-Bus của host không.** Libvirt hỏi quyền Polkit qua D-Bus. Kiểm
socket ở hai phía trước khi đổi Polkit trên host.

```bash
# Identify the socket on the compute host.
stat -Lc '%d:%i' /run/dbus/system_bus_socket

# Identify the socket as seen by libvirt inside the Kolla container.
sudo docker exec nova_libvirt stat -Lc '%d:%i' /run/dbus/system_bus_socket
```

`-L` đi theo symlink. `-c '%d:%i'` in số thiết bị và số inode. So nguyên cả cặp. Ví dụ hai lệnh
đều in `25:1234` là cùng một socket, số của bạn có thể khác. Lệnh nào lỗi hoặc hai cặp khác nhau
thì dừng và xem container đang dùng D-Bus nào.

**2. Xem host đã biết action nào của libvirt.**

```bash
# List registered Polkit actions and show only libvirt Unix socket actions.
pkaction | grep '^org\.libvirt\.unix\.'
```

| Kết quả | Bước tiếp theo |
| --- | --- |
| Không in gì và `pkaction` không báo lỗi | Chưa có action nào. Sang **bước 3**. |
| Có `org.libvirt.unix.monitor` | Đã đăng ký. Không chép nữa, kiểm user của exporter và luật cấp quyền. |
| Chỉ có `org.libvirt.unix.manage` | Dừng và xem lại policy quản lý đang có trước khi thêm monitor. |
| `pkaction` báo lỗi | Dừng, sửa lỗi Polkit hoặc D-Bus trước. |

**3. Đọc policy của Kolla.**

```bash
# Save the file path for this check and the copy in step 4.
policy=/usr/share/polkit-1/actions/org.libvirt.unix.policy

# Print the policy XML from nova_libvirt for review.
sudo docker exec nova_libvirt cat "$policy"
```

Trong **XML của container**, tìm khối `<action id="org.libvirt.unix.monitor">`. Đây là
[action chỉ đọc](https://libvirt.org/auth.html) mà exporter dùng. Xem cả
`org.libvirt.unix.manage` nếu có, vì chép file là cài mọi action trong đó.

| XML trong container | Sau khi chép sang host thì |
| --- | --- |
| Không có khối `org.libvirt.unix.monitor` | Dừng. File này không giúp được. |
| `monitor` có `allow_any`, `allow_inactive` và `allow_active` đều là `yes` | Mặc định mọi tiến trình nối được vào socket đều xem được VM, kể cả tiến trình ngoài phiên đăng nhập. |
| `manage` là `auth_admin_keep` | Quyền quản lý đầy đủ mặc định cần mật khẩu quản trị. Polkit có thể nhớ quyền một lúc ngắn cho cùng tiến trình và action. |

Muốn chỉ exporter được phép thì dùng policy monitor chặt hơn, kèm luật cho user của exporter. Khi
mặc định đã cho phép tất cả, thêm luật cho một user không chặn được user khác.

**4. Chép policy đã xem và kiểm đăng ký.**

Chỉ làm tiếp khi đủ ba điều kiện.

- **Host và container** dùng chung socket D-Bus ở **bước 1**.
- **Host** chưa đăng ký action nào ở **bước 2**.
- **File trong container** có `org.libvirt.unix.monitor` và bạn chấp nhận mọi mặc định của nó trên
  host, kể cả phần quản lý.

Các lệnh dưới chép file vào [thư mục action của host](https://polkit.pages.freedesktop.org/polkit/polkit.8.html)
và hỏi Polkit để xác nhận.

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

Thấy action rồi thì chạy lại kiểm tra quyền của exporter ở **bước 4 của cách cài systemd hoặc
Docker**. Action đã có mà vẫn bị từ chối thì kiểm user của exporter và luật cấp quyền. Chép lại
file không giải quyết được.

### Kiểm tra Docker báo rbd info exit status 5

Bước kiểm tra thử `rbd info` trên tối đa một đĩa của mỗi cụm. Riêng mã 5 chưa cho biết do không
đọc được keyring hay không tới được image. Hãy thử keyring khi không có mạng trước, rồi thử một
đĩa đang gắn. Cả hai lệnh đều giấu thông báo của Ceph, vì lỗi keyring sai định dạng có thể in ra
chính key.

Dùng image Docker và UID/GID ở **bước 1–2**. Với Kolla, liệt kê đĩa đang gắn và chọn một
`pool/image` thuộc cụm bị lỗi.

```bash
sudo docker exec nova_libvirt virsh -r list
# Replace DOMAIN with a running domain from the previous command.
sudo docker exec nova_libvirt virsh -r domblklist DOMAIN
```

**1. Kiểm keyring bằng image của exporter.** Dùng đường dẫn thật trong `clusters.yml`. Biến
`client` là giá trị `user` trong YAML. Tag Docker đặt ở `image`, còn nguồn Ceph đặt ở `disk`. Nếu
khai monitor thì thay `mon_args=()` bằng địa chỉ tương ứng, ví dụ
`mon_args=(-m 'v2:192.0.2.11:3300,192.0.2.11:6789')`.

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

Mã 0 nghĩa là client này đọc được file, chưa nói gì về quyền trên pool. Không đọc được thì so bản
chép với bản gốc tin cậy bằng `sudo cmp -s /path/to/original.keyring "$keyring"` rồi chạy ngay
`echo "$?"`. 0 là giống nhau, 1 là khác nhau, 2 là lỗi khi so. Nếu hai file giống nhau mà client
Ceph này đọc được còn client kia không, [xem phiên bản client](install-docker.md#b1c-kiểm-tra-image)
và thử image phù hợp trước khi đổi key.

**2. Kiểm đường mạng và quyền trên image.** Dùng các biến ở trên và thiết lập mạng của exporter.
Truy vấn chỉ đọc này bỏ cả thông tin image và nguyên văn lỗi.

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

Mã 0 chỉ xác nhận quyền trên image này. Log của exporter ghi image khác thì thử lại image đó. Khác 0
thì kiểm client ID, monitor của cụm và quyền trên pool. Mã 13 thì theo
[phần kiểm quyền bên dưới](#truy-vấn-rbd-hỏng-với-info-exit-status-13). Đừng dán nguyên văn lỗi Ceph
hay nội dung keyring vào ticket.

### Truy vấn RBD hỏng với info exit status 13

Khi khởi động, exporter kiểm đường dẫn file cấu hình và keyring. Lỗi file có ghi UID và GID đang
dùng. Không tra được monitor thì exporter không khởi động. Cảnh báo file khác vẫn cho các phần còn
tốt chạy tiếp. Chạy `--check-only` với đúng cách cài và cấu hình Ceph để kiểm keyring có mục
`[client.ID]` cần dùng.

Với `ceph-conf`, `rbd info` và `rbd du`, lỗi quen thuộc được kèm chẩn đoán ngắn, không in nguyên văn
lỗi hay nội dung keyring. Mỗi lượt quét của một cụm ghi một ví dụ cho mỗi cặp pool và lỗi, tối đa
năm ví dụ, rồi tóm tắt số lỗi còn lại. Số liệu lỗi vẫn đếm đủ mọi đĩa hỏng. Các trường log như
`path`, `uid`, `gid` và `suppressed` không phải nhãn Prometheus.

Exporter đã tới bước [đọc thông tin image](https://docs.ceph.com/en/latest/man/8/rbd/) trước khi hỏi
dung lượng. Mã 13 gợi ý lỗi quyền, nhưng chưa rõ là quyền đọc file, xác thực hay quyền trên pool. Các
bước kiểm dưới không cần khởi động lại gì.

**1. Xác định image lỗi và client đang dùng.** Lấy tên cụm và `pool/image` trong cảnh báo nếu có.
Bước kiểm trước khi cài có thể không ghi tên đĩa, khi đó hãy
[tìm một đĩa đang dùng](rbd-metrics.md#kiểm-tra-thu-thập).

**Dùng Docker** thì làm theo [cách thử bằng container tạm](#kiểm-tra-docker-báo-rbd-info-exit-status-5)
ở trên, mã 13 cũng dùng được. Các lệnh dưới dành cho **systemd**. Xem user và đường dẫn YAML của unit.

```bash
sudo systemctl show prometheus-libvirt-exporter -p User -p Group -p ExecStart
```

**2. Chạy cùng truy vấn bằng user của service.** Ví dụ dùng cụm `primary` trong hướng dẫn cài, monitor
tự tìm. Thay đường dẫn, client ID và image bằng của cụm bị lỗi. ID không có tiền tố `client.`. YAML có
`monitors` thì thay `mon_args=()` bằng danh sách đó, ví dụ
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

Chỉ làm tiếp khi đọc được cả hai file. Lệnh dưới giấu thông báo của Ceph vì có thể chứa key.

```bash
sudo -u "$svc" rbd --conf "$conf" --id "$client" "${mon_args[@]}" \
  --keyring "$keyring" info "$disk" --format json >/dev/null 2>&1
echo "exit=$?"
```

**3. Xử lý theo bước hỏng đầu tiên.**

| Kết quả | Bước tiếp theo |
| --- | --- |
| Không đọc được file cấu hình hoặc keyring | Kiểm quyền đi qua các thư mục cha, chủ sở hữu, nhóm và mount chỉ đọc của container. Giữ keyring riêng tư. |
| Thiếu key hoặc lỗi xác thực | So tên client, mục trong keyring và monitor với đúng cụm Ceph. |
| Bị từ chối ở một pool | Nhờ quản trị Ceph kiểm [quyền RBD chỉ đọc](https://docs.ceph.com/en/latest/rados/operations/user-management/) của client trên đúng pool đó. Danh sách pool trong YAML chỉ để lọc. |
| Mã 0 | So tham số, user, mount và monitor thật của service với lệnh thử. Xem có cảnh báo mới sau lượt quét tiếp theo không. |

`--check-only` đạt có thể vì nó thử image khác của cùng cụm. Luôn thử lại đúng image ghi trong cảnh
báo.

### Sửa tài khoản Kolla đang có

**Chỉ dành cho systemd trên Kolla, khi UID hoặc GID đang có khác với Kolla.**

Cả `--check-only` và lệnh cài đều dừng ở cùng bước này, vì installer tìm thấy tài khoản theo **tên**.
Dòng “No host user found” trước đó chỉ cho biết **số** cần dùng còn trống. Cài lại binary không hết
lỗi này.

Chỉ dùng cách này cho user `libvirt-exporter` riêng, có nhóm riêng, trên compute dùng chung user
namespace với container. Nó đổi tài khoản trên host, không đụng `nova_libvirt`, VM hay client Ceph.
Exporter chạy Docker thì bỏ qua hoàn toàn.

**1. Xem hiện trạng trước khi dừng gì.** Chạy trong thư mục mã nguồn, một cửa sổ Bash. Libvirt chạy
bằng Podman thì thay Docker bằng Podman.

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

Kết quả mẫu bắt đầu bằng `Host 901:902 -> Kolla 42472:42472`. Dùng số máy bạn in ra. Dừng lại nếu nhóm
có người khác, service khác dùng chung tài khoản, hoặc unit ghi user bằng số. Tìm file nằm ngoài
`/etc/libvirt-exporter`, gồm cả file TLS, và các ACL hay policy đang ghi số cũ. Xử lý riêng những chỗ đó
trước. Chưa có thư mục này thì phần đổi quyền file được bỏ qua.

**2. Sao lưu quyền và đổi UID/GID.** Khối lệnh cần `getfacl` và `setfacl` (gói `acl` trên Ubuntu). Nó
kiểm hai số đích còn trống trước khi dừng exporter. Lưu đường dẫn bản sao lưu được in ra. Chỉ file và
thư mục thuộc chủ hoặc nhóm cũ bị đổi.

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

Chỉ làm tiếp khi thấy `ID migration complete`. Hỏng trước lúc dừng service thì sửa lỗi đó. Hỏng sau lúc
dừng thì dùng khối khôi phục bên dưới.

**3. Kiểm tra trước khi làm tiếp.** Đã có unit thì chạy trong thư mục chứa binary mới và installer.

```bash
sudo ./install.sh --systemd --check-only
```

Nếu unit đã bật Ceph và kiểm tra đạt, chạy `sudo ./install.sh --systemd` để nâng cấp và khởi động
service. Muốn giữ binary cũ thì chạy `sudo systemctl start prometheus-libvirt-exporter`. Kiểm số liệu ở
cổng đã cấu hình. Unit mới hoặc lần đầu bật Ceph thì quay lại
[**bước 3 của systemd**](install-systemd.md#3-chép-file-ceph-và-cấu-hình-thu-thập).

**Chỉ để khôi phục.** Installer trả lại binary cũ nhưng không trả lại tài khoản. Dùng đúng thư mục sao lưu
trên compute này, trước khi số cũ bị dùng cho việc khác. Mở shell mới thì đặt `backup` là đường dẫn đầy đủ
đã in ra. Chỉ khôi phục khi số cũ còn trống hoặc vẫn thuộc về exporter.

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

Trả lại số cũ thì lỗi quyền libvirt trước đây cũng quay lại. Xem
[groupmod](https://man7.org/linux/man-pages/man8/groupmod.8.html),
[usermod](https://man7.org/linux/man-pages/man8/usermod.8.html) và
[setfacl](https://man7.org/linux/man-pages/man1/setfacl.1.html) để biết chúng ảnh hưởng chủ sở hữu và quyền
file thế nào.

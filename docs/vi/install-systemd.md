# Cài exporter bằng systemd

[English](../install-systemd.md) | **Tiếng Việt**

Chọn các bước cần làm ở trang [tổng quan](ceph-rbd.md#tổng-quan) trước.

## Cách A (systemd)

Exporter chạy thẳng trên hệ điều hành của compute. Tài khoản và file cấu hình đang
đúng thì giữ nguyên.

### 1. Chuẩn bị compute và binary

Chạy trên compute, ngoài các container của Kolla. Dùng Bash và giữ nguyên một cửa
sổ shell. Chỉ cho máy Prometheus vào cổng TCP 9000. Dừng lại nếu service khác đang
giữ cổng này hoặc không thấy socket.

```bash
sudo ss -H -ltnp 'sport = :9000'
sudo test -S /run/libvirt/libvirt-sock-ro && echo "Socket found" || echo "STOP: check the socket path"
```

`ss` không in gì nghĩa là cổng 9000 còn trống. Exporter cũ cứ để chạy trong lúc
kiểm tra quyền. Một địa chỉ và cổng chỉ một tiến trình nghe được. `test -S` kiểm
đường dẫn đó đúng là socket. Exporter có dùng được socket không thì kiểm ở
**bước 4**.

Trên Ubuntu, cài công cụ Ceph và các tiện ích kiểm tra.

```bash
sudo apt-get update
sudo apt-get install --no-install-recommends ceph-common curl iproute2 util-linux
```

Với **A4a** hoặc **A4b**, đặt binary và `install.sh` cùng phiên bản vào một thư mục.
**A4c** chỉ cần binary. Đã có đủ file thì sang **bước 2**.

#### A1. Build từ mã nguồn nếu chưa có binary

Thay `BRANCH_OR_TAG` bằng bản phát hành hoặc nhánh của bạn. Dùng Linux và Go 1.26
hoặc 1.27, đúng kiến trúc CPU của compute. Đã có mã nguồn thì bỏ qua bước clone.

```bash
git clone -b BRANCH_OR_TAG https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter
```

```bash
CGO_ENABLED=0 go build -trimpath -mod=vendor \
  -ldflags="-s -w -X main.revision=$(git rev-parse --short HEAD)" \
  -o prometheus-libvirt-exporter .
./prometheus-libvirt-exporter --version
```

Kiểm thử tuỳ chọn, cần trình biên dịch C và cgo

```bash
go test -mod=vendor -race ./...
```

Build ở máy khác thì chép binary và `install.sh` cùng phiên bản sang compute rồi
vào thư mục đó.

### 2. Chọn tài khoản chạy service

Chọn **A2a** nếu dùng Kolla, **A2b** nếu libvirt cài thẳng trên host. Giữ nguyên cửa
sổ Bash này cho các bước sau. Các biến chỉ chứa UID và GID, không chứa bí mật Ceph.

#### A2a. Kolla có nova_libvirt

Kolla [mặc định UID:GID `42472:42472`](https://github.com/openstack/kolla/blob/master/kolla/common/users.py#L264-L267)
cho `prometheus` trong `nova_libvirt`. Image tự build có thể dùng số khác, nên hãy
lấy số do lệnh dưới in ra. `install.sh` tự tìm hai số này.

Ví dụ dùng Docker, Nova chạy bằng Podman thì thay bằng Podman. Các ví dụ giả định
dùng chung user namespace. Có ánh xạ thì tự kiểm tra số sau ánh xạ.

```bash
# Read the actual monitoring UID and primary GID. They may differ.
monitor_uid=$(sudo docker exec nova_libvirt id -u prometheus)
monitor_gid=$(sudo docker exec nova_libvirt id -g prometheus)
if [[ $monitor_uid =~ ^[1-9][0-9]*$ && $monitor_gid =~ ^[1-9][0-9]*$ ]]; then
  exporter_user="$monitor_uid:$monitor_gid"
  echo "Kolla prometheus UID:GID = $exporter_user"
  # Look up the numeric IDs on the compute host, outside nova_libvirt.
  getent passwd "$monitor_uid" || echo "No host user found for UID $monitor_uid"
  getent group "$monitor_gid" || echo "No host group found for GID $monitor_gid"
else
  unset monitor_uid monitor_gid exporter_user
  echo "STOP: cannot read the prometheus UID and GID from nova_libvirt"
fi
```

Kết quả mẫu trên compute chưa có user hay nhóm nào mang hai số đó

```text
Kolla prometheus UID:GID = 42472:42472
No host user found for UID 42472
No host group found for GID 42472
```

**Compute mới thì hai dòng “No host” là bình thường.** Dòng đầu cho biết Kolla nhận
ra `prometheus`. Hai dòng sau nghĩa là host chưa có tài khoản mang UID đó và chưa
có nhóm mang GID đó. Nếu lệnh in ra tài khoản hoặc nhóm có sẵn, kiểm tra nó của ai
và nhóm có những ai trước khi cho đọc keyring Ceph. Dừng lại nếu tài khoản hoặc
nhóm không liên quan sẽ được thêm quyền.

**Kolla và exporter chạy systemd** thì kiểm thêm tài khoản và nhóm **theo tên**. Hai
lệnh tra số ở trên không cho biết tên `libvirt-exporter` đã được dùng với số khác
hay chưa.

```sh
# Compare the host UID and primary GID with the Kolla pair printed above.
if getent passwd libvirt-exporter >/dev/null; then
  id libvirt-exporter
else
  echo "Host user name libvirt-exporter is available"
fi
getent group libvirt-exporter || echo "Host group name libvirt-exporter is available"
```

| Kết quả trên host | Bước tiếp theo |
| --- | --- |
| Hai tên và hai số đều còn trống | Tạo tài khoản và nhóm bên dưới trước khi kiểm tra. |
| Tài khoản có sẵn, UID và GID chính giống Kolla | Dùng lại, không cần tạo. |
| Tài khoản có số khác, ví dụ `901:902` trong khi Kolla là `42472:42472` | Không tạo. Làm theo [Sửa tài khoản Kolla đang có](troubleshooting.md#sửa-tài-khoản-kolla-đang-có). |
| Chỉ có tên nhóm, hoặc một trong hai số thuộc về tài khoản khác | Giải quyết xung đột trước khi tạo. Đừng đổi số hay sửa nhóm không liên quan. |

Chỉ chạy các lệnh này **khi gặp dòng đầu tiên**. `useradd` sẽ cảnh báo UID lớn hơn
`SYS_UID_MAX`. Với UID của Kolla thì đây là bình thường.

```sh
sudo groupadd --system --gid "${monitor_gid:?read the Kolla IDs first}" libvirt-exporter &&
  sudo useradd --system --uid "$monitor_uid" --gid "$monitor_gid" \
    --no-create-home --shell /usr/sbin/nologin libvirt-exporter
```

#### A2b. Libvirt cài thẳng trên host

Dùng Kolla thì bỏ qua mục này. Dùng một tài khoản trên host có quyền chỉ đọc
libvirt.

```sh
id libvirt-exporter >/dev/null 2>&1 || sudo useradd --system --user-group --no-create-home \
  --shell /usr/sbin/nologin libvirt-exporter
if monitor_uid=$(id -u libvirt-exporter) && monitor_gid=$(id -g libvirt-exporter); then
  exporter_user="$monitor_uid:$monitor_gid"
  echo "Exporter UID:GID = $exporter_user"
else
  unset monitor_uid monitor_gid exporter_user
  echo "STOP: the libvirt-exporter account does not exist"
fi
```

Tài khoản phải được phép theo dõi chỉ đọc (`org.libvirt.unix.monitor` nếu dùng
Polkit). User Linux và client ID của Ceph là hai thứ riêng.

### 3. Chép file Ceph và cấu hình thu thập

Nếu tài khoản service đã đọc được `clusters.yml`, file cấu hình và keyring đang
dùng tốt thì giữ nguyên và sang **bước 4**.

Dùng một client Ceph riêng, chỉ đọc. Ví dụ dùng pool `volumes` và `vms`. Thay bằng
pool thật của bạn. Đã có client thì bỏ qua phần tạo bên dưới.

#### A3a. Tạo client chỉ đọc nếu chưa có, trên máy quản trị Ceph

Dùng tài khoản có quyền tạo client trên cụm lưu trữ. So FSID để chắc đúng cụm.
Thay `volumes` và `vms` bằng pool thật, ở **cả** phần quyền và file YAML. Mỗi cụm
chạy một lần. [Profile RBD chỉ đọc](https://docs.ceph.com/en/squid/rados/operations/user-management/)
đọc được cả nội dung image, nên chỉ cấp cho các pool cần thiết.

```sh
ceph fsid
umask 077
ceph auth get-or-create client.libvirt-exporter \
  mon 'allow r' \
  osd 'profile rbd-read-only pool=volumes, profile rbd-read-only pool=vms' \
  -o primary.client.libvirt-exporter.keyring
```

Nếu Ceph báo `EACCES`, nhờ quản trị cụm tạo client này. Đừng chép key admin sang
compute và đừng dùng lại key của Cinder. Chuyển keyring và file cấu hình Ceph tới
từng compute bằng kênh giữ bí mật của bạn. Đừng để key lọt vào Git hay màn hình.

#### A3b. Chép file cấu hình và keyring vào compute

Quay lại **compute**. Đặt file cấu hình và keyring vào một thư mục riêng, ví dụ
`/root/ceph-input`, và giữ nguyên bản gốc. Ví dụ dùng `primary.conf` và
`primary.client.libvirt-exporter.keyring`. Thay tên file nguồn bằng tên của bạn.
Đường dẫn đích phải khớp với YAML bên dưới.

- `src` là thư mục chép **từ**. `cfg` là nơi exporter đọc file.
- `install -d` tạo thư mục. `install` không có `-d` thì chép file. Các lệnh này có
  thể đè file đang có, nên [sao lưu trước](ceph-rbd.md#trước-khi-sửa-một-bản-đang-chạy).
- `-o root` đặt chủ sở hữu. `-g "$monitor_gid"` cho nhóm ở **bước 2** quyền truy
  cập. `-m 0750` cho nhóm vào và xem thư mục. `-m 0640` cho nhóm đọc file. Chỉ root
  sửa được.

```bash
src=/root/ceph-input
cfg=/etc/libvirt-exporter
sudo install -d -o root -g "${monitor_gid:?resolve the monitoring GID first}" -m 0750 "$cfg" "$cfg/ceph"
sudo install -o root -g "$monitor_gid" -m 0640 "$src/primary.conf" "$cfg/ceph/primary.conf"
sudo install -o root -g "$monitor_gid" -m 0640 "$src/primary.client.libvirt-exporter.keyring" "$cfg/ceph/primary.client.libvirt-exporter.keyring"
```

User của systemd phải đọc được cả hai file. Chọn **A3c** cho một cụm hoặc **A3d** cho
hai cụm. Chỉ chạy một khối YAML rồi sang **bước 4**, vì khối nào cũng ghi đè
`$cfg/clusters.yml`.

**Điền YAML thế nào**

| Trường | Giá trị |
| --- | --- |
| `name` | Nhãn tự đặt, không trùng nhau, ví dụ `primary`. Hiện ở nhãn `ceph_cluster`. Mọi compute nên đặt giống nhau. Không cần trùng tên file cấu hình. |
| `conf` | Đường dẫn file cấu hình Ceph, theo góc nhìn của exporter. |
| `user` | Client ID của Ceph. Keyring có mục `[client.libvirt-exporter]` thì điền `libvirt-exporter`. Không liên quan user Linux. |
| `keyring` | Đường dẫn file keyring tương ứng. Đừng ghi key vào YAML. |
| `pools` | Các pool cần theo dõi. Danh sách rỗng là mọi pool đọc được. Danh sách này không cấp quyền trên Ceph. |
| `monitors` | Tuỳ chọn, danh sách địa chỉ và cổng monitor. Bỏ trống thì đọc `mon_host` từ `conf`. Xem [cách ghép cụm](rbd-metrics.md#ghép-đĩa-với-cụm-thế-nào). |
| `refresh_interval` | Khoảng cách tối thiểu giữa hai lần bắt đầu quét cụm này. Mặc định `10m`. |
| `timeout` | Thời gian tối đa cho mỗi lệnh Ceph. Mặc định `20s`. |

#### A3c. Một cụm

```bash
sudo install -o root -g "$monitor_gid" -m 0640 /dev/null "$cfg/clusters.yml" &&
sudo tee "$cfg/clusters.yml" >/dev/null <<'YAML'
clusters:
  - name: primary
    conf: /etc/libvirt-exporter/ceph/primary.conf
    user: libvirt-exporter
    keyring: /etc/libvirt-exporter/ceph/primary.client.libvirt-exporter.keyring
    pools: [volumes, vms]
    refresh_interval: 10m
    timeout: 20s
YAML
```

**Sang bước 4.** Đã dùng **A3c** thì bỏ qua **A3d**.

#### A3d. Hai cụm

Giữ các file của cụm đầu ở **A3b**. Đặt file cấu hình và keyring của cụm thứ hai
trong `$src` với hai tên `secondary` bên dưới. Kiểm tên pool của từng cụm.
Exporter chọn cụm theo địa chỉ monitor ghi trong đĩa của VM, nên hai cụm phải có
địa chỉ monitor khác nhau.

```bash
sudo install -o root -g "$monitor_gid" -m 0640 "$src/secondary.conf" "$cfg/ceph/secondary.conf"
sudo install -o root -g "$monitor_gid" -m 0640 "$src/secondary.client.libvirt-exporter.keyring" "$cfg/ceph/secondary.client.libvirt-exporter.keyring"
sudo install -o root -g "$monitor_gid" -m 0640 /dev/null "$cfg/clusters.yml" &&
sudo tee "$cfg/clusters.yml" >/dev/null <<'YAML'
clusters:
  - name: primary
    conf: /etc/libvirt-exporter/ceph/primary.conf
    user: libvirt-exporter
    keyring: /etc/libvirt-exporter/ceph/primary.client.libvirt-exporter.keyring
    pools: [volumes, vms]
    refresh_interval: 10m
    timeout: 20s

  - name: secondary
    conf: /etc/libvirt-exporter/ceph/secondary.conf
    user: libvirt-exporter
    keyring: /etc/libvirt-exporter/ceph/secondary.client.libvirt-exporter.keyring
    pools: [volumes, vms]
    refresh_interval: 10m
    timeout: 20s
YAML
```

### 4. Khởi động service trên host

Chọn **A4a** cho unit mới, **A4b** để thêm Ceph vào unit đang có, hoặc **A4c** để cài
thủ công. Xong thì sang **bước 5**.

Luôn chạy bước kiểm tra trước và chỉ làm tiếp khi đạt. Installer thử libvirt và
chạy `rbd info` trên tối đa một đĩa của mỗi cụm. Nếu có cảnh báo chưa kiểm được
quyền đọc image thì phải xem số liệu thật sau khi chạy. Dùng TLS hoặc mật khẩu thì
theo [hướng dẫn web](web-config.md#phía-exporter): installer nhận
`--web-config /etc/libvirt-exporter/web.yml`, còn exporter nhận
`--web.config.file=/etc/libvirt-exporter/web.yml`. Service đang có thì giữ cờ web
trong unit. Khi bật cấu hình web, installer chỉ kiểm tra cổng, còn mật khẩu thì
kiểm ở **bước 5**.

#### A4a. Unit mới bằng install.sh

```bash
sudo ./install.sh --systemd --check-only --ceph-config /etc/libvirt-exporter/clusters.yml
```

**Kiểm tra thất bại** thì sửa lỗi được báo và chạy lại trước khi làm tiếp.

- `Action org.libvirt.unix.monitor is not registered` — [kiểm tra policy trên host Kolla](troubleshooting.md#thiếu-action-monitor-của-libvirt-trên-kolla).
- `access denied by policy` — [kiểm tra user được policy cho phép](troubleshooting.md#lỗi-thường-gặp).
- `UID` hoặc `GID ... will not be changed` — [kiểm tra tài khoản đang có](troubleshooting.md#sửa-tài-khoản-kolla-đang-có).
- `exit status 13` — [kiểm tra keyring và quyền trên pool](troubleshooting.md#truy-vấn-rbd-hỏng-với-info-exit-status-13).

Kiểm tra đạt thì cài binary và bật unit mới.

```bash
sudo ./install.sh --systemd --ceph-config /etc/libvirt-exporter/clusters.yml
```

Installer sao lưu binary cũ nếu có và tạo unit còn thiếu. Nó kiểm cổng đang nghe và
thử lấy số liệu qua HTTP trước khi bật service.

**A4a thành công thì sang bước 5.**

#### A4b. Bật Ceph cho unit đang có

[Sao lưu unit và các override](ceph-rbd.md#trước-khi-sửa-một-bản-đang-chạy)
trước khi sửa. Cách này dành cho unit chạy thẳng binary trong
`/opt/prometheus-libvirt-exporter`.

```bash
sudo systemctl cat prometheus-libvirt-exporter
sudo systemctl edit prometheus-libvirt-exporter
```

Trong trình soạn thảo, viết phía trên dòng `### Edits below this comment will be discarded`,
vì systemd bỏ mọi thứ bên dưới dòng đó. Đặt `ExecStart=` rỗng rồi chép nguyên lệnh hiện tại vào sau
`ExecStart=` thứ hai. Giữ các tuỳ chọn web, socket và tuỳ chọn khác. Thêm hai cờ
Ceph như ví dụ vào cuối. Chuyển sang YAML thì bỏ các cờ một cụm kiểu cũ.

```ini
[Service]
ExecStart=
ExecStart=/opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter --web.listen-address=:9000 --libvirt.uri=/run/libvirt/libvirt-sock-ro --collector.ceph-rbd --ceph.config.file=/etc/libvirt-exporter/clusters.yml
```

```bash
sudo systemctl daemon-reload
sudo ./install.sh --systemd --check-only --ceph-config /etc/libvirt-exporter/clusters.yml
```

**Kiểm tra thất bại** thì sửa lỗi được báo và chạy lại trước khi làm tiếp.

- `Action org.libvirt.unix.monitor is not registered` — [kiểm tra policy trên host Kolla](troubleshooting.md#thiếu-action-monitor-của-libvirt-trên-kolla).
- `access denied by policy` — [kiểm tra user được policy cho phép](troubleshooting.md#lỗi-thường-gặp).
- `UID` hoặc `GID ... will not be changed` — [kiểm tra tài khoản đang có](troubleshooting.md#sửa-tài-khoản-kolla-đang-có).
- `exit status 13` — [kiểm tra keyring và quyền trên pool](troubleshooting.md#truy-vấn-rbd-hỏng-với-info-exit-status-13).

Kiểm tra đạt thì cài binary và khởi động lại.

```bash
sudo ./install.sh --systemd --ceph-config /etc/libvirt-exporter/clusters.yml
```

Khi installer trả lại binary cũ, nó không hoàn tác override bạn đã sửa. Cần thì tự
khôi phục thiết lập cũ của service.

**A4b thành công thì sang bước 5.**

#### A4c. Cài thủ công unit mới

Chép binary vào thư mục của service để tài khoản chạy được, kể cả khi mã nguồn nằm
trong /root. Kiểm tra thất bại thì dừng.

```bash
sudo install -d -m 0755 /opt/prometheus-libvirt-exporter
sudo install -m 0755 prometheus-libvirt-exporter \
  /opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter
sudo -u libvirt-exporter /opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter --check-config \
  --libvirt.uri=/run/libvirt/libvirt-sock-ro --collector.ceph-rbd \
  --ceph.config.file=/etc/libvirt-exporter/clusters.yml
```

**Kiểm tra thất bại** thì sửa lỗi được báo và chạy lại trước khi làm tiếp.

- `Action org.libvirt.unix.monitor is not registered` — [kiểm tra policy trên host Kolla](troubleshooting.md#thiếu-action-monitor-của-libvirt-trên-kolla).
- `access denied by policy` — [kiểm tra user được policy cho phép](troubleshooting.md#lỗi-thường-gặp).
- `exit status 13` — [kiểm tra keyring và quyền trên pool](troubleshooting.md#truy-vấn-rbd-hỏng-với-info-exit-status-13).

Tạo `/etc/systemd/system/prometheus-libvirt-exporter.service` với nội dung sau.

```ini
[Unit]
Description=Prometheus Libvirt Exporter
Wants=network-online.target
After=network-online.target

[Service]
User=libvirt-exporter
Group=libvirt-exporter
ExecStart=/opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter \
  --web.listen-address=:9000 \
  --libvirt.uri=/run/libvirt/libvirt-sock-ro \
  --collector.ceph-rbd \
  --ceph.config.file=/etc/libvirt-exporter/clusters.yml
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

Chắc chắn cổng 9000 còn trống, rồi khởi động service.

```sh
sudo systemctl daemon-reload
sudo systemctl enable prometheus-libvirt-exporter
sudo systemctl restart prometheus-libvirt-exporter
sudo systemctl is-active prometheus-libvirt-exporter
sudo journalctl -u prometheus-libvirt-exporter -n 20 --no-pager
```

### 5. Kiểm tra systemd và số liệu RBD

Chạy trên compute. Dùng HTTPS có mật khẩu thì thay bằng URL, CA và tài khoản đã
cấu hình. Lần scrape đầu khởi động một lượt quét RBD chạy nền.

```bash
sudo systemctl is-active prometheus-libvirt-exporter
curl --noproxy '*' -fsS http://127.0.0.1:9000/metrics | grep -E '^libvirt_exporter_scrape_success |^libvirt_domain_rbd_(collector_disks|collector_errors|collector_skipped|routing_errors|last_update_timestamp_seconds|used_bytes)'
```

Phần libvirt phải cho `libvirt_exporter_scrape_success 1`. Chạy lại curl tới khi
cụm nào cũng có `last_update_timestamp_seconds`, vì yêu cầu đầu có thể trả về
trước khi quét xong. Dùng YAML thì lỗi ghép cụm phải bằng 0. Với từng cụm, xem số
đĩa, số lỗi, số bỏ qua và tìm một dòng `used_bytes` của VM đang chạy.

Quét xong mà vẫn thiếu số liệu thì kiểm theo từng trường hợp.

- Không có `used_bytes` — [kiểm đĩa đang dùng và image bị bỏ qua](rbd-metrics.md#kiểm-tra-thu-thập).
- `routing_errors` lớn hơn 0 — [so địa chỉ monitor](rbd-metrics.md#ghép-đĩa-với-cụm-thế-nào).
- `collector_errors` lớn hơn 0 — [kiểm các truy vấn hỏng](rbd-metrics.md#libvirt_domain_rbd_collector_errors).

Xem lỗi bằng `sudo journalctl -u prometheus-libvirt-exporter -n 30`.

Kiểm tra đạt hết là cài xong. Cần thêm job scrape mới thì xem
[Prometheus và dashboard](rbd-metrics.md#prometheus-và-dashboard).

## Nâng cấp service systemd đang có

[Lưu các file hiện tại](ceph-rbd.md#trước-khi-sửa-một-bản-đang-chạy) trước
khi nâng cấp. Giữ nguyên tài khoản, keyring, YAML, unit và override.

### 1. Xem unit hiện tại

```bash
sudo systemctl cat prometheus-libvirt-exporter
id libvirt-exporter
```

Unit đã có `--collector.ceph-rbd` thì làm tiếp. Lần đầu thêm Ceph thì dùng cách A.
Kiểm tra `ExecStart` chạy thẳng
`/opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter`. Ghi lại user, cổng
và thiết lập web. Unit chạy qua script bọc, dùng tham số từ biến môi trường hoặc
đường dẫn khác thì nâng cấp theo quy trình riêng của bạn.

### 2. Chuẩn bị binary mới

Dùng mã nguồn của bản cần nâng cấp. Thay `BRANCH_OR_TAG`. Đã có mã nguồn đó thì bỏ
qua bước clone.

```bash
git clone -b BRANCH_OR_TAG https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter
```

Build trên Linux với Go 1.26 hoặc 1.27, đúng kiến trúc CPU của compute. Build ở máy
khác thì chép cả binary và `install.sh` cùng phiên bản sang compute, rồi chạy các
lệnh còn lại trong thư mục đó.

```bash
CGO_ENABLED=0 go build -trimpath -mod=vendor \
  -ldflags="-s -w -X main.revision=$(git rev-parse --short HEAD)" \
  -o prometheus-libvirt-exporter .
./prometheus-libvirt-exporter --version
```

### 3. Kiểm tra và nâng cấp

```bash
# Check the candidate as the service user without restarting.
sudo ./install.sh --systemd --check-only
```

**Kiểm tra thất bại** thì sửa lỗi được báo và chạy lại trước khi làm tiếp.

- `Action org.libvirt.unix.monitor is not registered` — [kiểm tra policy trên host Kolla](troubleshooting.md#thiếu-action-monitor-của-libvirt-trên-kolla).
- `access denied by policy` — [kiểm tra user được policy cho phép](troubleshooting.md#lỗi-thường-gặp).
- `exit status 13` — [kiểm tra keyring và quyền trên pool](troubleshooting.md#truy-vấn-rbd-hỏng-với-info-exit-status-13).

Nếu báo `Existing libvirt-exporter UID 901 will not be changed` hoặc GID không khớp,
làm theo [Sửa tài khoản Kolla đang có](troubleshooting.md#sửa-tài-khoản-kolla-đang-có)
rồi thử lại. Chỉ chạy lại lệnh cài thì không hết lỗi này.

Kiểm tra đạt thì chạy lệnh tiếp theo vào lúc được phép khởi động lại. Không truyền cờ
cấu hình thì installer dùng lại thiết lập Ceph và web đang có. User của service khác
mặc định thì thêm `--user NAME` vào cả hai lệnh.

```bash
sudo ./install.sh --systemd
```

Không cần cờ `--upgrade`. Installer in đường dẫn bản sao lưu, thay binary trong một
thao tác và khởi động lại service. Thiết lập chạy cùng máy được giữ nguyên. Unit đang
dừng sẽ được khởi động nếu thành công. Nếu khởi động hoặc kiểm tra thất bại, installer
trả lại binary cũ và chạy lại nếu trước đó đang chạy. Xem lỗi bằng
`sudo journalctl -u prometheus-libvirt-exporter -n 30`.

Đường dẫn cấu hình truyền vào mà khác với unit thì installer dừng trước khi thay
binary.

### 4. Kiểm tra sau nâng cấp

Địa chỉ, cổng hoặc đường dẫn số liệu ở **bước 1** khác mặc định thì dùng giá trị đó.
Chạy trên compute. Dùng HTTPS có mật khẩu thì thay bằng URL, CA và tài khoản đã
cấu hình. Lần scrape đầu khởi động một lượt quét RBD chạy nền.

```bash
sudo systemctl is-active prometheus-libvirt-exporter
curl --noproxy '*' -fsS http://127.0.0.1:9000/metrics | grep -E '^libvirt_exporter_scrape_success |^libvirt_domain_rbd_(collector_disks|collector_errors|collector_skipped|routing_errors|last_update_timestamp_seconds|used_bytes)'
```

Phần libvirt phải cho `libvirt_exporter_scrape_success 1`. Chạy lại curl tới khi
cụm nào cũng có `last_update_timestamp_seconds`, vì yêu cầu đầu có thể trả về
trước khi quét xong. Dùng YAML thì lỗi ghép cụm phải bằng 0. Với từng cụm, xem số
đĩa, số lỗi, số bỏ qua và tìm một dòng `used_bytes` của VM đang chạy.

Quét xong mà vẫn thiếu số liệu thì kiểm theo từng trường hợp.

- Không có `used_bytes` — [kiểm đĩa đang dùng và image bị bỏ qua](rbd-metrics.md#kiểm-tra-thu-thập).
- `routing_errors` lớn hơn 0 — [so địa chỉ monitor](rbd-metrics.md#ghép-đĩa-với-cụm-thế-nào).
- `collector_errors` lớn hơn 0 — [kiểm các truy vấn hỏng](rbd-metrics.md#libvirt_domain_rbd_collector_errors).

Kiểm tra đạt và target scrape không đổi là nâng cấp xong.

# Cài exporter bằng Docker

[English](../install-docker.md) | **Tiếng Việt**

Chọn các bước cần làm ở trang [tổng quan](ceph-rbd.md#tổng-quan) trước.

## Cách B (Docker)

Chạy các lệnh này trên compute. Docker chạy được exporter kể cả khi libvirt nằm trong
container riêng của Kolla. Hai cách dưới cần cùng key Ceph và cùng quyền vào socket
libvirt chỉ đọc.

| Cách | Cần có | Ai chạy container? |
| --- | --- | --- |
| [Tự động](#b4a-cài-tự-động), cho container mới | Image có Ceph và `install.sh` trên compute | Script kiểm quyền, mount file, chạy Docker và kiểm tra khởi động. |
| [Thủ công](#b4b-cài-thủ-công), cho container mới hoặc đang có | Image có Ceph, không cần installer | Bạn tự chạy Docker với UID/GID và các mount bên dưới. |

**Cả hai cách** đều làm **bước 1–3** để có image, chọn user và chuẩn bị file Ceph. Ở
**bước 4** chỉ chạy cách đã chọn. Cuối cùng làm **bước 5** để kiểm dung lượng đĩa. Host
không cần Go hay gói Ceph.

### 1. Chọn và kiểm tra một image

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

Chọn **B1a** hoặc **B1b** để đặt biến `$image`, rồi kiểm tra image.

#### B1a. Pull từ registry của bạn

Trên compute, thay registry, repository và tag ví dụ bằng image có Ceph của bạn.
Registry riêng thì đăng nhập trước bằng `sudo docker login registry.example.com` với
tên registry của bạn. Nên dùng tag có số phiên bản hoặc digest để lần nào cũng ra đúng
một image.

```sh
image='registry.example.com/monitoring/prometheus-libvirt-exporter-k:VERSION-ceph'
sudo docker pull "$image"
```

Image đã nằm trên compute. Bỏ qua phần build và sang **B1c**. Cài tự động thì lấy
`install.sh` ở **bước 4**. Cài thủ công thì không cần script hay mã nguồn.

#### B1b. Build image có Ceph từ mã nguồn

Đã có mã nguồn thì vào thư mục chứa `docker/Dockerfile` và bỏ qua clone. Lệnh build
chạy được cả khi không có thư mục `.git`. Chưa có thì thay `BRANCH_OR_TAG` rồi chạy.

```bash
git clone -b BRANCH_OR_TAG https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter
```

##### Phiên bản Ceph trong image

Build target `ceph` để có cả exporter và công cụ Ceph. Các thiết lập này chọn
**client bên trong image**, không đổi gói trên compute hay cụm Ceph. Theo dõi nhiều cụm
thì một client phải dùng được với tất cả.

| Tham số build | Chọn gì |
| --- | --- |
| `CEPH_VERSION` | Bỏ trống thì cài `ceph-common` có sẵn trong image nền. Ghi số bản như `20.2.6` thì lấy từ repo của image nền nếu có, không có thì lấy từ `download.ceph.com`. Ghi đầy đủ phiên bản gói thì lấy đúng bản build đó. |
| `CEPH_REPO` | Chỉ định repo APT khác cho `CEPH_VERSION`, ví dụ `https://download.ceph.com/debian-20.2.6` hoặc mirror nội bộ. |
| `BASE_IMAGE` | Mặc định `ubuntu:24.04`. Đổi sang image Ubuntu hoặc Debian khác để có dòng Ceph khác mà không cần `CEPH_VERSION`. |

##### Gói của bản phân phối

Các phiên bản dưới là bản đã thử. Gói có sẵn có thể thay đổi.

| `BASE_IMAGE` | Dòng client | Bản đã thử trên linux/amd64 |
| --- | --- | --- |
| `debian:trixie-slim` | Reef, 18.x | 18.2.7 |
| `ubuntu:24.04` (mặc định) | Squid, 19.x | 19.2.3 |
| `ubuntu:26.04` | Tentacle, 20.x | 20.2.0 |

Ví dụ dùng `--network=host` vì một số host Kolla tắt bridge của Docker.

```sh
image="prometheus-libvirt-exporter:squid"
sudo docker build --network=host -f docker/Dockerfile --target ceph -t "$image" .
```

##### Ceph chính thức

Dùng khi cần đúng một bản của Ceph. Ceph phải có gói cho bản phát hành của image nền,
ở đây là `noble`. Có gói thì lệnh đầu in `200`.

```bash
version=20.2.6
curl -s -o /dev/null -w "%{http_code}\n" "https://download.ceph.com/debian-$version/dists/noble/Release"
image="prometheus-libvirt-exporter:ceph-$version"
sudo docker build --network=host -f docker/Dockerfile --target ceph \
  --build-arg CEPH_VERSION="$version" \
  --build-arg CEPH_REPO="https://download.ceph.com/debian-$version" \
  -t "$image" .
```

Lúc build, khoá ký của repo được kiểm tra. Không có phiên bản đó thì build dừng.
**Sang [B1c](#b1c-kiểm-tra-image).**

##### Build qua proxy

Export các biến proxy rồi thêm ba tham số dưới vào lệnh build nào cũng được.
`--build-arg` không kèm giá trị sẽ lấy biến cùng tên trong shell.

```bash
export http_proxy='http://proxy.example.com:3128'
export https_proxy='http://proxy.example.com:3128'
export no_proxy='localhost,127.0.0.1,::1,registry.example.com'
image="prometheus-libvirt-exporter:squid"
sudo --preserve-env=http_proxy,https_proxy,no_proxy \
  docker build --network=host -f docker/Dockerfile --target ceph \
  --build-arg http_proxy --build-arg https_proxy --build-arg no_proxy \
  -t "$image" .
```

Muốn build, gắn tag và push trong một lệnh thì dùng
[docker/build.sh](../../docker/build.sh). Script tự truyền các biến proxy này.

```bash
REGISTRY=registry.example.com NAMESPACE=monitoring CEPH_VERSION=20.2.6 PUSH=yes docker/build.sh
```

**Pull image nền bị quá giờ?** Docker phải vào được registry trước khi chạy `apt-get`.
[Tham số proxy khi build](https://docs.docker.com/build/building/variables/#proxy-arguments)
chỉ áp dụng cho lệnh bên trong quá trình build. Với builder mặc định, thử trên cùng máy
bằng `sudo docker pull ubuntu:24.04`. Nếu cũng quá giờ thì kiểm
[proxy của Docker daemon](https://docs.docker.com/engine/daemon/proxy/) và đường mạng.
Đừng khởi động lại Docker trên compute Kolla đang chạy chỉ để build image. Hãy build ở
máy khác.

#### B1c. Kiểm tra image

Build ở máy khác thì chuyển image sang compute và đặt `image` thành tag trên máy. Chỉ
cài tự động mới cần mang theo `install.sh` cùng phiên bản.

Trên compute, `$image` là tag hoặc digest ở **B1a** hoặc **B1b**. Các container tạm này
in phiên bản rồi thoát, không nối tới Ceph. Kiểm tra phiên bản exporter và cả hai công
cụ Ceph đều đúng bản cần dùng. Thiếu công cụ nào thì xem lại đã build target `ceph`
hoặc pull đúng image có Ceph chưa.

```bash
sudo docker run --rm --network none "$image" --version
sudo docker run --rm --network none --entrypoint rbd "$image" --version
sudo docker run --rm --network none --entrypoint ceph-conf "$image" --version
```

Ví dụ bản build 20.2.6 phải in `ceph version 20.2.6` cho cả hai công cụ. Exporter có số
phiên bản riêng.

Muốn xem đầy đủ phiên bản gói Debian hoặc Ubuntu thì chạy thêm lệnh này.

```bash
sudo docker run --rm --network none --entrypoint dpkg-query "$image" -W ceph-common
```

Phiên bản đúng thì sang **bước 2**.

### 2. Chọn user cho container

Chọn **B2a** nếu dùng Kolla, **B2b** nếu libvirt cài thẳng trên host. Giữ nguyên cửa sổ
Bash này cho các bước sau. Các biến chỉ chứa UID và GID, không chứa bí mật Ceph.

#### B2a. Kolla có nova_libvirt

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

Khi cài thủ công, `--user "$exporter_user"` trở thành `--user 42472:42472` với số mặc
định. Docker chạy được bằng số kể cả khi `id` trong container không hiện tên. Luật
Polkit trên host mà so theo tên user thì host vẫn phải tra được UID đó. Bị từ chối thì
[kiểm tra policy trên host](troubleshooting.md#thiếu-action-monitor-của-libvirt-trên-kolla).

#### B2b. Libvirt cài thẳng trên host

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

Nếu thay một exporter đã cấu hình Ceph chạy tốt thì giữ các file đó và sang **bước 4**.
Kiểm tra UID/GID vừa tìm được vẫn đọc được chúng.

Dùng một client Ceph riêng, chỉ đọc. Ví dụ dùng pool `volumes` và `vms`. Thay bằng
pool thật của bạn. Đã có client thì bỏ qua phần tạo bên dưới.

#### B3a. Tạo client chỉ đọc nếu chưa có, trên máy quản trị Ceph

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

#### B3b. Chép file cấu hình và keyring vào compute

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

Docker mount `$cfg` chỉ đọc vào `/etc/libvirt-exporter`. Đừng để bí mật khác trong đó.
Chọn **B3c** cho một cụm hoặc **B3d** cho hai cụm. Chỉ chạy một khối YAML rồi sang
**bước 4**, vì khối nào cũng ghi đè `$cfg/clusters.yml`.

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

#### B3c. Một cụm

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

**Sang bước 4.** Đã dùng **B3c** thì bỏ qua **B3d**.

#### B3d. Hai cụm

Giữ các file của cụm đầu ở **B3b**. Đặt file cấu hình và keyring của cụm thứ hai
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

### 4. Chạy hoặc thay container

Chạy **B4a hoặc B4b**, không chạy cả hai. Giữ cửa sổ Bash của **bước 1–3**.

#### B4a. Cài tự động

Dùng cho **container mới**. Chạy `install.sh` trên compute. Script tự tìm UID/GID của
Kolla, kiểm quyền libvirt và Ceph, mount socket và cấu hình rồi chạy container. Bạn vẫn
cần GID để đặt quyền file ở **bước 3**.

**Lấy script.** Đã build image từ mã nguồn thì đứng trong thư mục repo và bỏ qua phần
tải.

Nếu pull image, hãy dùng installer cùng phiên bản với image. Đặt `ref` là tag hoặc
commit đã dùng để build image. Lệnh dưới tải script về thư mục hiện tại. Kiểm tra nó
khớp với image trước khi chạy bằng `sudo`. Không chắc thì dùng
[B4b](#b4b-cài-thủ-công). Các lệnh sau chạy trong cùng thư mục.

```bash
ref=TAG_OR_COMMIT
curl -fsSL "https://raw.githubusercontent.com/nguyenhuukhoi/prometheus-libvirt-exporter/$ref/install.sh" \
  -o install.sh && chmod +x install.sh
```

**Kiểm tra quyền.** Chạy trong thư mục có `install.sh`. Script thử libvirt và chạy
`rbd info` trên tối đa một đĩa của mỗi cụm, không để lại container nào. Thất bại thì
dừng.

Dùng TLS hoặc mật khẩu thì thêm `--web-config /etc/libvirt-exporter/web.yml` vào cả hai
lệnh. Khi đó bước kiểm tra khởi động chỉ xem cổng đang nghe. Dùng mật khẩu đã cấu hình
để kiểm ở **bước 5**.

```bash
sudo ./install.sh --docker --image "${image:?select the Ceph image}" \
  --check-only --ceph-config /etc/libvirt-exporter/clusters.yml
```

**Kiểm tra thất bại** thì sửa lỗi được báo và chạy lại trước khi làm tiếp.

- `Action org.libvirt.unix.monitor is not registered` — [kiểm tra policy trên host Kolla](troubleshooting.md#thiếu-action-monitor-của-libvirt-trên-kolla).
- `access denied by policy` — [kiểm tra user được policy cho phép](troubleshooting.md#lỗi-thường-gặp).
- `rbd info: exit status 5` — [chạy thử truy vấn trong image](troubleshooting.md#kiểm-tra-docker-báo-rbd-info-exit-status-5).
- `exit status 13` — [kiểm tra keyring và quyền trên pool](troubleshooting.md#truy-vấn-rbd-hỏng-với-info-exit-status-13).

**Chạy exporter.** Script kiểm tra lại lần nữa trước khi chạy Docker.

```bash
sudo ./install.sh --docker --image "${image:?select the Ceph image}" \
  --ceph-config /etc/libvirt-exporter/clusters.yml
```

Docker có thể in `IPv4 forwarding is disabled`. Exporter dùng mạng của host nên bỏ qua
được.

Script cần `ss` và `curl` trên host. Sau khi kiểm tra đạt, nó đặt chính sách khởi động
lại là `unless-stopped`. Không truyền tên image thì dùng
`prometheus-libvirt-exporter:local-ceph`.

**Sang bước 5. Bỏ qua B4b.**

#### B4b. Cài thủ công

Dùng cho **container mới hoặc thay container**. Không cần `install.sh`. Các lệnh dùng
`$image` ở **bước 1**, `$exporter_user` ở **bước 2** và file Ceph ở **bước 3**. Dùng
HTTPS thì thêm `--web.config.file=/etc/libvirt-exporter/web.yml` sau `"$image"` ở **cả
hai** lệnh Docker và để chứng chỉ trong thư mục được mount. Khi thay container, giữ
địa chỉ nghe và đường dẫn số liệu riêng nếu có.

| Tuỳ chọn Docker | Để làm gì |
| --- | --- |
| `--rm` | Xoá container kiểm tra khi nó thoát. |
| `--network host` | Dùng mạng của compute để tới Ceph. Exporter cũng mở cổng thẳng trên host. |
| `--user` | Chạy bằng UID và GID đã chọn ở **bước 2**. |
| `--mount ... readonly` | Đưa thư mục socket libvirt và file cấu hình vào container. Phải mount cả thư mục `/run/libvirt`. Chỉ mount file socket thì hỏng khi libvirt khởi động lại. Libvirt vẫn kiểm quyền trên từng socket, kể cả socket đọc-ghi. |
| `--read-only`, `--cap-drop ALL`, `--security-opt no-new-privileges` | Filesystem của container chỉ đọc, bỏ hết capability và không cho tiến trình tăng quyền. |
| `-d`, `--restart unless-stopped` | Chạy nền và tự chạy lại sau khi khởi động máy, trừ khi bạn đã dừng bằng tay. |

**Kiểm tra quyền.** Container tạm này thử libvirt và Ceph rồi thoát, không mở cổng 9000.
Thất bại thì dừng. Chưa có image phù hợp để thử thì kiểm bằng VM đang chạy ở **bước 5**.

```sh
sudo docker run --rm --network host --read-only \
  --cap-drop ALL --security-opt no-new-privileges \
  --user "${exporter_user:?resolve UID and GID first}" \
  --mount type=bind,src=/run/libvirt,dst=/run/libvirt,readonly \
  --mount type=bind,src=/etc/libvirt-exporter,dst=/etc/libvirt-exporter,readonly \
  "$image" --check-config --libvirt.uri=/run/libvirt/libvirt-sock-ro \
  --collector.ceph-rbd --ceph.config.file=/etc/libvirt-exporter/clusters.yml
```

**Kiểm tra thất bại** thì sửa lỗi được báo và chạy lại trước khi làm tiếp.

- `Action org.libvirt.unix.monitor is not registered` — [kiểm tra policy trên host Kolla](troubleshooting.md#thiếu-action-monitor-của-libvirt-trên-kolla).
- `access denied by policy` — [kiểm tra user được policy cho phép](troubleshooting.md#lỗi-thường-gặp).
- `rbd info: exit status 5` — [chạy thử truy vấn trong image](troubleshooting.md#kiểm-tra-docker-báo-rbd-info-exit-status-5).
- `exit status 13` — [kiểm tra keyring và quyền trên pool](troubleshooting.md#truy-vấn-rbd-hỏng-với-info-exit-status-13).

Dùng TLS, Basic Auth, cổng khác hoặc socket khác thì xem
[tuỳ chọn health check](#health-check-của-docker) trước khi chạy container.

**Chỉ khi thay container.** Cài mới thì xuống **Chạy container**.
[Sao lưu file trên host](ceph-rbd.md#trước-khi-sửa-một-bản-đang-chạy) trước khi
sửa. Xem `sudo docker ps -a` trước: container cũ phải tên
`prometheus-libvirt-exporter` và tên bản sao lưu phải còn trống. Các lệnh dưới làm gián
đoạn scrape một lúc ngắn, chỉ chạy khi đã kiểm quyền đạt. Đổi tên hỏng thì khởi động lại
container cũ.

```bash
sudo docker stop prometheus-libvirt-exporter &&
  sudo docker rename prometheus-libvirt-exporter prometheus-libvirt-exporter-backup
```

**Chạy container.** Giữ bản sao lưu tới khi **bước 5** đạt. Khởi động hoặc kiểm tra
thất bại thì [khôi phục container cũ](troubleshooting.md#quay-lại-với-docker).

```sh
sudo docker run -d --name prometheus-libvirt-exporter \
  --restart unless-stopped --network host --read-only \
  --cap-drop ALL --security-opt no-new-privileges \
  --user "${exporter_user:?resolve UID and GID first}" \
  --mount type=bind,src=/run/libvirt,dst=/run/libvirt,readonly \
  --mount type=bind,src=/etc/libvirt-exporter,dst=/etc/libvirt-exporter,readonly \
  "$image" --web.listen-address=:9000 \
  --libvirt.uri=/run/libvirt/libvirt-sock-ro \
  --collector.ceph-rbd \
  --ceph.config.file=/etc/libvirt-exporter/clusters.yml
sudo docker logs --tail 20 prometheus-libvirt-exporter
```

### 5. Kiểm tra Docker và số liệu RBD

#### Health check của Docker

Cả hai image tự chạy `--healthcheck`. Container từ image cũ chưa có thì
[thay container](#b4b-cài-thủ-công) bằng image mới. Khởi động lại container cũ
không thêm được health check.

```sh
sudo docker ps --filter name=prometheus-libvirt-exporter
sudo docker inspect --format '{{if .State.Health}}{{range .State.Health.Log}}{{println .End .ExitCode .Output}}{{end}}{{else}}No health check configured{{end}}' prometheus-libvirt-exporter
```

Lệnh đầu cho trạng thái hiện tại. Lệnh sau cho các lần kiểm gần đây. Mã thoát `0` là
đạt. Không đạt thì đọc thông báo để biết lỗi ở web hay libvirt.

| Trạng thái | Ý nghĩa |
| --- | --- |
| `starting` | Docker đang chờ lần kiểm đạt đầu tiên hoặc đủ số lần hỏng. |
| `healthy` | Web trả lời và libvirt trả hostname của compute. |
| `unhealthy` | Hỏng ba lần liên tiếp sau khi khởi động. Docker vẫn để container chạy. Lần kiểm đạt tiếp theo sẽ về `healthy`. |

Docker kiểm mỗi 30 giây, tối đa 10 giây mỗi lần, và cho 15 giây lúc khởi động. Việc kiểm
chạy bên trong container, nên không cho biết máy Prometheus có vào được compute không.

**Chạy Docker thủ công.** Các lệnh ở trên dùng mặc định. Đổi thiết lập thì thêm tuỳ chọn
tương ứng trước `"$image"` trong `docker run -d`, vì health check chạy tách khỏi exporter.

| Nếu đổi | Thêm tuỳ chọn Docker |
| --- | --- |
| Địa chỉ hoặc cổng web | `--env LIBVIRT_HEALTH_ADDRESS=127.0.0.1:9105`, dùng địa chỉ exporter đang nghe |
| Socket libvirt | `--env LIBVIRT_HEALTH_SOCKET=/run/libvirt/virtqemud-sock-ro`, cùng đường dẫn với `--libvirt.uri` trong container |
| Basic Auth, TLS hoặc mTLS | `--env LIBVIRT_HEALTH_MODE=tcp` |

Mặc định health check cần HTTP 200 và chữ `OK` từ `http://127.0.0.1:9000/-/healthy`. Chế
độ TCP chỉ thử cổng có nhận kết nối không, không kiểm mật khẩu hay chứng chỉ. Cả hai chế
độ đều kiểm libvirt. Installer tự đặt socket và chọn TCP khi có `--web-config`.

#### Kiểm tra thu thập VM và RBD

Health check không gọi `/metrics` và không nối tới Ceph. Docker báo `healthy` thì vẫn
phải kiểm riêng phần thu thập.

Chạy trên compute. Dùng HTTPS có mật khẩu thì thay bằng URL, CA và tài khoản đã
cấu hình. Lần scrape đầu khởi động một lượt quét RBD chạy nền.

```bash
sudo docker logs --tail 20 prometheus-libvirt-exporter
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

Kiểm tra đạt hết là cài xong. Cần thêm job scrape mới thì xem
[Prometheus và dashboard](rbd-metrics.md#prometheus-và-dashboard).

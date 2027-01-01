# Hướng dẫn triển khai prometheus-libvirt-exporter

[English](../deployment-guide.md) | **Tiếng Việt**

Từng bước từ lúc clone repo, build image đến khi có số liệu, kèm giải thích. Đã có sẵn image và key Ceph thì dùng mục "Chạy nhanh" trong [README](../../README.vi.md). Danh sách biến nằm trong [variables.md](variables.md).

| Thành phần | Phiên bản |
|---|---|
| Exporter | 1.3.0 |
| Ceph client trong image | 20.2.6 |
| Image nền | `ubuntu:24.04` |
| Ansible | xem [yêu cầu](../../README.vi.md#yêu-cầu) |

Chưa kiểm thử: nhiều cụm Ceph, Podman, key Ceph dạng aes256k, libvirt cài thẳng trên host.

Các giá trị cần thay theo hệ thống của bạn:

| Trong tài liệu | Thay bằng |
|---|---|
| `<nhánh-hoặc-tag>` | Phiên bản playbook muốn lấy, ví dụ `master` |
| `harbor.example.com` | Địa chỉ registry |
| `monitoring` | Project trên registry, phải tạo sẵn |
| `192.0.2.11` | IP của một compute |
| `volumes`, `vms` | Pool Ceph chứa đĩa VM |

## Bức tranh chung

```
 Máy build (Docker)              Máy chạy Ansible                  Compute
 build.sh ──► image ──► Harbor   libvirt-exporter.sh ──Ansible──► container prometheus_libvirt_exporter_k :9000
                          │      /etc/libvirt-exporter/               ▲
                          │      (ceph.conf + keyring) ── chép ──► /etc/prometheus-libvirt-exporter/
                          └────────────── compute tự pull ────────────┘
```

Exporter hỏi hai nơi: **libvirt** (CPU, RAM, mạng, đĩa của từng VM) và **Ceph** (mỗi volume thật sự chiếm bao nhiêu). Ví dụ một VM được cấp đĩa 1 GiB (`provisioned_bytes` = 1073741824) nhưng mới dùng 108 MiB (`used_bytes` = 113246208). Libvirt không biết con số 108 MiB này, nên exporter cần thêm `ceph.conf` và keyring.

## Bước 1. Build image và đẩy lên Harbor (máy build)

Cần Docker và internet. Project trên registry phải có sẵn.

```bash
git clone -b <nhánh-hoặc-tag> https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter/docker

docker login harbor.example.com
REGISTRY=harbor.example.com NAMESPACE=monitoring CEPH_VERSION=20.2.6 PUSH=yes ./build.sh
```

| Phần | Ý nghĩa |
|---|---|
| `REGISTRY`, `NAMESPACE` | Registry và project nhận image. Bắt buộc phải có |
| `CEPH_VERSION=20.2.6` | Chọn bản Ceph client. Bỏ đi thì lấy bản có sẵn trong Ubuntu 24.04 (19.2.3) |
| `PUSH=yes` | Build xong đẩy luôn. Bỏ đi thì image chỉ nằm trên máy build |
| `./build.sh` | Biên dịch exporter từ bản clone này, cài `ceph-common`, kiểm tra image rồi đặt tag |

**Biến phải đứng trước `./build.sh`.** Viết `./build.sh PUSH=yes` thì biến bị bỏ qua mà không báo lỗi.

Nếu ra internet qua proxy thì xem [Build qua proxy](build-image.md#build-qua-proxy).

Kết quả đúng là dòng cuối:

```
IMAGE=harbor.example.com/monitoring/prometheus-libvirt-exporter-k:1.3.0-ceph20.2.6
```

Đọc tag: exporter `1.3.0`, Ceph client `20.2.6`. Phần sau dấu `:` cuối cùng sẽ dùng ở bước 4.

## Bước 2. Tạo key Ceph chỉ đọc (máy quản trị Ceph, làm một lần)

```bash
umask 077
ceph auth get-or-create client.libvirt-exporter \
  mon 'allow r' \
  osd 'profile rbd-read-only pool=volumes, profile rbd-read-only pool=vms' \
  -o primary.client.libvirt-exporter.keyring
```

Exporter chỉ cần đọc, nên không dùng chung key của Cinder hay Nova vì các key đó có quyền ghi vào volume. `umask 077` để file key chỉ chủ của nó đọc được.

## Bước 3. Đặt ceph.conf và keyring (máy chạy Ansible, làm một lần)

Chép `ceph.conf` và file keyring ở bước 2 sang máy chạy Ansible, rồi:

```bash
sudo install -d -o "$USER" -m 0750 /etc/libvirt-exporter
install -m 0600 ceph.conf /etc/libvirt-exporter/primary.conf
install -m 0600 primary.client.libvirt-exporter.keyring /etc/libvirt-exporter/
ls -l /etc/libvirt-exporter
```

| Phần | Ý nghĩa |
|---|---|
| `install -d -o "$USER" -m 0750` | Tạo thư mục cho tài khoản chạy Ansible, người khác không vào được |
| `install -m 0600` | Chép file và đặt quyền trong một lệnh, chỉ tài khoản đó đọc được. Keyring là mật khẩu vào Ceph |
| `primary` | Tên cụm Ceph do mình đặt, khớp với `name: "primary"` ở bước 4 |

Khi deploy, role chép hai file sang `/etc/prometheus-libvirt-exporter/ceph/` trên từng compute. Chỗ đó do role quản lý, đừng sửa tay vì lần deploy sau sẽ ghi đè.

## Bước 4. Cài collection và khai báo biến (máy chạy Ansible)

```bash
git clone -b <nhánh-hoặc-tag> https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter/deploy/ansible
```

Cài collection `community.docker`, phần Ansible dùng để điều khiển Docker. Chỉ làm một lần, chỉ trên máy chạy Ansible:

```bash
ansible-galaxy collection install -r requirements.yml
ansible-galaxy collection list community.docker    # cần từ 3.6.0
```

Cài Ansible bằng `pip install ansible` (gói đầy đủ) thì đã có sẵn collection này. Cài bằng `ansible-core` thì phải chạy lệnh trên.

Tạo file inventory và file biến từ file mẫu:

```bash
cp inventory.example.ini inventory.ini
cp vars/site.example.yml vars/site.yml
```

Sửa `inventory.ini`: tên và IP các compute, `ansible_user` là tài khoản SSH có quyền root hoặc sudo.

Sửa `vars/site.yml`:

```yaml
libvirt_exporter_registry: "harbor.example.com"
libvirt_exporter_namespace: "monitoring"
libvirt_exporter_tag: "1.3.0-ceph20.2.6"     # tag vừa build ở bước 1

libvirt_exporter_hosts: "compute"            # nhóm máy trong inventory
libvirt_exporter_port: 9000
libvirt_exporter_interface: ""               # ví dụ "bond0": chỉ nghe trên IP của card này
libvirt_exporter_install_polkit_action: true # cài quyền chỉ xem của libvirt nếu compute chưa có

libvirt_exporter_enable_ceph: true
libvirt_exporter_ceph_clusters:
  - name: "primary"
    conf: "/etc/libvirt-exporter/primary.conf"
    user: "libvirt-exporter"                 # tên key, không có chữ "client."
    keyring: "/etc/libvirt-exporter/primary.client.libvirt-exporter.keyring"
    pools: ["volumes", "vms"]                # pool chứa đĩa VM
```

Git bỏ qua `inventory.ini` và `vars/site.yml`, nên `git pull` không đè lên và bạn không lỡ commit nó. Build bản mới thì thường chỉ phải sửa dòng `libvirt_exporter_tag`.

## Bước 5. Deploy (máy chạy Ansible)

```bash
./libvirt-exporter.sh precheck -i inventory.ini -e @vars/site.yml
./libvirt-exporter.sh pull     -i inventory.ini -e @vars/site.yml
./libvirt-exporter.sh deploy   -i inventory.ini -e @vars/site.yml
```

| Phần | Ý nghĩa |
|---|---|
| `-i inventory.ini` | Inventory, tức danh sách máy |
| `-e @vars/site.yml` | Nạp biến từ file. Dấu `@` nghĩa là "đọc file này" |

**`precheck`** chỉ kiểm tra: biến đúng chưa, có file Ceph chưa, cổng có ai giữ không, có quyền đọc libvirt không. Kết quả đúng là `changed=0 failed=0`.

**`pull`** tải image về compute trước, để lúc deploy container chỉ dừng rất ngắn.

**`deploy`** làm lần lượt:

1. Kiểm tra lại biến, cổng và quyền.
2. Ghi cấu hình mới vào một thư mục tạm trên compute, chạy một container tạm để thử vào libvirt và Ceph. **Hỏng ở đây thì dừng, container và cấu hình đang dùng không bị đụng tới.**
3. Thử đạt mới ghi cấu hình thật, gồm `ceph.conf` và keyring.
4. Tạo mới hoặc thay container.
5. Gọi thử cổng của exporter, chờ đến khi có đủ số liệu libvirt và Ceph.

Ở bước 5 thường thấy vài dòng `FAILED - RETRYING ... (29 retries left)`. Đó là đang chờ lần quét Ceph đầu tiên, không phải lỗi. Chỉ cần nhìn bảng cuối:

```
compute01 : ok=36  changed=5  unreachable=0  failed=0
```

| Thấy | Nghĩa là |
|---|---|
| `failed=0`, `unreachable=0` | Thành công |
| `changed` lớn hơn 0 | Có thay đổi. Lần cài đầu thường là 5 |
| `changed=0` | Không có gì mới, container giữ nguyên |

### Deploy khi Ceph đang lỗi

Mặc định, sai key Ceph hoặc không tới được Ceph thì `deploy` dừng trước khi thay container. Muốn vẫn deploy để có ít nhất số liệu libvirt thì đặt biến này trong `vars/site.yml`, hoặc thêm `-e libvirt_exporter_ceph_required=false` cho một lần chạy:

```yaml
libvirt_exporter_ceph_required: false    # mặc định true
```

| Lỗi | `true` (mặc định) | `false` |
|---|---|---|
| Sai key, thiếu quyền vào pool, không tới được Ceph | Dừng | Cảnh báo rồi deploy tiếp |
| Không đọc được libvirt, `web.yml` sai | Dừng | Dừng |
| `ceph.conf` hỏng hoặc thiếu `mon_host` | Dừng | Dừng, vì exporter không khởi động được với file này |
| Thiếu file `ceph.conf` hoặc keyring trên máy chạy Ansible | Dừng | Dừng |

Khi Ceph hoạt động lại, số liệu RBD tự có ở lượt quét kế tiếp. Nếu do sai key thì thay keyring rồi chạy lại `deploy`. Khi đặt `false`, `deploy` và `check` không báo lỗi RBD nữa, nên hãy đặt cảnh báo `libvirt_domain_rbd_collector_errors > 0` trong Prometheus.

## Bước 6. Kiểm tra (máy chạy Ansible)

```bash
./libvirt-exporter.sh check -i inventory.ini -e @vars/site.yml

curl -s --noproxy "*" http://192.0.2.11:9000/metrics | grep rbd_collector
```

`--noproxy "*"` để curl gọi thẳng compute, không đi qua proxy. Ví dụ kết quả trên một compute:

| Metric | Giá trị | Ý nghĩa |
|---|---|---|
| `libvirt_domain_rbd_collector_disks` | 47 | Số đĩa RBD tìm thấy |
| `libvirt_domain_rbd_collector_errors` | 0 | Số đĩa đọc lỗi |
| `libvirt_domain_rbd_collector_skipped` | 0 | Số đĩa bị bỏ qua |

Xem container và log trên mọi compute cùng lúc:

```bash
A="ansible -i inventory.ini compute -b -m command -a"
$A "docker ps --filter name=prometheus_libvirt_exporter_k"
$A "docker logs --tail 3 prometheus_libvirt_exporter_k"
$A "docker exec prometheus_libvirt_exporter_k rbd --version"
```

Cần thấy `(healthy)` và `ceph version 20.2.6`. Ansible in `CHANGED` cho mọi lệnh kiểu này, kể cả lệnh chỉ đọc.

Cuối cùng, khai báo các compute vào Prometheus:

```yaml
  - job_name: libvirt
    scrape_interval: 30s
    static_configs:
      - targets: ['192.0.2.11:9000', '192.0.2.12:9000']
```

## Bật mật khẩu và HTTPS (không bắt buộc)

Mặc định exporter nghe trên mọi IP của compute, ai nối tới được cổng 9000 cũng đọc được số liệu, gồm cả tên VM và tên project. Nên đặt `libvirt_exporter_interface` là card mạng quản trị. Muốn chặn thì bật mật khẩu (basic auth), HTTPS (TLS), hoặc cả hai.

| Chọn | Chặn người không có mật khẩu | Mã hoá đường truyền |
|---|---|---|
| Chỉ mật khẩu | Có | Không, mật khẩu đi trên mạng gần như ở dạng đọc được |
| Chỉ HTTPS | Không | Có |
| **Cả hai (nên dùng)** | Có | Có |

Image đã có sẵn `htpasswd` và `openssl`, không phải cài gì lên host.

### 1. Tạo mã băm của mật khẩu

Chạy trên máy có Docker, ví dụ máy build. Chỉ dùng HTTPS thì bỏ qua bước này.

```bash
docker run --rm -it --entrypoint htpasswd \
  harbor.example.com/monitoring/prometheus-libvirt-exporter-k:1.3.0-ceph20.2.6 \
  -nBC 10 prometheus
```

Lệnh hỏi mật khẩu rồi in ra `prometheus:$2y$10$...`. Phần sau dấu `:` là mã băm; từ mã này không đọc ngược ra mật khẩu được.

### 2. Chuẩn bị chứng chỉ

Chỉ dùng mật khẩu thì bỏ qua bước này. Đặt file vào `/etc/libvirt-exporter/` trên máy chạy Ansible, theo một trong hai dạng:

| Dạng | File |
|---|---|
| Hai file | `server.crt` (chứng chỉ) và `server.key` (khoá) |
| Một file `.pem` | `server.pem` gộp cả chứng chỉ, chứng chỉ CA trung gian (nếu có) và khoá |

Cả hai dạng đều phải là PEM, tức mở ra thấy `-----BEGIN ...`. Khoá không được đặt mật khẩu.

**Có CA nội bộ:** xin một chứng chỉ ghi IP của mọi compute, rồi để hai file, hoặc gộp thành một:

```bash
cat server.crt intermediate-ca.crt server.key | install -m 0600 /dev/stdin /etc/libvirt-exporter/server.pem
```

Chứng chỉ của server phải đứng trước chứng chỉ CA. Khoá đặt ở đầu hay cuối đều được.

**Không có CA:** tạo chứng chỉ tự ký, hạn 825 ngày:

```bash
openssl req -x509 -newkey rsa:2048 -nodes -days 825 \
  -subj "/CN=libvirt-exporter" \
  -addext "subjectAltName=IP:192.0.2.11,IP:192.0.2.12" \
  -keyout /etc/libvirt-exporter/server.key \
  -out /etc/libvirt-exporter/server.crt
```

`subjectAltName` phải có IP của **mọi** compute. Thiếu IP nào thì Prometheus không kết nối được tới compute đó. Thêm compute mới thì tạo lại chứng chỉ.

### 3. Tạo `web.yml`

File `/etc/libvirt-exporter/web.yml` trên máy chạy Ansible. Chỉ ghi tên file, không ghi đường dẫn:

```yaml
basic_auth_users:                 # bỏ phần này nếu chỉ dùng HTTPS
  prometheus: "$2y$10$..."        # mã băm ở bước 1
tls_server_config:                # bỏ phần này nếu chỉ dùng mật khẩu
  cert_file: server.crt
  key_file: server.key
```

Dùng một file `.pem` thì ghi cùng tên ở cả hai dòng:

```yaml
tls_server_config:
  cert_file: server.pem
  key_file: server.pem
```

```bash
chmod 0600 /etc/libvirt-exporter/web.yml
```

### 4. Khai báo biến rồi deploy

Thêm vào `vars/site.yml`, rồi chạy `deploy`:

```yaml
libvirt_exporter_web_config: "/etc/libvirt-exporter/web.yml"
libvirt_exporter_web_files:                   # chỉ dùng mật khẩu thì bỏ biến này
  - "/etc/libvirt-exporter/server.crt"
  - "/etc/libvirt-exporter/server.key"
# Một file .pem thì chỉ cần: ["/etc/libvirt-exporter/server.pem"]
```

### 5. Kiểm tra

Khi đã bật, `deploy` và `check` chỉ xem cổng đã mở chưa, vì playbook không biết mật khẩu. Hãy tự thử bằng `curl`. `ca.crt` là chứng chỉ của CA; chứng chỉ tự ký thì dùng chính `server.crt`:

```bash
U=https://192.0.2.11:9000/metrics
curl -s --noproxy "*" --cacert ca.crt -o /dev/null -w "%{http_code}\n" $U
curl -s --noproxy "*" --cacert ca.crt -u prometheus $U | grep scrape_success
```

Chỉ dùng mật khẩu thì đổi `https` thành `http` và bỏ `--cacert ca.crt`. Kết quả đúng:

| Chọn | Không có mật khẩu | Đúng mật khẩu | Gọi bằng `http://` |
|---|---|---|---|
| Chỉ mật khẩu | 401 | 200 | Dùng được |
| Chỉ HTTPS | 200 | 200 | 400 |
| Cả hai | 401 | 200 | 400 |

Khi thành công, lệnh thứ hai in `libvirt_exporter_scrape_success 1`.

### 6. Sửa Prometheus

Làm cùng lúc với bước 4, không thì Prometheus sẽ mất số liệu. Ghi mật khẩu thật vào file `.pass` trên máy Prometheus:

```yaml
  - job_name: libvirt
    scrape_interval: 30s
    scheme: https                 # chỉ dùng mật khẩu thì để http
    basic_auth:                   # bỏ phần này nếu chỉ dùng HTTPS
      username: prometheus
      password_file: /etc/prometheus/libvirt_exporter.pass
    tls_config:                   # bỏ phần này nếu chỉ dùng mật khẩu
      ca_file: /etc/prometheus/libvirt_exporter_ca.crt
    static_configs:
      - targets: ['192.0.2.11:9000', '192.0.2.12:9000']
```

### Thay đổi về sau

| Muốn | Làm |
|---|---|
| Đổi mật khẩu | Sửa mã băm trong `web.yml` → `deploy` → sửa file `.pass` của Prometheus |
| Thay chứng chỉ | Chép đè file chứng chỉ → `deploy` |
| Tắt | Xoá hai biến ở bước 4 → `deploy` → bỏ `scheme`, `basic_auth`, `tls_config` trong Prometheus. Role tự xoá chứng chỉ trên compute |

## Lần sau cần làm gì

| Muốn | Làm |
|---|---|
| Lên bản exporter hoặc Ceph mới | Bước 1 → sửa `libvirt_exporter_tag` → bước 5 |
| Cập nhật playbook | Đang ở nhánh: `git pull`. Đang ở tag: `git fetch --tags` rồi `git checkout <tag mới>`. Sau đó `precheck` → `deploy` |
| Đổi cổng, pool, user Ceph | Sửa `vars/site.yml` → `precheck` → `deploy` |
| Đổi chu kỳ quét Ceph (mặc định `10m`) | Đặt `libvirt_exporter_ceph_refresh_interval: "5m"` trong `vars/site.yml` → `deploy`. Chỉ đổi một cụm thì đặt `refresh_interval` ở mục của cụm đó. Xem [cách hoạt động](../../../../docs/vi/rbd-metrics.md#chu-kỳ-quét-hoạt-động-thế-nào) |
| Thay keyring | Chép đè file ở bước 3 → `deploy` |
| Quay lại bản trước | Đặt `libvirt_exporter_tag` về tag cũ → `deploy` |
| Thử một compute trước | Thêm `--limit <tên host>` |
| Gỡ hẳn | Xem [Gỡ cài đặt](#gỡ-cài-đặt) |

## Gỡ cài đặt

Bỏ các compute khỏi Prometheus trước, không thì `up` về 0 và có thể sinh cảnh báo. Sau đó chạy trên máy chạy Ansible:

```bash
./libvirt-exporter.sh destroy -i inventory.ini -e @vars/site.yml
```

Dùng đúng `vars/site.yml` lúc deploy để role tìm đúng container và thư mục. Chỉ gỡ một compute thì thêm `--limit <tên host>`.

`destroy` xoá container và `/etc/prometheus-libvirt-exporter` trên compute, gồm cả keyring, `web.yml` và chứng chỉ trong đó. Nó không đụng tới VM, libvirt hay dữ liệu Ceph. Những thứ dưới đây còn lại, không cần nữa thì tự xoá:

| Còn lại | Cách xoá |
|---|---|
| Image trên compute | `docker image rm`, xem bên dưới |
| Thông tin đăng nhập registry trong `/root/.docker/config.json`, nếu có đặt `libvirt_exporter_registry_username` | `docker logout`, xem bên dưới. Container khác cũng kéo image từ registry đó thì bỏ qua |
| `/usr/share/polkit-1/actions/org.libvirt.unix.monitor.policy`, nếu do role cài | Thường nên để lại. Công cụ theo dõi libvirt khác có thể cần, và file này có thể thuộc một gói libvirt |
| `/etc/libvirt-exporter` trên máy chạy Ansible | Xoá tay. Trong đó có keyring gốc |
| Key `client.libvirt-exporter` trong Ceph | `ceph auth rm client.libvirt-exporter` trên máy quản trị Ceph, khi không còn compute nào dùng |

```bash
A="ansible -i inventory.ini compute -b -m command -a"
$A "docker image rm harbor.example.com/monitoring/prometheus-libvirt-exporter-k:1.3.0-ceph20.2.6"
$A "docker logout harbor.example.com"
```

Hai lệnh này chạy trên mọi compute trong inventory. Chỉ gỡ một compute thì ở đây cũng thêm `--limit`.

## Lỗi dễ gặp

| Hiện tượng | Nguyên nhân và cách xử lý |
|---|---|
| `REGISTRY: set REGISTRY, for example ...` | Chưa đặt `REGISTRY` khi build |
| Build báo `no usable Ceph repository` | Bản Ceph đó không có gói cho hệ điều hành của image nền. Chọn bản khác |
| Tag không đổi mà container vẫn bị tạo lại | Build lại sinh ra image mới dưới cùng tag. Muốn giữ bản cũ thì đặt tag riêng, ví dụ thêm `TAG=1.3.0-ceph20.2.6-r2` trước `./build.sh` |
| `ansible-playbook not found` | Chưa cài Ansible. Ansible nằm trong virtualenv thì `export ANSIBLE_VENV=/đường/dẫn/venv` |
| `couldn't resolve module/action 'community.docker...'` | Chưa cài collection: `ansible-galaxy collection install -r requirements.yml` |
| `is not a complete image name` | Thiếu `libvirt_exporter_registry`, `_namespace` hoặc `_tag` trong `vars/site.yml` |
| `401 Unauthorized` khi pull | Registry không cho tải ẩn danh. Đặt `libvirt_exporter_registry_username` và `_password`, xem [variables.md](variables.md) |
| `The host has no polkit action org.libvirt.unix.monitor` | Compute chưa có file khai báo quyền xem của libvirt, hay gặp khi libvirt chạy trong container. Đặt `libvirt_exporter_install_polkit_action: true` trong `vars/site.yml` rồi chạy lại, xem [variables.md](variables.md) |
| `port 9000 is used by pid ...` | Chương trình khác giữ cổng, thường là exporter cũ. Dừng nó bằng `systemctl stop`, kể cả khi nó là container do systemd quản lý (chỉ `docker stop` thì systemd bật lại), hoặc đổi `libvirt_exporter_port` |
| `port 9000 is used by pid ...` chỉ vào exporter do bản role cũ cài | Container đó tên `libvirt-exporter`. Chạy `docker rm -f libvirt-exporter` trên compute rồi deploy. Số liệu tạm ngắt tới khi container mới chạy |
| `read mon_host: ceph-conf for ... exit status 1` | File ở dòng `conf` không có `mon_host`, bị rỗng, sai cú pháp, hoặc ghi nhầm file keyring. Kiểm bằng `grep mon_host <file>`. Tên cụm (`name`) không cần trùng với gì |
| Dừng ở bước thử quyền | Sai user, keyring hoặc pool. Container và cấu hình cũ vẫn nguyên. Sửa rồi deploy lại. Muốn deploy khi Ceph chưa dùng được, xem [Deploy khi Ceph đang lỗi](#deploy-khi-ceph-đang-lỗi) |
| Sửa biến rồi deploy mà vẫn ra bản cũ | Sửa nhầm file. Xem lại `cat vars/site.yml` trước khi deploy |

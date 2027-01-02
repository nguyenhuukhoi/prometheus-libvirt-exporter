# Build image

[English](../build-image.md) | **Tiếng Việt**

Chạy trên máy có Docker và đã đăng nhập registry. Biến phải đứng trước `./build.sh`.

## Ví dụ

```bash
cd docker

# 1. Ceph client có sẵn trong Ubuntu 24.04 (19.2.3)
REGISTRY=harbor.example.com NAMESPACE=monitoring PUSH=yes ./build.sh

# 2. Ceph client bản chỉ định
REGISTRY=harbor.example.com NAMESPACE=monitoring CEPH_VERSION=20.2.6 PUSH=yes ./build.sh

# 3. Tự đặt tag
REGISTRY=harbor.example.com NAMESPACE=monitoring CEPH_VERSION=20.2.6 TAG=1.3.0-ceph20.2.6-r2 PUSH=yes ./build.sh
```

- `REGISTRY` là địa chỉ Harbor, `NAMESPACE` là project trên Harbor. Cả hai đều bắt buộc, và project phải có sẵn.
- `CEPH_VERSION` phải có gói cho hệ điều hành của image nền (Ubuntu 24.04 `noble`), không có thì build dừng và báo lỗi, xem [Chọn image nền khác](#chọn-image-nền-khác). Key Ceph dạng `Ag…` (aes256k) cần client từ 19.2.6 (dòng 19.2) hoặc từ 20.2.4.
- Không ghi `TAG` thì build tự đặt `<bản exporter>-ceph<bản Ceph>`, ví dụ 2 ra `1.3.0-ceph20.2.6`. Build lại sẽ ghi đè image cũ cùng tag trên registry; muốn giữ bản cũ thì đặt `TAG` riêng như ví dụ 3.

## Chọn phiên bản từ repo chính thức của Ceph

Xem các bản chọn được, tức là bản có gói cho Ubuntu 24.04 `noble`:

```bash
for v in $(curl -s https://download.ceph.com/ | grep -oE 'debian-(19|20|21)\.[0-9]+\.[0-9]+' | sort -Vu); do
  curl -fsI -o /dev/null "https://download.ceph.com/$v/dists/noble/Release" 2>/dev/null && echo "${v#debian-}"
done
```

Ngày 2027-01-01 có: 20.1.0, 20.1.1, 20.2.1, 20.2.2, 20.2.4, 20.2.5, 20.2.6, 21.1.0, 21.1.1, 21.1.2, 21.2.0, 21.2.1, 21.2.2. Số giữa là `2` mới là bản ổn định, `1` là bản thử (RC).

Chọn một bản rồi điền vào `CEPH`:

```bash
CEPH=20.2.6    # hoặc 21.2.2, ...

REGISTRY=harbor.example.com NAMESPACE=monitoring CEPH_VERSION=$CEPH CEPH_REPO=https://download.ceph.com/debian-$CEPH TAG=1.3.0-ceph$CEPH PUSH=yes ./build.sh
```

Log build phải có dòng `Adding Ceph repository https://download.ceph.com/debian-20.2.6 (noble)`.

Bỏ `CEPH_REPO` thì build tìm trong repo Ubuntu trước, không có mới sang `download.ceph.com`. Ví dụ 19.2.3 có trong repo Ubuntu nên sẽ lấy bản Ubuntu đóng gói.

## Chọn image nền khác

Image nền mặc định là `ubuntu:24.04`. Một số bản Ceph không có gói cho nền này, ví dụ 19.2.5 và 20.2.0. Khi đó build dừng với lỗi `no usable Ceph repository for noble`. Đặt `BASE_IMAGE` thành hệ điều hành có gói:

| Ceph client | `BASE_IMAGE` | Nguồn gói |
| --- | --- | --- |
| 19.2.3 | Không đặt (`ubuntu:24.04`) | Ubuntu |
| 19.2.x khác | `ubuntu:22.04` hoặc `debian:bookworm-slim` | `download.ceph.com` |
| 20.2.0, cùng bản với Kolla 2026.1 trên Ubuntu | `ubuntu:26.04` | Ubuntu |
| 20.2.1, 20.2.2, 20.2.4, 20.2.5, 20.2.6 | Không đặt (`ubuntu:24.04`) | `download.ceph.com` |

```bash
# Ceph 19.2.5
REGISTRY=harbor.example.com NAMESPACE=monitoring BASE_IMAGE=ubuntu:22.04 CEPH_VERSION=19.2.5 PUSH=yes ./build.sh

# Ceph 20.2.0
REGISTRY=harbor.example.com NAMESPACE=monitoring BASE_IMAGE=ubuntu:26.04 CEPH_VERSION=20.2.0 PUSH=yes ./build.sh
```

- Image nền không cần giống hệ điều hành của compute.
- Tag không ghi image nền. Build 19.2.5 trên `ubuntu:22.04` rồi trên `debian:bookworm-slim` đều ra tag `1.3.0-ceph19.2.5`, và bản sau ghi đè bản trước. Muốn giữ cả hai thì đặt `TAG` riêng, ví dụ `TAG=1.3.0-ceph19.2.5-jammy`.
- Muốn xem các bản cho nền khác thì thay `noble` trong vòng lặp ở trên bằng `jammy` (Ubuntu 22.04) hoặc `bookworm` (Debian 12).

## Build qua proxy

```bash
export http_proxy=http://proxy.example.com:3128
export https_proxy=http://proxy.example.com:3128
export no_proxy=localhost,127.0.0.1,::1,.example.com

REGISTRY=harbor.example.com NAMESPACE=monitoring CEPH_VERSION=20.2.6 PUSH=yes ./build.sh
```

- Viết tên biến bằng chữ thường. `build.sh` không truyền `HTTPS_PROXY` viết hoa vào bước cài gói Ceph.
- Trong `no_proxy`, cả một tên miền thì ghi `.example.com`. Ghi `*.example.com` thì `git` và `curl` bỏ qua, vẫn đi qua proxy.
- Chạy bằng sudo thì dùng `sudo -E ./build.sh` để giữ các biến này.

Các biến trên dùng cho `git clone` và bước cài gói Ceph. Kéo image nền và push lên registry là việc của dịch vụ Docker, phải đặt proxy riêng trong `/etc/systemd/system/docker.service.d/http-proxy.conf`:

```ini
[Service]
Environment="HTTP_PROXY=http://proxy.example.com:3128"
Environment="HTTPS_PROXY=http://proxy.example.com:3128"
Environment="NO_PROXY=localhost,127.0.0.1,::1,harbor.example.com"
```

Nạp lại bằng lệnh dưới. Lệnh này khởi động lại Docker, container đang chạy trên máy build có thể bị dừng:

```bash
sudo systemctl daemon-reload && sudo systemctl restart docker
```

Lỗi hay gặp khi clone repo hoặc tải image:

| Thông báo | Cách xử lý |
|---|---|
| `Failed to connect to <proxy>` | Máy build không nối được tới proxy. Kiểm địa chỉ, cổng và firewall |
| `curl 92 HTTP/2 stream ... was not closed cleanly`, `early EOF` | Kết nối bị ngắt giữa chừng. Chạy lại; vẫn lỗi thì `git config --global http.version HTTP/1.1` rồi chạy lại |

## Biến môi trường

| Biến | Mặc định |
|---|---|
| `REGISTRY`, `NAMESPACE`, `IMAGE_NAME` | bắt buộc, bắt buộc, `prometheus-libvirt-exporter-k` |
| `BASE_IMAGE` | `ubuntu:24.04`, lấy từ Docker Hub. Dùng được image Ubuntu hoặc Debian khác, ví dụ bản sao trên Harbor: `harbor.example.com/library/ubuntu:24.04` |
| `GO_IMAGE` | `golang:1.27-bookworm`, chỉ dùng để biên dịch |
| `CEPH_VERSION` | rỗng = bản mặc định trong repo của `BASE_IMAGE`; `20.2.6` = đúng bản đó, không có trong repo Ubuntu thì tự lấy từ `download.ceph.com` |
| `CEPH_REPO` | rỗng = `https://download.ceph.com/debian-<bản>`; điền khi dùng mirror nội bộ (phải kèm `CEPH_VERSION`) |
| `TAG` | tự sinh `<bản>-ceph<bản Ceph>`, ví dụ `1.3.0-ceph20.2.6`. Commit nằm trong label `org.opencontainers.image.revision` của image |

Image lấy đúng source đang có trong bản clone, nên muốn build bản exporter nào thì `git checkout` nhánh hoặc tag đó trước. Chỉ cần số liệu libvirt, không cần Ceph, thì build image nhỏ không có Ceph: `docker build -f docker/Dockerfile -t prometheus-libvirt-exporter:local .` ở thư mục gốc của repo.

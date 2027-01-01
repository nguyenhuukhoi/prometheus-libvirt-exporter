# Theo dõi Ceph RBD bằng libvirt exporter

[English](../ceph-rbd.md) | **Tiếng Việt**

## Tổng quan

Mỗi compute chạy một exporter cho cả libvirt và Ceph. Bắt đầu bằng
[kiểm tra bản đang cài](#kiểm-tra-bản-đang-cài), rồi chọn một dòng
bên dưới. Mọi lệnh chạy bằng Bash trên compute, trừ khi bước đó ghi máy khác. Giữ
nguyên một cửa sổ shell vì các lệnh sau dùng lại biến đã đặt. Lệnh nào hỏng thì
sửa xong mới làm tiếp.

Đã có số liệu rồi? Xem [ý nghĩa từng số liệu RBD](rbd-metrics.md#số-liệu-rbd)
và [cách đọc một lượt quét thiếu](rbd-metrics.md#ví-dụ-một-lượt-quét-thiếu).

| Hiện đang có gì? | Làm theo phần nào? |
| --- | --- |
| Muốn dùng systemd và chưa có unit, kể cả khi đã có binary trong /opt | [A. Cài trên host](install-systemd.md#cách-a-systemd) |
| Đã có service systemd, lần đầu bật Ceph | [A. Cấu hình host](install-systemd.md#cách-a-systemd) và chọn **A4b** |
| Exporter chạy Docker, mới hoặc đã có | [B. Cài hoặc thay container](install-docker.md#cách-b-docker) |
| Service systemd đã cấu hình Ceph | [Chỉ nâng cấp binary](install-systemd.md#nâng-cấp-service-systemd-đang-có) |

**Dùng Kolla** thì chọn A hay B đều được. Đây là chọn nơi chạy **exporter**,
libvirt vẫn nằm trong `nova_libvirt` ở cả hai cách.

**Với Kolla cần làm những bước nào?** Các ví dụ dưới giả định một cụm Ceph và đã
có client Ceph chỉ đọc. Chỉ làm theo một dòng.

| Tôi có | Các bước |
| --- | --- |
| Image Docker trên registry | [B1a](install-docker.md#b1a-pull-từ-registry-của-bạn) → **B1c → B2a → B3b → B3c**. Chọn **B4a** để dùng installer hoặc **B4b** để cài thủ công. |
| Mã nguồn để build image | [B1b](install-docker.md#b1b-build-image-có-ceph-từ-mã-nguồn) → **B1c → B2a → B3b → B3c**. Chọn **B4a** hoặc **B4b**. |
| Muốn cài service mới trên host | [Bước 1 của systemd](install-systemd.md#1-chuẩn-bị-compute-và-binary) → **A2a → A3b → A3c**. Chọn **A4a** để dùng installer hoặc **A4c** để cài thủ công. |

Cuối cùng làm **bước 5** của [Docker](install-docker.md#5-kiểm-tra-docker-và-số-liệu-rbd)
hoặc [systemd](install-systemd.md#5-kiểm-tra-systemd-và-số-liệu-rbd). Thay container
Docker luôn dùng **B4b**. Có hai cụm thì dùng **A3d** hoặc **B3d** thay cho YAML
một cụm. Chưa có client Ceph thì làm **A3a** hoặc **B3a** trước, trên máy quản trị
Ceph.

### Kiểm tra bản đang cài

```bash
systemctl show prometheus-libvirt-exporter.service -p LoadState -p ActiveState
if command -v docker >/dev/null; then
  sudo docker ps -a --filter 'name=^/prometheus-libvirt-exporter$'
fi
```

`LoadState=loaded` nghĩa là có unit, kể cả khi đang dừng. Lệnh Docker chỉ tìm theo
tên container trong ví dụ. Nếu đặt tên khác, xem thêm `sudo docker ps -a`. Nếu có
cả hai, xác định bản nào đang phục vụ Prometheus trước khi sửa.

**Lệnh chạy ở đâu**

| Nơi chạy | Việc diễn ra ở đó |
| --- | --- |
| Compute | Chạy lệnh cài và giữ thư mục `/etc/libvirt-exporter`. Ở cách A, exporter và công cụ Ceph cũng chạy tại đây. |
| Container exporter (cách B) | Chạy exporter và công cụ Ceph. Đọc thư mục cấu hình và socket libvirt của host qua mount chỉ đọc. |
| `nova_libvirt` (Kolla) | Chạy libvirt. Các lệnh `docker exec nova_libvirt` xem thông tin trong đó từ compute. |
| Máy quản trị Ceph | Tạo client chỉ đọc nếu cần, rồi quay lại compute để chép file. |

Ví dụ systemd dùng tài khoản cố định và binary trong
`/opt/prometheus-libvirt-exporter`. Nếu unit cài từ gói dùng `/usr/bin` hoặc
`DynamicUser=yes` thì vẫn nâng cấp bằng gói. Thêm cờ Ceph và quyền đọc file cho
unit đó trước khi khởi động lại.

### Trước khi sửa một bản đang chạy

**Compute chưa cài gì thì bỏ qua mục này.** Trước khi sửa file hoặc thay exporter,
ghi lại URL đang dùng, tên service hoặc container và nó có đang chạy không. Ở
**B4b**, giữ lại container cũ. Chỉ giữ container thì chưa đủ, vì các file mount từ
host không nằm trong đó.

Chạy một lần trên compute. Lệnh tạo bản sao riêng tư của các file chuẩn đang có,
gồm cả keyring, và không dừng exporter. Dùng đường dẫn khác thì tự sao lưu thêm.

```bash
(
  set -eu
  saved=$(sudo mktemp -d /root/libvirt-exporter-backup.XXXXXXXX)
  for path in /etc/libvirt-exporter \
    /etc/systemd/system/prometheus-libvirt-exporter.service \
    /etc/systemd/system/prometheus-libvirt-exporter.service.d \
    /opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter
  do
    if sudo test -e "$path"; then
      sudo cp -a --parents "$path" "$saved/"
      echo "Saved $path"
    fi
  done
  echo "Backup complete: $saved"
)
```

Lưu lại đường dẫn vừa in ra. Kiểm tra trong kết quả có đủ các file sắp sửa. Sao
chép hỏng thì dừng, đừng sửa gì. Giữ bản sao trên host, ngoài Git và ngoài các
mount của Docker. Nếu định sửa job Prometheus thì lưu riêng job hiện tại.
Kiểm tra thất bại thì [khôi phục exporter cũ](troubleshooting.md#khôi-phục-exporter-cũ).

## Các hướng dẫn

| Trang | Nội dung |
| --- | --- |
| [Cài bằng systemd](install-systemd.md) | Service mới trên host, bật Ceph cho unit đang có, nâng cấp binary |
| [Cài bằng Docker](install-docker.md) | Pull hoặc build image có Ceph, chạy, thay và kiểm tra container |
| [Số liệu RBD](rbd-metrics.md) | Ý nghĩa từng số liệu, nhãn, PromQL, Grafana, chu kỳ quét, nhiều cụm |
| [Xử lý lỗi và quay lại bản cũ](troubleshooting.md) | Lỗi quyền, UID/GID của Kolla, khôi phục exporter cũ |
| [Mật khẩu web và TLS](web-config.md) | Mật khẩu, chứng chỉ và phần Prometheus |

## Tuỳ chọn của installer

Cả hai cách cài đều phải dùng cùng bộ cờ khi kiểm tra và khi cài. Xem mọi cờ bằng
`bash ./install.sh --help`. Nếu file mất quyền chạy sau khi chép, dùng
`chmod +x ./install.sh`. Script tìm `nova_libvirt` đang chạy trong Docker, rồi
Podman. Không thấy ở đâu thì coi như libvirt cài thẳng trên host.

| Tuỳ chọn | Khi nào dùng |
| --- | --- |
| `--runtime host`, `--runtime docker`, `--runtime podman` | Chỉ nơi libvirt chạy. Ví dụ `--docker --runtime podman` chạy exporter bằng Docker và tìm libvirt trong Podman. |
| `--container NAME` | Container libvirt của Kolla có tên khác `nova_libvirt`. |
| `--socket PATH` | Dùng socket chỉ đọc khác, tên kết thúc bằng `-sock-ro`. |
| `--user NAME` | Dùng tài khoản khác trên host. Chỉnh quyền file cho phù hợp. |
| `--uid N --gid N` | Chỉ định cả hai số. Tài khoản đang có phải khớp. Docker dùng thẳng cặp này. |
| `--binary PATH` | Dùng binary khác cho systemd. |
| `--web-config PATH` | Bật [mật khẩu web hoặc TLS](web-config.md) khi cài mới. Với Docker, đặt cấu hình và chứng chỉ trong /etc/libvirt-exporter. |

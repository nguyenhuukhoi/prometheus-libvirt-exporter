# Biến cấu hình

[English](../variables.md) | **Tiếng Việt**

Mặc định của mọi biến nằm trong [defaults/main.yml](../../roles/libvirt-exporter/defaults/main.yml), file mẫu là [site.example.yml](../../vars/site.example.yml). Truyền bằng `-e @file`.

| Biến | Mặc định | Ý nghĩa |
|---|---|---|
| `libvirt_exporter_registry`, `_namespace`, `_tag` | rỗng, phải điền | Ghép với `_image_name` (`prometheus-libvirt-exporter-k`) thành tên image |
| `libvirt_exporter_image_full` | ghép từ các biến trên | Đặt thẳng tên image đầy đủ |
| `libvirt_exporter_registry_username`, `_password` | rỗng | Điền khi registry không cho tải ẩn danh |
| `libvirt_exporter_hosts` | `compute` | Nhóm host trong inventory |
| `libvirt_exporter_serial` | `100%` (tất cả) | Số compute làm mỗi lượt, ví dụ `1` |
| `libvirt_exporter_interface` | rỗng = mọi IP | Chỉ nghe trên IPv4 của card mạng này, ví dụ `bond0` |
| `libvirt_exporter_listen_address`, `_port` | theo `_interface`, `9000` | Địa chỉ và cổng |
| `libvirt_exporter_user` | `42472:42472` | UID:GID chạy exporter, xem bên dưới |
| `libvirt_exporter_container_name` | `prometheus_libvirt_exporter_k` | Tên container. Đừng đặt `prometheus_libvirt_exporter`, vì đó là tên exporter riêng của Kolla |
| `libvirt_exporter_config_dir` | `/etc/prometheus-libvirt-exporter` | Thư mục trên compute do role quản lý, `destroy` sẽ xoá |
| `libvirt_exporter_memory`, `_cpus` | rỗng = không giới hạn | Ví dụ `512m`, `1.5` |
| `libvirt_exporter_log_options` | `max-size: 50m`, `max-file: 5` | Giới hạn log của container |
| `libvirt_exporter_extra_args` | `[]` | Cờ thêm, ví dụ `["--web.max-requests=10"]` |
| `libvirt_exporter_extra_volumes`, `_environment` | rỗng | Mount và biến môi trường thêm |
| `libvirt_exporter_enable_ceph` | `true` | Bật thu thập RBD |
| `libvirt_exporter_ceph_required` | `true` | `false`: Ceph lỗi chỉ cảnh báo, vẫn deploy exporter, xem [Deploy khi Ceph đang lỗi](deployment-guide.md#deploy-khi-ceph-đang-lỗi) |
| `libvirt_exporter_ceph_clusters` | 1 cụm `primary` | Danh sách cụm: `name`, `conf`, `user`, `keyring`, `pools`; tuỳ chọn `monitors`, `refresh_interval`, `timeout` |
| `libvirt_exporter_ceph_refresh_interval`, `_ceph_timeout` | `10m`, `20s` | Mặc định cho mọi cụm |
| `libvirt_exporter_web_config`, `_web_files` | rỗng | `web.yml` (mật khẩu, TLS) và chứng chỉ đi kèm, xem [cách bật](deployment-guide.md#bật-mật-khẩu-và-https-không-bắt-buộc) |
| `libvirt_exporter_install_polkit_action` | `false` (file mẫu đặt `true`) | Cài action `org.libvirt.unix.monitor` nếu compute chưa có |
| `libvirt_exporter_verify_rbd_strict` | `true` | Báo lỗi khi có disk RBD quét hỏng hoặc thuộc cụm chưa khai báo |

**Mật khẩu registry:** đừng ghi vào file sẽ commit. Docker lưu thông tin đăng nhập trong `/root/.docker/config.json` trên mỗi compute, nên dùng tài khoản robot chỉ có quyền pull.

**Chọn `libvirt_exporter_user`:** dùng UID:GID của tài khoản được phép đọc số liệu libvirt. Mặc định 42472 là user `prometheus` trong container `nova_libvirt` của OpenStack Kolla. Libvirt cài thẳng trên host thì tạo một tài khoản hệ thống trên mọi compute rồi điền UID:GID của nó:

```bash
sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin libvirt-exporter
id libvirt-exporter
```

**Compute mới thường chưa có action polkit.** Khi đó precheck dừng và báo rõ. Bật `libvirt_exporter_install_polkit_action: true` thì mọi tiến trình trên host mở được socket chỉ đọc đều xem được thông tin VM (đúng mặc định của libvirt). Nếu cần chặt hơn, tự cài policy riêng.

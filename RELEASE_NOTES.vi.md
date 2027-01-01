# Prometheus Libvirt Exporter 1.3.0

[English](RELEASE_NOTES.md) | **Tiếng Việt**

Bản này thêm tuỳ chọn đo dung lượng Ceph RBD, bộ đếm swap trong máy ảo và scrape có mật khẩu. Nó cũng
gộp truy vấn libvirt và báo rõ khi thu thập thiếu. Hệ thống đang dùng vẫn chạy HTTP thường và không cần
Ceph như trước.

Dùng `--check-config` để thử libvirt, cùng cấu hình Ceph và web nếu có, bằng tài khoản của service trước khi
khởi động. Repo có [installer cho Linux](README.vi.md#kiểm-tra-quyền-và-cài-trên-compute-linux) với hai
cách: `--systemd` hoặc `--docker`. Cả hai tự tìm UID/GID của Kolla và hỗ trợ `--check-only` cùng
`--ceph-config`. Docker dùng image trên máy, systemd dùng binary trên host.

Cả hai image Docker có thêm [health check](docs/vi/install-docker.md#health-check-của-docker) cho cổng web và
libvirt. Tạo lại container đang có bằng image mới. Chạy thủ công có TLS hoặc Basic Auth thì thêm
`--env LIBVIRT_HEALTH_MODE=tcp` trước tên image. Khi chỉ định số, giờ phải có cả `--uid` và `--gid`.

Lỗi Ceph thường gặp giờ có chẩn đoán mà không in nguyên văn lỗi. Với keyring đã khai, `--check-config` tìm mục
`[client.ID]`. Có mục đó chưa chắc client đọc được key hay mở được đĩa. Bước này thử `rbd info` trên tối đa
một đĩa của mỗi cụm. Khởi động xong hãy kiểm [lượt quét đầy đủ](docs/vi/rbd-metrics.md#kiểm-tra-thu-thập), gồm
cả đĩa lỗi và đĩa bị bỏ qua.

Chọn cách nâng cấp đúng với bản đang chạy.

| Bản đang chạy | Cách nâng cấp |
| --- | --- |
| Unit systemd cố định, binary trong `/opt/prometheus-libvirt-exporter` | [Kiểm tra và nâng cấp binary](docs/vi/install-systemd.md#nâng-cấp-service-systemd-đang-có). Installer giữ tham số của unit. |
| Unit systemd từ gói, binary trong `/usr/bin` | Dùng trình quản lý gói và kiểm các override trên máy. |
| Container Docker | [Kiểm image mới trước khi thay container](docs/vi/install-docker.md#b4b-cài-thủ-công). Giữ container cũ để quay lại. |

## Trước khi nâng cấp

| Kiểm tra | Việc cần làm |
| --- | --- |
| Cổng của systemd | Service trong gói đổi từ `9180` sang `9000`. Sửa Prometheus và firewall cùng lúc, hoặc giữ `--web.listen-address=:9180` trong override. |
| Tài khoản service | Unit trong gói chạy bằng user động không có đặc quyền. Kiểm quyền vào socket libvirt chỉ đọc. Host Kolla cần UID/GID cố định thì theo [phần tài khoản service](README.vi.md#kiểm-tra-quyền-và-cài-trên-compute-linux). |
| Bộ lọc dashboard | `stateDesc` của VM tạm dừng giờ là `the domain is paused`. Sửa bộ lọc nào so đúng chuỗi cũ. Số liệu không được hỗ trợ có thể không có. |
| Thu thập log | Định dạng mặc định đổi từ JSON sang logfmt. Cần JSON thì đặt `--log.format=json` và kiểm lại tên trường. |
| Thời gian chờ HTTP | Thời gian chờ header vẫn là 5 giây. Bản mới bỏ giới hạn đọc 10 giây, ghi 45 giây và rảnh 60 giây. Cần thì đặt ở reverse proxy. Exporter vẫn đóng kết nối libvirt sau 30 giây. |

Chạy `systemctl cat prometheus-libvirt-exporter` để tìm unit cũ hoặc override đang đè lên unit của gói.

## Sửa lỗi

- Một VM có tiến trình QEMU không trả lời có thể làm scrape treo mãi. Sau 40 lần scrape, exporter trả HTTP 503 tới
  khi khởi động lại, và mỗi lần treo chiếm một CPU. Giờ scrape luôn kết thúc và các VM khác vẫn có số liệu. Xem
  [tình trạng thu thập](README.vi.md#tình-trạng-thu-thập).
- Ví dụ Docker và `install.sh --docker` mount cả thư mục `/run/libvirt`. Trước đây chỉ mount file socket nên hỏng khi
  libvirt khởi động lại. Tạo lại container đang có để áp dụng.
- Với các cờ một cụm, đĩa của VM đã rời compute không còn giữ số liệu RBD tới lượt quét sau.
- Lượt quét ngừng hỏi một pool sau ba lần `rbd info` quá giờ liên tiếp.
- Nâng cấp bằng DEB và RPM sẽ khởi động lại service đang chạy.

## Thu thập và dashboard

### Libvirt

Exporter lấy số liệu cả host bằng hai truy vấn gộp chạy song song, hỏng thì hỏi riêng từng VM. XML của VM được đọc lại
mỗi lần scrape để bắt kịp thay đổi metadata. Một thao tác hỏng không làm mất số liệu của VM khác.

Theo dõi `libvirt_exporter_scrape_success` cùng với `up` của Prometheus, vì HTTP 200 vẫn có thể là kết quả thiếu. Dùng
`libvirt_exporter_scrape_errors` và `libvirt_exporter_scrape_duration_seconds` để tìm lỗi và scrape chậm.
`libvirt_exporter_build_info` cho biết bản đang chạy.

### Swap trong máy ảo

Sau ít nhất hai lần scrape thành công, dùng bộ đếm mới để tính tốc độ swap theo byte/giây.

```promql
rate(libvirt_domain_stat_memory_swap_in_bytes_total[5m])
rate(libvirt_domain_stat_memory_swap_out_bytes_total[5m])
```

Các gauge `_bytes` cũ vẫn còn. Mỗi chiều chỉ dùng một số liệu để không cộng hai lần.

### Ceph RBD

Bật `--collector.ceph-rbd` để lấy dung lượng khai báo và dung lượng đã dùng của đĩa RBD gắn vào VM đang chạy. Không cần cài
gì trong máy ảo. Với systemd, cài lệnh `rbd` trên compute. Với Docker, dùng image có Ceph. Lần scrape đầu khởi động một lượt
quét nền. Exporter giữ kết quả lượt quét gần nhất trong RAM, khởi động lại là mất.
[Chu kỳ quét](docs/vi/rbd-metrics.md#chu-kỳ-quét-hoạt-động-thế-nào) không phụ thuộc Prometheus scrape dày hay thưa.

Dung lượng đã dùng gồm snapshot và chưa nhân số bản sao. Nó có thể lớn hơn dung lượng khai báo và khác số đo trong máy ảo.
Kiểm riêng thời điểm quét, số lỗi và image bị bỏ qua. Image không có fast-diff hợp lệ bị bỏ qua. Quyền, cách kiểm tra và
PromQL xem ở [hướng dẫn Ceph RBD](docs/vi/ceph-rbd.md).

Có [nhiều cụm](docs/vi/rbd-metrics.md#nhiều-cụm-ceph) thì dùng `--ceph.config.file`, mỗi cụm có cấu hình và key riêng.
Khi khởi động, exporter dùng `ceph-conf` đọc monitor từ từng cấu hình. Khai `monitors` cho cụm nào thì cụm đó dùng danh sách
ấy. Từng đĩa được ghép cụm riêng. Thêm `ceph_cluster` khi gộp số liệu trên dashboard và cảnh báo khi
`libvirt_domain_rbd_routing_errors > 0`. Các cờ một cụm vẫn giữ nhãn như cũ.

## Web server và mật khẩu

Exporter giờ dùng exporter-toolkit của Prometheus. Cấu hình Basic Auth qua HTTPS hoặc TLS hai chiều bằng
`--web.config.file`, cùng định dạng với Node Exporter. Mật khẩu áp dụng cho cả trang chủ và các đường dẫn kiểm tra. Không có cờ
này thì vẫn là HTTP không mật khẩu.

- `--web.max-requests=40` giới hạn số yêu cầu số liệu cùng lúc trên một exporter. Một lần scrape lấy mọi VM của compute. Vượt
  giới hạn thì trả HTTP 503. Đặt 0 để bỏ giới hạn.
- `/-/healthy` và `/-/ready` kiểm web server. Libvirt và Ceph phải kiểm riêng.
- `--web.disable-exporter-metrics` ẩn số liệu Go, process và HTTP của Prometheus, giữ lại các số `libvirt_*`.
- Profiling mặc định tắt. Chỉ bật `--web.enable-pprof` khi tìm lỗi, trên địa chỉ đã giới hạn truy cập.

Đổi mật khẩu, chứng chỉ và phần Prometheus xem ở [hướng dẫn cấu hình web](docs/vi/web-config.md).

## Triển khai và quay lại

1. Chọn một compute. [Lưu thiết lập hiện tại](docs/vi/ceph-rbd.md#trước-khi-sửa-một-bản-đang-chạy), ghi lại URL scrape
   đang dùng, số VM và một mẫu số liệu.
2. Kiểm binary hoặc image mới trước khi thay. Không đạt thì để exporter cũ chạy tiếp.
3. Chạy bản mới và sửa target Prometheus nếu URL hoặc mật khẩu đổi. Kiểm `up == 1` và `libvirt_exporter_scrape_success == 1`.
   Bật Ceph thì kiểm một đĩa sau lượt quét đầu.
4. So kết quả với mẫu đã lưu rồi mới nâng cấp compute khác. Không đạt thì theo
   [cách quay lại với systemd hoặc Docker](docs/vi/troubleshooting.md#khôi-phục-exporter-cũ) và khôi phục thiết lập
   Prometheus, dashboard đã đổi.

## Build

Dự án dùng thư viện có sẵn trong repo và GoReleaser v2 để tạo file nén cho Linux amd64 và arm64, cùng gói DEB, RPM và APK. CI chạy
Go 1.26 và 1.27. Target Docker `ceph` chạy bằng user thường, giờ mặc định là Squid (19.x) từ Ubuntu 24.04. Cần Reef (18.x) thì
build với `--build-arg BASE_IMAGE=debian:trixie-slim`. Cần đúng một bản client thì đặt `CEPH_VERSION`. Image nền không có bản đó
thì lấy gói của Ceph trên `download.ceph.com`. `docker/build.sh` build, gắn tag và push image. [Role Ansible](deploy/ansible/README.vi.md)
triển khai image lên nhiều compute. Xem [ví dụ build](docs/vi/install-docker.md#1-chọn-và-kiểm-tra-một-image).

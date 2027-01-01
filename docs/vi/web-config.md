# Bảo vệ endpoint của exporter

[English](../web-config.md) | **Tiếng Việt**

Exporter dùng [Prometheus exporter-toolkit](https://github.com/prometheus/exporter-toolkit/blob/master/docs/web-configuration.md)
với cờ `--web.config.file` giống Node Exporter. Không có cờ này thì endpoint là
HTTP không mật khẩu. File cấu hình phải khai user hoặc yêu cầu chứng chỉ client
thì mới chặn được truy cập. User nào đăng nhập được cũng đọc được mọi số liệu.
Basic Auth phải đi kèm HTTPS vì mật khẩu được gửi trong mọi yêu cầu.

## Thiết lập web server

Xem mọi tuỳ chọn bằng `--help` và phiên bản bằng `--version`. Mặc định nghe ở
`:9000`. Muốn nghe nhiều địa chỉ thì lặp lại `--web.listen-address`. Các địa chỉ
dùng chung thiết lập mật khẩu, kể cả trang chủ và các đường dẫn kiểm tra.

| Tuỳ chọn | Mặc định | Tác dụng |
| --- | --- | --- |
| `--web.telemetry-path` | `/metrics` | Đổi đường dẫn số liệu. Nhớ đổi `metrics_path` trong job Prometheus. |
| `--web.max-requests` | `40` | Quá số scrape cùng lúc này thì trả HTTP 503. Đặt 0 để bỏ giới hạn. |
| `--web.disable-exporter-metrics` | tắt | Ẩn `go_*`, `process_*` và `promhttp_*`. Mọi số liệu `libvirt_*` vẫn còn. |
| `--web.enable-pprof` | tắt | Bật profiling tại `/debug/pprof/`. Chỉ bật khi tìm lỗi và phải giới hạn truy cập. Đường dẫn số liệu không được là `/`. |
| `--log.level` | `info` | Chọn debug, info, warn hoặc error. |
| `--log.format` | `logfmt` | Đặt `json` để ghi log JSON. Tên trường khác với bản cũ. |

Một lần scrape là một yêu cầu HTTP. Compute có 1.000 VM vẫn chỉ cần một yêu cầu
mỗi lần scrape. Giới hạn 40 tính số yêu cầu đang xử lý cùng lúc trên một exporter.

Khi đăng nhập đúng, `GET /-/healthy` và `GET /-/ready` trả 200 nếu web server
chạy. Hai đường dẫn này không kiểm libvirt hay Ceph. Hãy xem riêng
`libvirt_exporter_scrape_success` và [kiểm tra RBD](rbd-metrics.md#kiểm-tra-thu-thập).

Chạy Docker thủ công có mật khẩu hoặc TLS thì thêm `--env LIBVIRT_HEALTH_MODE=tcp`
trước tên image trong `docker run -d`. Khi đó
[health check của Docker](install-docker.md#health-check-của-docker) thử cổng và
libvirt mà không cần mật khẩu hay chứng chỉ.
`install.sh --docker --web-config FILE` tự đặt tuỳ chọn này.

Thời gian chờ đọc header vẫn là 5 giây. Bản mới không còn giới hạn đọc 10 giây,
ghi 45 giây và rảnh 60 giây như trước. Cần thì đặt ở reverse proxy. Chỉ cho máy
Prometheus truy cập. Các tuỳ chọn cũ viết một dấu gạch và
`--collector.ceph-rbd=false` vẫn dùng được.

## Phía exporter

**1. Tạo mã băm mật khẩu.** Trên một máy quản trị tin cậy, chạy `htpasswd`
(gói `apache2-utils` trên Ubuntu, image có Ceph cũng có sẵn) và nhập mật khẩu hai lần. Lưu mật khẩu gốc vào nơi giữ bí mật của bạn để Prometheus
dùng. Mật khẩu dài tối đa 72 byte. Chỉ chép phần sau `prometheus:` vào `web.yml`.
Tên user HTTP này không liên quan tới user Linux hay client Ceph.

```sh
htpasswd -nBC 12 prometheus
```

**2. Chuẩn bị file trên compute.** Hệ thống đang chạy thì
[lưu cấu hình hiện tại](ceph-rbd.md#trước-khi-sửa-một-bản-đang-chạy) và
job Prometheus trước. Tạo `/etc/libvirt-exporter/web.yml`, để ngoài Git. Thay chỗ
ghi mã băm. Đặt `server.crt` và `server.key` cạnh file YAML. Trường SAN của chứng
chỉ phải có tên DNS hoặc IP mà Prometheus dùng để gọi compute này.

```yaml
tls_server_config:
  cert_file: server.crt
  key_file: server.key
basic_auth_users:
  prometheus: '<replace-with-bcrypt-hash>'
```

Đường dẫn trong phần TLS tính từ thư mục chứa file cấu hình web. Chỉ root và tài
khoản của service được đọc file YAML và khoá riêng, ví dụ quyền 0640 với nhóm
riêng của exporter. Service phải vào được thư mục này. Với Docker thì mount chỉ
đọc. Kiểm tra tài khoản đó cũng đọc được socket libvirt chỉ đọc.

**3. Bật cấu hình web.** Chọn dòng đúng với cách bạn chạy.

| Cách chạy exporter | Cần thêm |
| --- | --- |
| Cài mới bằng `install.sh` | Thêm `--web-config /etc/libvirt-exporter/web.yml` vào cả lệnh kiểm tra và lệnh cài. |
| Chạy thẳng binary hoặc unit systemd | Thêm `--web.config.file=/etc/libvirt-exporter/web.yml` vào tham số hiện có. Với systemd, sửa xong thì nạp lại unit và khởi động lại service. |
| Docker thủ công | Mount `/etc/libvirt-exporter` chỉ đọc, cùng đường dẫn, một lần. Thêm `--web.config.file=/etc/libvirt-exporter/web.yml` sau tên image, ở cả lệnh kiểm tra và container mới. |

Giữ nguyên các tuỳ chọn socket, cổng, đường dẫn số liệu và collector. Hệ thống
đang chạy thì chuẩn bị [phần Prometheus](#phía-prometheus) trước khi chuyển. Khi
bật cấu hình web, installer chỉ kiểm tra cổng đang nghe.

**4. Kiểm tra HTTPS và Basic Auth.** Thay tên máy ví dụ bằng tên DNS của server và
`ca.crt` bằng chứng chỉ CA đã cấp chứng chỉ đó. Chạy trên compute. `--resolve` nối
vào loopback nhưng vẫn kiểm tên DNS. Nếu exporter chỉ nghe IP quản trị thì dùng IP
đó. Chạy từ máy Prometheus thì bỏ `--resolve`.

Yêu cầu đầu phải in `401`. Yêu cầu sau hỏi mật khẩu gốc và phải cho
`libvirt_exporter_scrape_success 1`. Nếu là `0` thì mật khẩu đúng nhưng thu thập
libvirt hỏng.

```sh
curl --noproxy '*' --cacert ca.crt --resolve compute01.example.org:9000:127.0.0.1 \
  -sS -o /dev/null -w '%{http_code}\n' https://compute01.example.org:9000/metrics
curl --noproxy '*' --cacert ca.crt --resolve compute01.example.org:9000:127.0.0.1 \
  -fsS --user prometheus https://compute01.example.org:9000/metrics | grep '^libvirt_exporter_scrape_success'
```

Muốn đổi mật khẩu, ghi một file mới đầy đủ, đúng quyền, rồi đổi tên đè lên file
cũ. Đừng xoá trắng file đang dùng. Có thể thêm user thứ hai, chuyển Prometheus
sang user đó, kiểm tra target, rồi bỏ user cũ.

## Phía Prometheus

Trên máy Prometheus, đặt mật khẩu gốc vào một file chỉ Prometheus đọc được. Mã
băm bcrypt chỉ nằm trong `web.yml`. Prometheus chạy Docker thì mount file mật khẩu
và CA vào đúng đường dẫn bên dưới trong container đó. Hãy sửa job scrape đang có
để dashboard lọc theo job vẫn chạy. Ví dụ giả định mọi target trong job đã chuyển
sang HTTPS và dùng chung mật khẩu. Target còn HTTP thì để ở job riêng.

```yaml
scrape_configs:
  - job_name: libvirt
    scheme: https
    basic_auth:
      username: prometheus
      password_file: /etc/prometheus/secrets/libvirt-password
    tls_config:
      ca_file: /etc/prometheus/certs/ca.crt
    static_configs:
      - targets: ['compute01.example.org:9000']
```

Chạy `promtool check config /etc/prometheus/prometheus.yml`, nạp lại Prometheus và
kiểm tra cả `up` và `libvirt_exporter_scrape_success` đều bằng 1. Lỗi 401 là thiếu
hoặc sai mật khẩu. Lỗi chứng chỉ thì kiểm CA, thời hạn và SAN.

## TLS hai chiều (tuỳ chọn)

Muốn bắt buộc chứng chỉ client, thêm các dòng sau dưới `tls_server_config` của
exporter.

```yaml
client_auth_type: RequireAndVerifyClientCert
client_ca_file: client-ca.crt
```

Trong `tls_config` của Prometheus, thêm `cert_file` và `key_file` cho chứng chỉ và
khoá riêng của client. Muốn kiểm cả hai thì giữ Basic Auth ở hai phía. Chỉ dùng
chứng chỉ thì bỏ Basic Auth ở hai phía. Khi thử bằng curl, thêm
`--cert client.crt --key client.key` vào cả hai yêu cầu. Không có chứng chỉ client
hợp lệ thì kết nối TLS có thể hỏng trước khi có phản hồi HTTP. Chỉ dùng chứng chỉ
thì bỏ `--user`, yêu cầu kèm chứng chỉ phải thành công.

## Quay lại cấu hình web cũ

Trên compute, khôi phục cấu hình web, chứng chỉ và tham số chạy đã lưu. Khôi phục
job Prometheus và file mật khẩu tương ứng, kiểm bằng `promtool` rồi nạp lại
Prometheus. Nếu địa chỉ nghe hoặc tham số đã đổi, khởi động lại service hoặc dùng
lại container cũ. Giới hạn truy cập mạng trước khi về lại HTTP thường. Kiểm tra lại
URL cũ, `up` và thu thập libvirt.

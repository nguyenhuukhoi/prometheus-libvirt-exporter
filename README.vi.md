# prometheus-libvirt-exporter

[English](README.md) | **Tiếng Việt**

> Dự án tách ra từ
> [zhangjianweibj/prometheus-libvirt-exporter](https://github.com/zhangjianweibj/prometheus-libvirt-exporter)
> (giấy phép MIT) và được bảo trì riêng.
>
> Phần thêm trong bản này: số liệu lập lịch của từng vCPU (delay, wait, time),
> số liệu `libvirt_domain_stat_memory_disk_caches_bytes` và tuỳ chọn
> [theo dõi dung lượng Ceph RBD](docs/vi/ceph-rbd.md).

Exporter trả số liệu Prometheus tại `/metrics`, cổng 9000. Mặc định nó đọc
libvirt qua socket chỉ đọc. Nhãn số liệu có tên project và mã định danh của
khách hàng, nên chỉ mở cổng này cho hệ thống giám sát.

## Bắt đầu từ đâu

| Bạn muốn làm gì? | Xem ở đây |
| --- | --- |
| Theo dõi VM và đĩa Ceph, chạy bằng Docker | [Docker trên compute](docs/vi/install-docker.md#cách-b-docker). Cài thủ công thì chỉ cần image trên registry. |
| Theo dõi VM và đĩa Ceph, chạy thành service của host | [Systemd trên compute](docs/vi/install-systemd.md#cách-a-systemd) |
| Triển khai container lên nhiều compute | [Role Ansible](deploy/ansible/README.vi.md) |
| Cài không kèm Ceph | [Build binary](#build-và-chạy) hoặc [dùng image Docker](#kiểm-tra-quyền-và-cài-trên-compute-linux) |
| Nâng cấp exporter đang chạy | [Ghi chú phát hành](RELEASE_NOTES.vi.md) và [lưu bản để quay lại](docs/vi/ceph-rbd.md#trước-khi-sửa-một-bản-đang-chạy) |
| Thêm mật khẩu hoặc TLS | [Bảo vệ endpoint](docs/vi/web-config.md) |

Mỗi compute chạy một exporter. Với Kolla, libvirt vẫn nằm trong `nova_libvirt`,
dù exporter chạy trên host hay trong container riêng.

## Build và chạy

Cần Git và Go 1.26 hoặc 1.27 trên Linux. Mọi thư viện Go đã có sẵn trong repo.
Thay `BRANCH_OR_TAG` bằng nhánh hoặc tag muốn build.

```sh
git clone -b BRANCH_OR_TAG \
  https://github.com/nguyenhuukhoi/prometheus-libvirt-exporter.git
cd prometheus-libvirt-exporter
```

Build từ thư mục gốc của repo. Mã commit ngắn được ghi vào binary để sau này
biết bản nào đang chạy.

```sh
CGO_ENABLED=0 go build -trimpath -mod=vendor \
  -ldflags="-s -w -X main.revision=$(git rev-parse --short HEAD)" \
  -o prometheus-libvirt-exporter .
```

Kiểm tra binary chạy được. Kết quả có phiên bản và mã commit.

```sh
./prometheus-libvirt-exporter --version
```

Lệnh kiểm thử `go test -mod=vendor -race ./...` là tuỳ chọn, cần cgo và trình
biên dịch C trên Linux.

**Chạy thử tại chỗ (tuỳ chọn).** Nếu cổng 9000 còn trống, chạy lệnh dưới bằng
user đọc được libvirt. Mở terminal khác trên cùng compute, vào
`http://127.0.0.1:9000/metrics` và tìm `libvirt_exporter_scrape_success 1`.
Nhấn Ctrl+C trước khi cài service.

```sh
./prometheus-libvirt-exporter --web.listen-address=127.0.0.1:9000
```

`:9000` nghe trên mọi card mạng. Hãy chỉ cho máy Prometheus vào cổng TCP 9000,
hoặc chỉ nghe trên IP quản trị của compute. Trong Prometheus, dùng IP hoặc tên
DNS truy cập được của compute, ví dụ `compute01.example.org:9000`. Nghe trên
`127.0.0.1:9000` thì chỉ máy đó truy cập được. Xem
[cách kiểm tra từ xa](docs/vi/rbd-metrics.md#prometheus-và-dashboard).

Muốn tạo gói cài, dùng GoReleaser v2 với `goreleaser release --snapshot --clean`. Kết quả gồm file nén, gói DEB, RPM và APK cho Linux amd64 và
arm64. Binary và service systemd trong gói
giờ mặc định cổng 9000. Nếu đang nâng cấp gói cũ nghe cổng 9180, hãy giữ cổng cũ
bằng override của ExecStart, hoặc đổi target trong Prometheus trước. Chạy
`systemctl cat prometheus-libvirt-exporter` để xem có unit cũ trong /etc đang đè
lên unit trong /usr/lib không.

**Cài bằng gói hay bằng installer?** Unit trong gói chạy `/usr/bin` với
`DynamicUser=yes`. Installer ở dưới dùng tài khoản cố định và binary trong `/opt`.
Đã cài bằng gói thì cập nhật bằng trình quản lý gói: service đang chạy sẽ được
khởi động lại, service đang dừng vẫn dừng. Nếu Kolla cần UID/GID cố định cho unit
của gói, [chuẩn bị tài khoản trên host](docs/vi/install-systemd.md#a2a-kolla-có-nova_libvirt)
rồi đặt `DynamicUser=no` trong override của systemd cho tài khoản đó.

Exporter chỉ cần quyền đọc libvirt. Kể cả khi ai cũng ghi được vào socket,
[Polkit vẫn có thể kiểm quyền](docs/vi/troubleshooting.md#thiếu-action-monitor-của-libvirt-trên-kolla).
Đừng đưa tài khoản của exporter vào nhóm Docker.

### Kiểm tra quyền và cài trên compute Linux

Chạy `install.sh` trên compute. Script tìm `nova_libvirt` trong Docker, rồi
Podman. Không thấy ở đâu thì coi như libvirt cài thẳng trên host.
Cài mới thì giới hạn cổng TCP 9000 cho máy Prometheus trước. Các ví dụ dưới nghe
trên mọi card mạng. Chọn **một** cách. Nếu dùng Ceph, xem
[hướng dẫn Ceph](docs/vi/ceph-rbd.md) trước khi khởi động.

| Libvirt | Exporter | Installer chọn user thế nào |
| --- | --- | --- |
| Trên host | `--systemd` | Dùng tài khoản `libvirt-exporter` có sẵn, chưa có thì tạo ở lần cài đầu |
| Trên host | `--docker` | Dùng UID và GID chính của tài khoản đó, chưa có thì tạo ở lần cài đầu |
| Kolla | `--systemd` | Đọc UID và GID của `prometheus` trong `nova_libvirt`, tạo tài khoản và nhóm tương ứng nếu hai số còn trống |
| Kolla | `--docker` | Truyền thẳng hai số đó cho Docker, không tạo user trên host |

Kolla [mặc định UID:GID `42472:42472`](https://github.com/openstack/kolla/blob/master/kolla/common/users.py#L264-L267)
cho `prometheus`. Installer đọc số thật trong `nova_libvirt`, nên image tự build
dùng số khác vẫn chạy được.

**Systemd** cần binary đã build ở thư mục hiện tại, hoặc chỉ bằng
`--binary PATH`. Bước kiểm tra chép tạm binary vào /opt để user của service chạy
được cả khi mã nguồn nằm trong /root.

```sh
# Install the binary and start the service on the compute.
sudo ./install.sh --systemd
```

**Docker** cần image có sẵn trên máy. Build bằng lệnh dưới, hoặc pull image trước rồi truyền
`--image REPOSITORY:TAG`. Image phải hỗ trợ `--check-config`. Host không cần có binary
của exporter. Build qua proxy thì xem [hướng dẫn Docker](docs/vi/install-docker.md#build-qua-proxy).

```bash
# Without Ceph
sudo docker build --network=host -f docker/Dockerfile -t prometheus-libvirt-exporter:local .
# With the Ceph tools
sudo docker build --network=host -f docker/Dockerfile --target ceph -t prometheus-libvirt-exporter:local-ceph .
```

```sh
# Start one container with host networking and the read-only socket.
sudo ./install.sh --docker
```

Cả hai image đều có [health check](docs/vi/install-docker.md#health-check-của-docker).
Chạy `sudo docker ps` để xem trạng thái. Cứ 30 giây container thử cổng web và hỏi
hostname từ libvirt. Nó không lấy số liệu VM và không chạy lệnh RBD. Khi có
`--web-config`, installer chuyển phần thử web sang kết nối TCP.

**Chỉ kiểm tra quyền, không khởi động service.** Thêm `--check-only` vào lệnh đã
chọn. Script chạy binary mới hoặc một container tạm và không mở cổng nào. Nếu
cách cài cần tài khoản trên host thì tạo trước. Khi cài thật, installer kiểm tra
lại lần nữa.

| Cách triển khai | Lệnh kiểm tra khi chỉ dùng libvirt |
| --- | --- |
| Systemd | `sudo ./install.sh --systemd --check-only` |
| Docker với image trên máy | `sudo ./install.sh --docker --image "$image" --check-only` |

Với Docker, đặt biến `image` thành tag hoặc digest trên máy trước. Với Ceph, thêm
`--ceph-config /etc/libvirt-exporter/clusters.yml` vào cả lệnh kiểm tra và lệnh
cài. Khi có file đó mà không có `--image`, script chọn
`prometheus-libvirt-exporter:local-ceph`. Các file cần có xem ở
[cài systemd](docs/vi/install-systemd.md#cách-a-systemd) hoặc
[cài Docker](docs/vi/install-docker.md#cách-b-docker).

- `--runtime host|docker|podman` chỉ nơi **libvirt** đang chạy. Ví dụ
  `--docker --runtime podman` chạy exporter bằng Docker và tìm libvirt của Kolla
  trong Podman. Tên khác mặc định thì đổi bằng `--container nova_libvirt` hoặc
  `--socket /run/libvirt/libvirt-sock-ro`.
- Kiểm tra [UID/GID của Kolla](docs/vi/install-systemd.md#2-chọn-tài-khoản-chạy-service)
  trước khi cài. Libvirt phải nhận ra cả hai số. Nếu có ánh xạ user namespace thì
  tự kiểm tra ánh xạ đó. Muốn chỉ định cặp số thì dùng `--uid N --gid N` cùng
  nhau, Docker nhận thẳng cặp này. Cần chọn tài khoản trên host thì dùng
  `--user NAME`. Script không bao giờ đổi UID/GID đang có hay luật Polkit. Tài
  khoản hoặc nhóm vừa tạo vẫn còn lại nếu kiểm tra thất bại.
- Thêm `--web-config /etc/libvirt-exporter/web.yml` để bật
  [TLS hoặc mật khẩu](docs/vi/web-config.md). Khi có một trong hai file cấu hình,
  Docker mount cả thư mục /etc/libvirt-exporter ở chế độ chỉ đọc. Đặt mọi file
  liên quan vào đó và đừng để bí mật khác trong thư mục này.
- Chạy lại [`--systemd`](docs/vi/install-systemd.md#nâng-cấp-service-systemd-đang-có)
  để nâng cấp binary trong /opt. Script giữ nguyên unit và tham số, lưu bản cũ và
  tự khôi phục nếu khởi động hoặc kiểm tra thất bại. Bỏ các cờ cấu hình thì dùng
  lại thiết lập của unit. Container Docker đang có thì phải nâng cấp thủ công.
- Script kiểm tra cổng đang nghe và thử lấy số liệu qua HTTP. Khi có web config,
  nó chỉ kiểm tra cổng. Số liệu qua mật khẩu thì bạn tự kiểm tra.

Muốn thử thẳng binary đã cài, dùng đúng các cờ của service.

```sh
sudo -u libvirt-exporter /opt/prometheus-libvirt-exporter/prometheus-libvirt-exporter \
  --check-config --libvirt.uri=/run/libvirt/libvirt-sock-ro
```

`--check-config` chạy xong thì thoát, không mở cổng. Nó kiểm cấu hình web, kết
nối libvirt và liệt kê VM. Khi bật Ceph, nó kiểm thêm file cấu hình, keyring đã
khai, monitor, và chạy `rbd info` trên tối đa một đĩa đang dùng của mỗi cụm.
Có lỗi thì mã thoát khác 0. Nếu chưa có đĩa nào phù hợp, hãy kiểm lại sau khi gắn
đĩa. Bước này không chạy `rbd du`, nên sau khi khởi động vẫn cần kiểm số liệu
đầy đủ và phần Ceph.

## Mật khẩu và TLS

Dùng [`--web.config.file`](docs/vi/web-config.md) với cùng định dạng cấu hình web
của Node Exporter. Cấu hình này bảo vệ cả trang chủ và số liệu, kể cả khi đổi
`--web.telemetry-path`. Không có cờ này thì endpoint vẫn là HTTP không mật khẩu.

## Tình trạng thu thập

Bốn số liệu `libvirt_exporter_*` được giải thích ở mục [Số liệu](#số-liệu).

Mỗi lần scrape, exporter đọc hostname một lần, rồi lấy trạng thái, CPU, RAM,
mạng và đĩa bằng hai truy vấn gộp chạy song song. Kết quả được ghép theo UUID và
tên thiết bị. Truy vấn gộp hỏng thì exporter hỏi riêng từng VM. Số nào thiếu hoặc
không được hỗ trợ thì bỏ qua. Truy vấn gộp lấy thời gian CPU theo nano giây từ
domstats. XML của VM được đọc lại mỗi lần scrape để bắt kịp thay đổi metadata.
So `libvirt_domains_number` với số dòng trạng thái VM để phát hiện VM bị sót.
Phần RBD cần kiểm riêng. Mỗi lần scrape đóng kết nối libvirt chậm nhất sau
30 giây.

Nếu tiến trình QEMU của một VM không trả lời, exporter vẫn thu thập các VM khác.
Lần scrape đầu chờ truy vấn gộp khoảng 4 giây, cộng 20 ms mỗi VM, và 2 giây cho VM
bị treo. Các lần sau bỏ qua VM đó và thử lại mỗi phút. Trong lúc này
`libvirt_exporter_scrape_success` bằng 0 và log ghi tên VM, cho tới khi libvirt
đọc được đủ số liệu của nó. Nhiều VM treo cùng lúc thì vài lần scrape đầu có thể
lâu hơn và thiếu nhiều số liệu hơn.

Thời gian chờ HTTP và giới hạn số yêu cầu xem ở
[thiết lập web server](docs/vi/web-config.md#thiết-lập-web-server). Trong
Prometheus, đặt scrape timeout nhỏ hơn scrape interval. Mô tả trạng thái paused
không còn mặc định là do người dùng yêu cầu.

## Tốc độ swap trong máy ảo

Dùng hai bộ đếm cộng dồn để tính tốc độ swap theo byte/giây.

```promql
rate(libvirt_domain_stat_memory_swap_in_bytes_total[5m])
rate(libvirt_domain_stat_memory_swap_out_bytes_total[5m])
```

Hai bộ đếm dùng cùng bộ nhãn VM. Các gauge cũ kết thúc bằng `_bytes` vẫn còn cho
dashboard cũ. Mỗi chiều chỉ chọn một số liệu để không cộng hai lần. Máy ảo không
báo số này thì sẽ không có dòng nào. Sau khi nâng cấp, chờ ít nhất hai lần scrape
rồi mới đổi câu truy vấn.

## Thu thập Ceph RBD (tuỳ chọn)

Mỗi compute chạy một exporter. Chọn [cài trên host](docs/vi/install-systemd.md#cách-a-systemd),
[chạy bằng Docker](docs/vi/install-docker.md#cách-b-docker) hoặc
[nâng cấp service đang có](docs/vi/install-systemd.md#nâng-cấp-service-systemd-đang-có).
Mỗi hướng dẫn có sẵn phần kiểm tra.

Phần Ceph là tuỳ chọn, chạy song song với số liệu VM và không cài gì trong máy
ảo. Exporter cần một client Ceph chỉ đọc, keyring của nó và công cụ dòng lệnh của
Ceph. Với systemd, cài `ceph-common` trên host. Với Docker, build target `ceph`.
Image mặc định (scratch) không có công cụ Ceph.

| Cách build image | Kết quả |
| --- | --- |
| [Gói của bản phân phối](docs/vi/install-docker.md#gói-của-bản-phân-phối) | Mặc định là Squid từ Ubuntu 24.04. Muốn dòng khác thì đổi `BASE_IMAGE`. |
| [Ceph chính thức](docs/vi/install-docker.md#ceph-chính-thức) | `--build-arg CEPH_VERSION=20.2.6` lấy đúng bản đó từ `download.ceph.com`. |

**Chỉ dành cho bản cài một cụm có từ trước.** Ví dụ dưới chạy thẳng binary. Thay
đường dẫn, client ID và pool trước khi dùng. Đã làm theo hướng dẫn YAML thì bỏ
qua ví dụ này.

```sh
./prometheus-libvirt-exporter \
  --collector.ceph-rbd \
  --ceph.conf=/etc/ceph/ceph.conf \
  --ceph.user=metrics \
  --ceph.keyring=/etc/ceph/ceph.client.metrics.keyring \
  --ceph.pools=volumes,vms \
  --ceph.refresh-interval=10m \
  --ceph.timeout=20s
```

Client ID viết không có tiền tố `client.`. Bỏ `--ceph.keyring` thì Ceph tự tìm
keyring theo mặc định. Đặt danh sách pool đúng với hệ thống của bạn. Danh sách
rỗng nghĩa là mọi pool mà client đọc được.

**YAML dùng được cho một hoặc nhiều cụm.** Truyền cùng lúc `--collector.ceph-rbd`
và `--ceph.config.file=/etc/libvirt-exporter/clusters.yml`, đồng thời bỏ các cờ
Ceph riêng lẻ ở trên. Exporter dùng `ceph-conf` đọc monitor từ từng file cấu
hình, trừ khi bạn khai `monitors`. Xem
[cách ghép đĩa với cụm](docs/vi/rbd-metrics.md#ghép-đĩa-với-cụm-thế-nào).
Chỉ tính VM đang chạy có đĩa RBD dạng `pool/image`.

## Số liệu

Dùng tên đầy đủ dưới đây trong PromQL. Cột Nhãn viết tắt như sau.

- **Host** gồm `host`.
- **VM** gồm `host`, `domain`, `instanceName`, `instanceId`, `flavorName`,
  `userName`, `userId`, `projectName` và `projectId`.
- **Đĩa** là VM thêm `source_file` và `target_device`. `source_file` chỉ có giá
  trị với đĩa dạng file, còn đĩa RBD, đĩa mạng khác và block device thì rỗng. Hãy
  dùng `instanceId` cùng `target_device`.
- **NIC** là VM thêm `source_bridge` và `target_device`.
- **Đĩa RBD** gồm `host`, `domain`, `instanceName`, `instanceId`, `projectName`,
  `projectId`, `target_device`, `pool` và `image`.
- **Lượt quét RBD** gồm `host`. Chế độ YAML thêm `ceph_cluster` cho cả
  **Lượt quét RBD** và **Đĩa RBD**. Lỗi ghép cụm luôn tính chung cả host.

| Số liệu | Loại | Nhãn | Ý nghĩa |
| --- | --- | --- | --- |
| `libvirt_exporter_build_info` | Gauge | `version`, `revision`, `go_version` | Luôn bằng 1. Nhãn cho biết bản build. |
| `libvirt_exporter_scrape_duration_seconds` | Gauge | Không có | Số giây thu thập số liệu libvirt. |
| `libvirt_exporter_scrape_success` | Gauge | Không có | 1 khi thu thập đủ, 0 khi thiếu hoặc hỏng. |
| `libvirt_exporter_scrape_errors` | Gauge | Không có | Số thao tác hỏng trong lần scrape này, không tính truy vấn gộp hỏng nhưng đã lấy lại được. |
| `libvirt_up` | Gauge | Host | 1 khi đọc được hostname từ libvirt. Không đọc được thì không có dòng này. |
| `libvirt_domains_number` | Gauge | Host | Số VM libvirt liệt kê. |
| `libvirt_domain_state_code` | Gauge | VM + `stateDesc` | Mã trạng thái của libvirt kèm mô tả. |
| `libvirt_domain_info_virtual_cpus` | Gauge | VM | Số vCPU. |
| `libvirt_domain_info_cpu_time_seconds_total` | Counter | VM | Số giây CPU cả VM đã dùng. |
| `libvirt_domain_vcpu_time_seconds_total` | Counter | VM + `vcpu` | Số giây vCPU được chạy. |
| `libvirt_domain_vcpu_wait_seconds_total` | Counter | VM + `vcpu` | Số giây vCPU muốn chạy nhưng host đang chạy việc khác. |
| `libvirt_domain_vcpu_delay_seconds_total` | Counter | VM + `vcpu` | Số giây chờ trong hàng đợi CPU của host. |
| `libvirt_domain_info_maximum_memory_bytes` | Gauge | VM | RAM tối đa cấp cho VM, theo byte. |
| `libvirt_domain_info_memory_usage_bytes` | Gauge | VM | RAM hiện cấp cho VM, theo byte, gồm cả phần máy ảo đang để trống. |
| `libvirt_domain_stat_memory_unused_bytes` | Gauge | VM | RAM trống trong máy ảo, theo byte. |
| `libvirt_domain_stat_memory_available_bytes` | Gauge | VM | Tổng RAM hệ điều hành trong máy ảo nhìn thấy, theo byte. |
| `libvirt_domain_stat_memory_usable_bytes` | Gauge | VM | RAM balloon lấy lại được mà máy ảo không phải swap, theo byte. |
| `libvirt_domain_stat_memory_rss_bytes` | Gauge | VM | RAM thật mà tiến trình của VM chiếm trên host, theo byte. |
| `libvirt_domain_stat_memory_disk_caches_bytes` | Gauge | VM | Cache đĩa trong máy ảo có thể giải phóng, theo byte. |
| `libvirt_domain_stat_memory_swap_in_bytes_total` | Counter | VM | Số byte đọc từ swap trong máy ảo. |
| `libvirt_domain_stat_memory_swap_in_bytes` | Gauge | VM | Gauge cũ của cùng giá trị cộng dồn. Tính tốc độ thì dùng bản `_total`. |
| `libvirt_domain_stat_memory_swap_out_bytes_total` | Counter | VM | Số byte ghi ra swap trong máy ảo. |
| `libvirt_domain_stat_memory_swap_out_bytes` | Gauge | VM | Gauge cũ của cùng giá trị cộng dồn. Tính tốc độ thì dùng bản `_total`. |
| `libvirt_domain_block_stats_read_bytes_total` | Counter | Đĩa | Số byte đọc từ đĩa. |
| `libvirt_domain_block_stats_read_requests_total` | Counter | Đĩa | Số yêu cầu đọc. |
| `libvirt_domain_block_stats_write_bytes_total` | Counter | Đĩa | Số byte ghi xuống đĩa. |
| `libvirt_domain_block_stats_write_requests_total` | Counter | Đĩa | Số yêu cầu ghi. |
| `libvirt_domain_rbd_used_bytes` | Gauge | Đĩa RBD | Dung lượng image chiếm, gồm cả snapshot, chưa nhân số bản sao. Lấy từ `used_size` của `rbd du --merge-snapshots`. |
| `libvirt_domain_rbd_provisioned_bytes` | Gauge | Đĩa RBD | Dung lượng image khai báo. Exporter kiểm `provisioned_size` của `rbd du` khớp với `size` của `rbd info`. |
| `libvirt_domain_rbd_snapshot_count` | Gauge | Đĩa RBD | Số snapshot của image theo `rbd info`. Dung lượng của chúng đã nằm trong `used_bytes`. |
| `libvirt_domain_rbd_collector_disks` | Gauge | Lượt quét RBD | Số đĩa RBD đang dùng tìm thấy trước khi lọc theo pool và fast-diff. Gồm cả đĩa đọc được, bị bỏ qua và bị lỗi. Chế độ YAML chỉ đếm đĩa thuộc cụm này. |
| `libvirt_domain_rbd_collector_skipped` | Gauge | Lượt quét RBD | Số đĩa bị bỏ qua vì ngoài danh sách pool, tên nguồn không hỗ trợ, thiếu `fast-diff` hoặc image có cờ. Exporter tránh kiểu quét toàn bộ tốn kém. |
| `libvirt_domain_rbd_collector_errors` | Gauge | Lượt quét RBD | Số truy vấn hỏng: sai quyền, quá giờ, dữ liệu image không khớp. Mỗi đĩa lỗi đếm một lần, kể cả khi log lặp đã bị ẩn. Bằng 0 cũng có thể vì mọi đĩa đều bị bỏ qua. |
| `libvirt_domain_rbd_last_update_timestamp_seconds` | Gauge | Lượt quét RBD | Lúc quét xong, kể cả khi mọi truy vấn đều hỏng. Chưa có trước khi lượt quét đầu xong. Xem kèm số lỗi và số bỏ qua. |
| `libvirt_domain_rbd_routing_errors` | Gauge | Host | Số đĩa trên host có monitor bị thiếu, lạ hoặc lẫn nhiều cụm trong lần scrape này. Chỉ có ở chế độ YAML. Các đĩa này không vào lượt quét của cụm nào. |
| `libvirt_domain_interface_stats_receive_bytes_total` | Counter | NIC | Số byte nhận. |
| `libvirt_domain_interface_stats_receive_packets_total` | Counter | NIC | Số gói nhận. |
| `libvirt_domain_interface_stats_receive_errors_total` | Counter | NIC | Số lỗi khi nhận. |
| `libvirt_domain_interface_stats_receive_drops_total` | Counter | NIC | Số gói nhận bị bỏ. |
| `libvirt_domain_interface_stats_transmit_bytes_total` | Counter | NIC | Số byte gửi. |
| `libvirt_domain_interface_stats_transmit_packets_total` | Counter | NIC | Số gói gửi. |
| `libvirt_domain_interface_stats_transmit_errors_total` | Counter | NIC | Số lỗi khi gửi. |
| `libvirt_domain_interface_stats_transmit_drops_total` | Counter | NIC | Số gói gửi bị bỏ. |

Tám số `libvirt_domain_rbd_*` là gauge, đọc thẳng trong PromQL. Giá trị có thể
giảm giữa hai lượt quét. Xem [hướng dẫn số liệu Ceph](docs/vi/rbd-metrics.md#số-liệu-rbd)
về dung lượng, độ mới của dữ liệu và
[truy vấn image dùng chung](docs/vi/rbd-metrics.md#gib-đã-dùng-theo-pool-image-dùng-chung-chỉ-tính-một-lần).

## Ví dụ

Chạy trên compute khi exporter nghe HTTP. Dùng HTTPS thì theo
[cách kiểm tra có mật khẩu](docs/vi/web-config.md#phía-exporter).

```sh
curl -fsS http://127.0.0.1:9000/metrics | grep -E '^libvirt_(exporter_scrape_success |domains_number\{|domain_rbd_collector_disks\{)'
```

Kết quả mẫu của một compute có hai VM và ba đĩa RBD, sau khi quét xong lượt đầu.

```text
libvirt_exporter_scrape_success 1
libvirt_domains_number{host="compute01.example.org"} 2
libvirt_domain_rbd_collector_disks{ceph_cluster="primary",host="compute01.example.org"} 3
```

Dòng đầu cho biết thu thập libvirt thành công. Dòng cuối là số đĩa tìm thấy.
[Kiểm tra dung lượng RBD](docs/vi/rbd-metrics.md#kiểm-tra-thu-thập) là bước riêng.
Không bật Ceph thì không có dòng cuối.

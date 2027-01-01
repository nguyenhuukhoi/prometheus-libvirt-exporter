# Số liệu RBD, truy vấn và chu kỳ quét

[English](../rbd-metrics.md) | **Tiếng Việt**

## Số liệu RBD

Cả tám số `libvirt_domain_rbd_*` là **gauge**, đọc thẳng giá trị trong PromQL. Số lỗi và
số bỏ qua cũng có thể giảm ở lượt quét sau, nên đừng dùng `rate()` hay `increase()`.

Exporter giữ kết quả lượt quét gần nhất của từng cụm trong RAM. Khởi động lại tiến trình
hoặc container là mất. Không cần thư mục cache hay volume Docker. Các mẫu Prometheus đã
lưu vẫn còn theo thời gian lưu trữ của Prometheus.

Lần scrape đầu sau khi khởi động sẽ bắt đầu một lượt quét chạy nền. Trong lúc quét,
scrape trả kết quả cũ nếu có. Lượt quét xong thì thay toàn bộ kết quả cũ, kể cả khi vài
đĩa lỗi. Riêng `libvirt_domain_rbd_routing_errors` được tính lại mỗi lần scrape. Xem
[ví dụ scrape 30 giây](#chu-kỳ-quét-hoạt-động-thế-nào).

### Dung lượng đĩa

Mỗi truy vấn thành công cho đủ ba gauge của một đĩa RBD đang gắn. Đĩa bị bỏ qua hoặc
truy vấn hỏng thì lượt quét đó **không có số nào trong ba số** cho đĩa ấy. Trên dashboard
đừng thay chỗ thiếu bằng 0.

#### `libvirt_domain_rbd_used_bytes`

**Số byte image chiếm, gồm cả snapshot.** Exporter đọc `used_size` từ
`rbd du --merge-snapshots`. Chia cho `1024^3` để ra GiB. Số này chưa nhân số bản sao. Nó có
thể khác `df` trong máy ảo, vì Ceph đo phần lưu trữ đã cấp còn máy ảo đo filesystem của
nó. Bằng 0 nghĩa là Ceph trả về 0 byte.

#### `libvirt_domain_rbd_provisioned_bytes`

**Dung lượng khai báo của image, theo byte.** Exporter kiểm `provisioned_size` của `rbd du`
khớp với `size` của `rbd info`. Ví dụ VM thấy đĩa 100 GiB nhưng trên Ceph mới dùng 35 GiB
thì số này là 100 GiB, còn `used_bytes` là 35 GiB, cả hai ghi theo byte. Lấy hiệu hai số
không ra dung lượng trống trong máy ảo.

#### `libvirt_domain_rbd_snapshot_count`

**Số snapshot của image**, lấy từ `snapshot_count` của `rbd info`. Bằng `3` là có ba
snapshot, không cho biết từng cái nặng bao nhiêu. Dung lượng snapshot đã nằm trong
`used_bytes`. Snapshot giữ lại dữ liệu cũ nên tỉ lệ sử dụng có thể vượt 100%.

### Tình trạng thu thập và độ mới

Bốn gauge tiếp theo mô tả một lượt quét đã xong trên một compute. Chế độ YAML tính riêng
từng cụm. Một đĩa gắn vào hai VM được tính hai lần. VM đã tắt, image không gắn vào đâu và
đĩa cục bộ không nằm trong lượt quét.

#### `libvirt_domain_rbd_collector_disks`

**Số đĩa RBD đang gắn, đếm trước khi lọc.** Gồm cả đĩa đọc được, bị bỏ qua và bị lỗi. Chế
độ YAML chỉ tính đĩa được ghép vào cụm này. Bằng 0 nghĩa là lượt quét không có đĩa nào của
cụm đó. Nếu đáng ra phải có thì xem lỗi ghép cụm.

#### `libvirt_domain_rbd_collector_errors`

**Số đĩa truy vấn hỏng.** Mỗi đĩa đếm một lần, kể cả khi log lặp đã bị ẩn. Ví dụ không đọc
được keyring, quá giờ, JSON sai, hoặc ID hay dung lượng image khác nhau giữa `rbd info` và
`rbd du`. Nếu `rbd info` quá giờ ba lần liên tiếp trên một pool, các đĩa còn lại của pool đó
được tính là lỗi mà không hỏi nữa, rồi chuyển sang pool khác. Khác 0 thì xem log để biết
cụm và image nào. Bằng 0 cũng có thể vì mọi đĩa đều bị bỏ qua.

#### `libvirt_domain_rbd_collector_skipped`

**Số đĩa cố ý không tính dung lượng.** Exporter bỏ qua pool ngoài danh sách, tên nguồn
không hỗ trợ, image thiếu `fast-diff` và image có `flags` trong `rbd info`, để tránh kiểu
quét toàn bộ tốn kém. Số này lạ thì kiểm danh sách pool, nguồn dạng `pool/image`, features
và flags. Đĩa bị bỏ qua không làm tăng `collector_errors`.

#### `libvirt_domain_rbd_last_update_timestamp_seconds`

**Thời điểm quét xong, tính theo giây Unix.** Nó vẫn tăng khi một phần hay toàn bộ truy
vấn hỏng. Trước khi lượt quét đầu xong thì chưa có số này. Muốn biết kết quả đã cũ bao
nhiêu giây, dùng

```promql
time() - libvirt_domain_rbd_last_update_timestamp_seconds
```

Ra `120` nghĩa là quét xong cách đây hai phút. So số này với chu kỳ quét, chu kỳ scrape và
thời gian quét. Kết quả có đủ hay không thì phải xem thêm số lỗi và số bỏ qua.

#### `libvirt_domain_rbd_routing_errors`

**Số đĩa đang gắn không xếp được vào đúng một cụm Ceph trong lần scrape này.** Số này tính
chung cả host và chỉ có ở chế độ YAML. Nguyên nhân là monitor bị thiếu, lạ hoặc lẫn nhiều
cụm. Hãy so tên và cổng monitor trong XML của VM với cấu hình. Đĩa chưa xếp được không vào
lượt quét của cụm nào, nên không làm tăng số đĩa, số bỏ qua hay số lỗi.

### Ví dụ một lượt quét thiếu

Giả sử lượt quét gần nhất trên `compute01.example.org` cho cụm `primary` tìm thấy 12 đĩa.
Hai đĩa bị loại vì ngoài danh sách pool, một đĩa bị từ chối quyền. Vậy lượt quét có dung
lượng của **9 đĩa**.

| Số liệu | Giá trị ví dụ | Ý nghĩa |
| --- | ---: | --- |
| `libvirt_domain_rbd_collector_disks` | 12 | Số đĩa đưa vào lượt quét của cụm |
| `libvirt_domain_rbd_collector_skipped` | 2 | Bị loại theo cấu hình hoặc tính năng image |
| `libvirt_domain_rbd_collector_errors` | 1 | Truy vấn hỏng |

Biểu thức này đếm số đĩa lấy được trong lượt quét.

```promql
libvirt_domain_rbd_collector_disks
  - libvirt_domain_rbd_collector_skipped
  - libvirt_domain_rbd_collector_errors
```

Lỗi ghép cụm phải xem riêng vì nó nói về lần scrape hiện tại. Đĩa gỡ ra sau lượt quét có
thể biến mất khỏi số liệu dung lượng trước khi các số đếm của lượt quét được cập nhật.

## Nhãn của số liệu RBD

Dùng đúng tên và đúng chữ hoa, chữ thường trong PromQL và Grafana. Cả tám số đều là gauge.
Bảng dưới là nhãn do exporter tạo, chưa tính nhãn Prometheus thêm như `job` và `instance`.

| Số liệu | Một dòng cho biết | Nhãn |
| --- | --- | --- |
| `libvirt_domain_rbd_used_bytes` | Dung lượng RBD gồm snapshot, chưa nhân số bản sao | Nhãn đĩa bên dưới |
| `libvirt_domain_rbd_provisioned_bytes` | Dung lượng khai báo của image | Nhãn đĩa bên dưới |
| `libvirt_domain_rbd_snapshot_count` | Số snapshot của image | Nhãn đĩa bên dưới |
| `libvirt_domain_rbd_collector_disks` | Số đĩa RBD đang gắn, trước khi lọc pool và fast-diff | `host`, thêm `ceph_cluster` nếu dùng YAML |
| `libvirt_domain_rbd_collector_errors` | Số đĩa truy vấn hỏng trong lượt quét gần nhất | `host`, thêm `ceph_cluster` nếu dùng YAML |
| `libvirt_domain_rbd_collector_skipped` | Số đĩa bị lọc hoặc không dùng được fast-diff | `host`, thêm `ceph_cluster` nếu dùng YAML |
| `libvirt_domain_rbd_last_update_timestamp_seconds` | Lúc quét xong lần gần nhất, kể cả có lỗi | `host`, thêm `ceph_cluster` nếu dùng YAML |
| `libvirt_domain_rbd_routing_errors` | Số đĩa mà monitor không khớp đúng một cụm trong lần scrape này | Chỉ `host`, chỉ có khi dùng YAML |

### Nhãn đĩa

Mỗi dòng ứng với một đĩa gắn vào một VM đang chạy. Một image gắn vào hai VM có thể cho hai
dòng. Tên image có thể trùng nhau ở pool hoặc cụm khác.

| Nhãn | Ví dụ | Ý nghĩa và cách dùng |
| --- | --- | --- |
| `host` | `compute01.example.org` | Hostname của compute theo libvirt. Dùng để biết VM nằm ở máy nào. |
| `domain` | `instance-0000002a` | Tên VM trong libvirt, dùng với `virsh`. |
| `instanceId` | `00000000-0000-4000-8000-000000000002` | UUID của VM trên OpenStack. Nên lọc theo nhãn này. |
| `instanceName` | `web-01` | Tên hiển thị của VM trong Nova. Có thể trùng. |
| `projectId` | `00000000000040008000000000000003` | UUID của project sở hữu VM. Nên cộng theo nhãn này. |
| `projectName` | `example-project` | Tên project trong metadata của Nova. |
| `target_device` | `vda` | Tên đĩa trong XML của VM. Ghép với `instanceId` để chọn đúng một đĩa. |
| `pool` | `volumes` | Pool Ceph, phần đầu của nguồn RBD. |
| `image` | `volume-00000000-0000-4000-8000-000000000001` | Tên image, không kèm pool. Image khác có thể đặt tên kiểu khác. |
| `ceph_cluster` | `primary` | Giá trị `clusters[].name` trong YAML. Có cả khi YAML chỉ có một cụm. Không có khi dùng các cờ một cụm. |

VM không thuộc OpenStack thì các trường metadata Nova có thể rỗng. Nhãn `instance` của
Prometheus thường là địa chỉ scrape, muốn chỉ VM thì dùng `instanceId`. Image trên Ceph và
filesystem trong máy ảo là hai phép đo khác nhau. Các số này không cho biết dung lượng
trống trong máy ảo.

### Tìm một image hoặc VM trong Prometheus

Nếu log ghi `ceph_cluster=primary` và
`image=volumes/volume-00000000-0000-4000-8000-000000000001` thì tách giá trị ở dấu gạch
chéo. Truy vấn này trả GiB của từng đĩa gắn.

```promql
libvirt_domain_rbd_used_bytes{
  ceph_cluster="primary",
  pool="volumes",
  image="volume-00000000-0000-4000-8000-000000000001"
} / 1024^3
```

Với một VM, xem GiB theo đĩa và cụm. Thay bằng UUID của VM.

```promql
sum by (instanceId, instanceName, target_device, ceph_cluster, pool, image) (
  libvirt_domain_rbd_used_bytes{job="libvirt",instanceId="00000000-0000-4000-8000-000000000002"}
) / 1024^3
```

Đĩa lỗi hoặc bị bỏ qua không có số dung lượng trong lượt quét. Hãy xem số lỗi của cùng
compute và cụm. Đừng thêm `image`, `pool` hay `instanceId` vào truy vấn này, vì số lỗi không
có các nhãn đó và sẽ không ra kết quả.

```promql
libvirt_domain_rbd_collector_errors{host="compute01.example.org",ceph_cluster="primary"}
```

## Kiểm tra thu thập

Dung lượng RBD là phần lưu trữ cấp cho các image gắn vào VM đang chạy, gồm cả snapshot và
chưa nhân số bản sao. Tỉ lệ có thể vượt 100%. Cảnh báo đầy đĩa thì dùng số liệu filesystem
trong máy ảo. Volume chưa gắn và VM đã tắt không có trong số liệu này.

Với Kolla, chọn một VM đang chạy và xem đĩa của nó. Thay bằng tên VM thật. Lệnh kiểm này
dùng được cho cả hai cách cài.

```sh
sudo docker exec nova_libvirt virsh -r list
sudo docker exec nova_libvirt virsh -r domblklist instance-00000001 --details
sudo docker exec nova_libvirt virsh -r dumpxml instance-00000001 | grep -A6 "protocol='rbd'"
```

Nguồn dạng `volumes/volume-UUID` cho biết pool và image. Xem cả địa chỉ và cổng monitor
bên trong. Chỉ hỗ trợ dạng `pool/image`. Image nằm trong namespace sẽ bị bỏ qua.

Cả hai cách cài bằng installer đều chạy `--check-config` trước khi khởi động. Bước này thử
`rbd info` trên tối đa một image đang dùng của mỗi cụm. Có cảnh báo về quyền đọc image thì
cụm đó vẫn cần kiểm thêm. Bước này không chạy `rbd du`. Khi khởi động, installer kiểm cổng
và thử lấy số liệu qua HTTP. Có `--web-config` thì chỉ kiểm cổng, số liệu qua mật khẩu phải
tự kiểm.

Các lệnh dưới dùng loopback vì ví dụ cài đặt nghe trên mọi card mạng (`:9000`). Chỉ nghe IP
quản trị thì thay bằng IP đó. Bật HTTPS và mật khẩu thì chỉnh curl cho phù hợp. Lần scrape
đầu thành công sẽ khởi động lượt quét nền. Quét xong thì gọi lại số liệu.

```sh
curl --noproxy '*' -fsS http://127.0.0.1:9000/-/ready
curl --noproxy '*' -fsS http://127.0.0.1:9000/metrics | grep '^libvirt_exporter_scrape_success'
curl --noproxy '*' -fsS http://127.0.0.1:9000/metrics | grep '^libvirt_domain_rbd_'
```

| Kiểm tra | Kết quả mong đợi |
| --- | --- |
| `libvirt_exporter_scrape_success` | 1 khi lấy đủ số liệu libvirt |
| `libvirt_domain_rbd_routing_errors` | 0 trên host |
| `libvirt_domain_rbd_collector_disks` | Số đĩa RBD đang gắn thuộc cụm này |
| `libvirt_domain_rbd_collector_errors` | 0 khi mọi truy vấn đều thành công |
| `libvirt_domain_rbd_collector_skipped` | Khác 0 thì kiểm pool bị loại, nguồn không hỗ trợ và fast-diff thiếu hoặc không hợp lệ |
| `libvirt_domain_rbd_used_bytes` | Mỗi đĩa truy vấn được có một dòng |
| `libvirt_domain_rbd_last_update_timestamp_seconds` | Thời điểm gần đây cho từng cụm, kể cả lượt quét thiếu |

Tìm thấy đĩa chưa có nghĩa là lấy được dung lượng. Nếu mọi đĩa đều bị bỏ qua thì số lỗi
bằng 0 mà vẫn không có dòng dung lượng nào. Mỗi cụm chỉ có một lượt quét chạy tại một thời
điểm. Mặc định hai lần bắt đầu quét cách nhau ít nhất 10 phút và mỗi lệnh tối đa 20 giây.
Không có scrape thì không có lượt quét mới.

So một image thật với [lệnh của Ceph](https://docs.ceph.com/en/squid/man/8/rbd/). Chọn
**một** lệnh dưới đây, trong cùng cửa sổ Bash trên compute.

**Systemd** dùng tài khoản của service và client Ceph trên host.

```bash
runner=(sudo -u libvirt-exporter rbd)
```

**Docker** dùng container exporter đang chạy và client Ceph trong đó.

```bash
runner=(sudo docker exec prometheus-libvirt-exporter rbd)
```

**Cách nào cũng vậy**, đặt `disk` là nguồn RBD thật lấy từ `domblklist`. Giữ biến `image`
cho image Docker. Chép `conf`, `user` và `keyring` từ đúng cụm trong `clusters.yml`. Ví dụ
dùng monitor tự tìm. Nếu khai monitor thì thay `mon_args=()` bằng danh sách của bạn, ví dụ
`mon_args=(-m 'v2:192.0.2.11:3300,192.0.2.11:6789')`. Lỗi của Ceph có thể chứa key, đừng
chia sẻ nguyên văn.

```bash
disk=volumes/volume-UUID
conf=/etc/libvirt-exporter/ceph/primary.conf
client=libvirt-exporter
keyring=/etc/libvirt-exporter/ceph/primary.client.libvirt-exporter.keyring
mon_args=()
rbd_read() {
  "${runner[@]}" --conf "$conf" --id "$client" --keyring "$keyring" \
    "${mon_args[@]}" "$@"
}
rbd_read info "$disk" --format json
```

Chỉ làm tiếp khi `features` có `fast-diff` và `flags` rỗng. Nếu không, exporter sẽ bỏ qua
đĩa để tránh quét toàn bộ tốn kém.

```bash
rbd_read du "$disk" --format json --merge-snapshots
```

So `used_size` theo byte với `libvirt_domain_rbd_used_bytes` của cùng host, cụm, pool và
image. VM có thể ghi thêm dữ liệu giữa lượt quét và lúc bạn kiểm.

## Prometheus và dashboard

Trên máy Prometheus, giữ job scrape libvirt đang có nếu địa chỉ và cổng không đổi. Job mới
thì dùng địa chỉ quản trị của compute và cổng thật. Chỉ cho máy Prometheus truy cập.

Từ máy Prometheus, thay `compute01.example.org` bằng IP quản trị hoặc tên DNS của compute
và thử đường mạng. Dùng HTTPS thì xem [thiết lập TLS và mật khẩu](web-config.md).

```sh
curl --noproxy '*' -fsS http://compute01.example.org:9000/metrics | grep '^libvirt_exporter_scrape_success 1$'
```

Target `127.0.0.1:9000` sẽ trỏ về chính máy Prometheus. Trong job hãy dùng địa chỉ vừa thử
được.

```yaml
scrape_configs:
  - job_name: libvirt
    scrape_interval: 30s
    static_configs:
      - targets: ['compute01.example.org:9000']
```

Thay `libvirt` trong các biểu thức bằng tên job của bạn. So cùng pool, image và host với kết
quả dòng lệnh trong một chu kỳ quét. Danh sách số liệu và nhãn ở
[bảng nhãn](#nhãn-của-số-liệu-rbd).

### Panel Grafana

Chọn nguồn dữ liệu Prometheus trong Grafana. Dùng các truy vấn dưới cho panel dung lượng đĩa
và tình trạng thu thập.

#### Phần trăm sử dụng của từng đĩa

```promql
100 * libvirt_domain_rbd_used_bytes{job="libvirt"}
  / (libvirt_domain_rbd_provisioned_bytes{job="libvirt"} > 0)
```

#### GiB đã dùng theo pool, image dùng chung chỉ tính một lần

Truy vấn gộp theo cụm và pool. Dùng các cờ một cụm kiểu cũ thì không có nhãn `ceph_cluster`.
Khi đó hãy lọc job về một cụm, để image trùng tên ở cụm khác không bị gộp chung. Chỉnh mốc
25 phút theo chu kỳ và thời gian quét của bạn.

```promql
sum by (ceph_cluster, pool) (
  max by (ceph_cluster, pool, image) (
    libvirt_domain_rbd_used_bytes{job="libvirt"}
    and on (job, instance, ceph_cluster)
    (time() - libvirt_domain_rbd_last_update_timestamp_seconds{job="libvirt"} < 1500)
  )
) / 1024^3
```

#### Kiểm tra tình trạng thu thập

```promql
libvirt_domain_rbd_collector_errors{job="libvirt"}
  + libvirt_domain_rbd_collector_skipped{job="libvirt"}
```

Thời điểm quét gần đây vẫn có thể là lượt quét thiếu. Hãy theo dõi riêng số lỗi, số bỏ qua và
trường hợp không có thời điểm quét. Sau khi khởi động lại, chờ lượt quét đầu xong. Ví dụ dưới
tìm các target vào được nhưng chưa quét xong **cụm nào**. Có nhiều cụm thì kiểm thêm từng
`ceph_cluster`.

```promql
(up{job="libvirt"} == 1)
  unless on (job, instance)
  libvirt_domain_rbd_last_update_timestamp_seconds{job="libvirt"}
```

Nếu chuyển từ textfile collector, kiểm số liệu RBD dùng được rồi mới đổi dashboard và cảnh báo
sang job libvirt. Chuyển xong chỉ gỡ timer RBD cũ và textfile nó tạo ra, giữ các số liệu khác
của node_exporter.

## Nhiều cụm Ceph

Ví dụ một cụm và hai cụm nằm ở **bước 3** của mỗi cách cài. Đặt tên cụm giống nhau trên mọi
compute.

### Chu kỳ quét hoạt động thế nào

Prometheus scrape mỗi 30 giây thì lần nào cũng có số liệu libvirt mới, kèm kết quả lượt quét
RBD gần nhất của từng cụm. Lần scrape đầu khởi động quét cho mọi cụm khi chưa có kết quả nào.
Bảng dưới giả định mỗi lượt quét xong trong 30 giây và scrape đúng giờ.

| Giờ scrape | Số liệu RBD trả về cho mỗi cụm | Việc chạy nền |
| --- | --- | --- |
| 10:00:00 | Chưa có số dung lượng | Bắt đầu lượt quét đầu |
| 10:00:30 | Kết quả của lượt 10:00 | Không |
| 10:01:00 tới 10:09:30 | Vẫn kết quả đó, mỗi 30 giây | Không |
| 10:10:00 | Kết quả của lượt 10:00 | Bắt đầu lượt tiếp theo |
| 10:10:30 | Kết quả của lượt 10:10 | Không |

`refresh_interval` là khoảng cách tối thiểu giữa hai lần bắt đầu quét (mặc định `10m`). Lần
scrape tới hạn chỉ bắt đầu quét khi lượt trước đã xong. Không có scrape thì không quét.
`timeout` giới hạn từng lệnh `rbd` (mặc định `20s`). Muốn biết lượt quét gần nhất của mỗi cụm
cách đây bao nhiêu giây, dùng

```promql
time() - libvirt_domain_rbd_last_update_timestamp_seconds{job="libvirt"}
```

### Ghép đĩa với cụm thế nào

- Khi khởi động, exporter dùng `ceph-conf` đọc `mon_host` của từng client. Nó hiểu dạng v1/v2
  và địa chỉ không ghi cổng, với cổng chuẩn 6789 và 3300. Sửa YAML hoặc danh sách monitor thì
  phải khởi động lại exporter.
- Muốn tự khai monitor cho một cụm, thêm `monitors: ["192.0.2.11:6789", "192.0.2.12:6789"]`
  dưới tên cụm đó. Địa chỉ IPv6 phải đặt trong ngoặc vuông. Tên DNS và IP được coi là khác
  nhau. Danh sách rỗng, tên cụm trùng hoặc địa chỉ trùng giữa hai cụm thì exporter không khởi
  động.
- Mọi monitor trong XML của một đĩa phải thuộc cùng một cụm đã khai. Thiếu, lạ hoặc lẫn cụm thì
  tính lỗi ghép cụm và không truy vấn. Nếu hai mạng riêng dùng trùng địa chỉ monitor, mỗi
  compute chỉ khai cụm mà nó truy cập được.
- Mỗi cụm có key, kết quả và chu kỳ quét riêng. Đĩa chuyển sang cụm khác thì từ lần scrape sau
  không còn số liệu ở cụm cũ. Khi cộng số liệu, thêm `ceph_cluster` để phân biệt pool và image
  trùng tên.

[Các cờ một cụm](../../README.vi.md#thu-thập-ceph-rbd-tuỳ-chọn) vẫn dùng được cho hệ thống cũ.
Chỉ chọn các cờ đó hoặc `--ceph.config.file`. Mọi ví dụ cài đặt đều dùng YAML.

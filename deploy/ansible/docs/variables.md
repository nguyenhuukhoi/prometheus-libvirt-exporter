# Variables

**English** | [Tiếng Việt](vi/variables.md)

Every default is in [defaults/main.yml](../roles/libvirt-exporter/defaults/main.yml). The sample file is [site.example.yml](../vars/site.example.yml). Pass your file with `-e @file`.

| Variable | Default | Meaning |
|---|---|---|
| `libvirt_exporter_registry`, `_namespace`, `_tag` | empty, required | Joined with `_image_name` (`prometheus-libvirt-exporter-k`) to form the image name |
| `libvirt_exporter_image_full` | built from the variables above | Sets the complete image name directly |
| `libvirt_exporter_registry_username`, `_password` | empty | Set them when the registry refuses anonymous pulls |
| `libvirt_exporter_hosts` | `compute` | Host group in the inventory |
| `libvirt_exporter_serial` | `100%` (all) | Number of computes handled at a time, for example `1` |
| `libvirt_exporter_interface` | empty = every IP | Listen only on the IPv4 address of this interface, for example `bond0` |
| `libvirt_exporter_listen_address`, `_port` | from `_interface`, `9000` | Address and port |
| `libvirt_exporter_user` | `42472:42472` | UID:GID that runs the exporter, see below |
| `libvirt_exporter_container_name` | `prometheus_libvirt_exporter_k` | Container name. Do not use `prometheus_libvirt_exporter`, which is the name of Kolla's own exporter |
| `libvirt_exporter_config_dir` | `/etc/prometheus-libvirt-exporter` | Directory on the compute managed by the role. `destroy` deletes it |
| `libvirt_exporter_memory`, `_cpus` | empty = unlimited | For example `512m`, `1.5` |
| `libvirt_exporter_log_options` | `max-size: 50m`, `max-file: 5` | Container log limits |
| `libvirt_exporter_extra_args` | `[]` | Extra flags, for example `["--web.max-requests=10"]` |
| `libvirt_exporter_extra_volumes`, `_environment` | empty | Extra mounts and environment variables |
| `libvirt_exporter_enable_ceph` | `true` | Enables RBD collection |
| `libvirt_exporter_ceph_required` | `true` | `false`: a Ceph error only gives a warning and the exporter is still deployed, see [Deploy while Ceph does not work](deployment-guide.md#deploy-while-ceph-does-not-work) |
| `libvirt_exporter_ceph_clusters` | one cluster, `primary` | List of clusters: `name`, `conf`, `user`, `keyring`, `pools`; optional `monitors`, `refresh_interval`, `timeout` |
| `libvirt_exporter_ceph_refresh_interval`, `_ceph_timeout` | `10m`, `20s` | Defaults for every cluster |
| `libvirt_exporter_web_config`, `_web_files` | empty | `web.yml` (password, TLS) and its certificates, see [how to enable them](deployment-guide.md#enable-a-password-and-https-optional) |
| `libvirt_exporter_install_polkit_action` | `false` (the sample file sets `true`) | Installs the `org.libvirt.unix.monitor` action on computes that lack it |
| `libvirt_exporter_verify_rbd_strict` | `true` | Fails when an RBD disk cannot be scanned or belongs to an undeclared cluster |

**Registry password:** do not write it in a file that will be committed. Docker stores the login in `/root/.docker/config.json` on every compute, so use a robot account that can only pull.

**Choosing `libvirt_exporter_user`:** use the UID:GID of an account that may read libvirt metrics. The default 42472 is the `prometheus` user in the `nova_libvirt` container of OpenStack Kolla. When libvirt is installed directly on the host, create a system account on every compute and use its UID:GID:

```bash
sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin libvirt-exporter
id libvirt-exporter
```

**New computes often lack the polkit action.** In that case `precheck` stops and says so. With `libvirt_exporter_install_polkit_action: true`, any process on the host that can open the read-only socket can view VM information, which is the libvirt default. If you need stricter access, install your own policy instead.

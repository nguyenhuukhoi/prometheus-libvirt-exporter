# Protect the exporter endpoint

The exporter uses [Prometheus exporter-toolkit](https://github.com/prometheus/exporter-toolkit/blob/master/docs/web-configuration.md)
with the same `--web.config.file` option as Node Exporter. The default
without the option is unauthenticated HTTP. A configuration file must
actually specify users or require client certificates to restrict access.
All authenticated users can read all metrics. Use HTTPS for Basic Auth
because the credentials travel with every request.

## Web server settings

The exporter uses exporter-toolkit bootstrap. Run `--help` for all options
and `--version` for the build version. The default listener is `:9000`.
Repeat `--web.listen-address` for multiple listeners. They share the same
authentication settings, including the landing page and probes.

| Option | Default | Effect |
| --- | --- | --- |
| `--web.telemetry-path` | `/metrics` | Serve metrics at a custom path. Update the Prometheus job's `metrics_path` too. |
| `--web.max-requests` | `40` | Excess concurrent scrapes receive HTTP 503. Zero disables the limit. |
| `--web.disable-exporter-metrics` | off | Hide `go_*`, `process_*` and `promhttp_*`. All `libvirt_*` metrics remain available. |
| `--web.enable-pprof` | off | Enable profiling under `/debug/pprof/`. Restrict access and only enable during diagnostics. Use a non-root metrics path. |
| `--log.level` | `info` | Choose debug, info, warn or error. |
| `--log.format` | `logfmt` | Use `json` for JSON logging. Log fields differ from the previous logger. |

Both `GET /-/healthy` and `GET /-/ready` return 200 when the web server
is available. They do not contact libvirt or Ceph. Monitor
`libvirt_exporter_scrape_success` separately and check the
[RBD collector](ceph-rbd.md) if enabled.

The header read timeout remains 5 seconds. Bootstrap v0.21.0 does not set
the previous 10 second read, 45 second write or 60 second idle timeouts.
Set these limits at a reverse proxy if required. Restrict network access
to trusted scrapers. Existing single-dash options and explicit
`--collector.ceph-rbd=false` are accepted.

## Exporter side

On a trusted administration machine with Apache htpasswd installed,
generate a bcrypt hash interactively. Use a unique password saved in
your secret manager, up to 72 bytes. The command prints a username and
hash. Copy just the hash after the colon into the YAML below.

```sh
htpasswd -nBC 12 prometheus
```

Create `/etc/libvirt-exporter/web.yml` outside the repository. Replace the
placeholder and supply a server certificate whose SAN covers the compute
DNS name or IP used by Prometheus.

```yaml
tls_server_config:
  cert_file: server.crt
  key_file: server.key
basic_auth_users:
  prometheus: '<replace-with-bcrypt-hash>'
```

Paths in the TLS section are relative to the web config directory.
Restrict access to the YAML and private key to root and the service
account, for example mode 0640 with a dedicated exporter group.
Use a directory readable by the service and mount it read-only if using
Docker. Confirm the account can also access the libvirt read-only socket.

Add `--web.config.file=/etc/libvirt-exporter/web.yml` to the existing
systemd or container command. Preserve the binary path, socket, port,
telemetry path and collector flags. Coordinate the Prometheus changes
below with the service restart or container replacement.

On the compute, adapt the hostname and CA path. These local checks use
`--resolve` to connect over loopback while verifying the certificate's
DNS name. For a management-IP-only listener, substitute that IP for
`127.0.0.1`. From the Prometheus server, omit `--resolve` and use the
compute's reachable DNS name. Expect 401 first and 200 with metrics
after entering the password.

```sh
curl --cacert ca.crt --resolve compute01.example.org:9000:127.0.0.1 \
  -sS -o /dev/null -w '%{http_code}\n' https://compute01.example.org:9000/metrics
curl --cacert ca.crt --resolve compute01.example.org:9000:127.0.0.1 \
  -fsS --user prometheus https://compute01.example.org:9000/metrics | grep '^libvirt_exporter_scrape_success'
```

For password rotation, write
a complete replacement file with the correct permissions and rename it
atomically. Never truncate the live file. You can add a second user,
switch Prometheus, verify the target, then remove the old user.

## Prometheus side

Provide the original password in a restricted file readable by Prometheus.
The bcrypt hash belongs only in the exporter configuration. Update the
existing scrape job to preserve dashboard job selectors. The example
assumes all targets in this job have migrated to HTTPS and use the
same credentials. Keep unrelated HTTP targets in a separate job.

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

Run `promtool check config /etc/prometheus/prometheus.yml`, reload
Prometheus, and confirm both `up` and `libvirt_exporter_scrape_success`
are 1. A 401 indicates missing or incorrect credentials. A certificate
error calls for checking the CA, certificate lifetime and SAN.

## Optional mutual TLS

To require a trusted client certificate, add the following keys under
`tls_server_config` on the exporter.

```yaml
client_auth_type: RequireAndVerifyClientCert
client_ca_file: client-ca.crt
```

Add `cert_file` and `key_file` under Prometheus `tls_config` for the
client certificate and private key. Keep the Basic Auth sections on both
sides to require both mechanisms, or remove both for certificate-only
authentication. To roll back, restore the previous listener and scrape
settings together. Restrict network access before reverting to plain HTTP.

# Protect the exporter endpoint

**English** | [Tiếng Việt](vi/web-config.md)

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

One Prometheus scrape is one HTTP request to the metrics path. A compute
with 1,000 VMs still uses one request per scrape. The default limit of
40 applies to requests in progress at the same time on one exporter.

With valid credentials, `GET /-/healthy` and `GET /-/ready` return 200
when the web server is available. These checks do not contact libvirt
or Ceph. Check `libvirt_exporter_scrape_success` and
[verify RBD collection](rbd-metrics.md#verify-collection) separately.

For manual Docker deployments with authentication or TLS, add
`--env LIBVIRT_HEALTH_MODE=tcp` before the image name in `docker run -d`.
The [Docker health check](install-docker.md#docker-health-check) then checks
the listening port and libvirt without needing a password or certificate.
`install.sh --docker --web-config FILE` sets this option automatically.

The header read timeout remains 5 seconds. Bootstrap v0.21.0 does not set
the previous 10 second read, 45 second write or 60 second idle timeouts.
Set these limits at a reverse proxy if required. Restrict network access
to trusted scrapers. Existing single-dash options and explicit
`--collector.ceph-rbd=false` are accepted.

## Exporter side

**1. Generate the password hash.** On a trusted administration machine,
run Apache `htpasswd` (package `apache2-utils` on Ubuntu, also included in the
Ceph image) and enter the password twice. Save the original
password in your secret manager for Prometheus. Use up to 72 bytes.
Copy only the part after `prometheus:` into `web.yml`. This HTTP username
is independent of Linux users and Ceph client IDs.

```sh
htpasswd -nBC 12 prometheus
```

**2. Prepare the files on the compute.** Before changing a working setup,
[save the current configuration](ceph-rbd.md#before-changing-an-existing-installation)
and the Prometheus job. Create `/etc/libvirt-exporter/web.yml` outside Git.
Replace the hash placeholder. Place `server.crt` and `server.key` beside
the YAML. The certificate's subject alternative name (SAN) must include
the DNS name or IP address Prometheus uses for this compute.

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

**3. Enable the web configuration.** Choose the row matching your command.

| How you start the exporter | What to add |
| --- | --- |
| New installation with `install.sh` | Add `--web-config /etc/libvirt-exporter/web.yml` to both the check and installation commands. |
| Direct binary or systemd unit | Add `--web.config.file=/etc/libvirt-exporter/web.yml` to the existing exporter arguments. For systemd, reload the unit and restart the service after editing it. |
| Manual Docker deployment | Mount `/etc/libvirt-exporter` read-only at the same path once. Add `--web.config.file=/etc/libvirt-exporter/web.yml` after the image name for both the check and the new container. |

Preserve the socket, port, metrics path and collector options. For a
running deployment, prepare the [Prometheus changes](#prometheus-side)
before switching the endpoint. The installer checks the listener only
when web configuration is enabled.

**4. Verify HTTPS and Basic Auth.** Replace the example hostname and
`ca.crt` with the server's DNS name and the CA certificate that issued
its certificate. Run on the compute. `--resolve` connects to loopback
while still checking the DNS name. For a listener bound to a management
IP only, use that IP instead. From the Prometheus server, omit `--resolve`.

The first request should print `401`. The second prompts for the original
password. Expect `libvirt_exporter_scrape_success 1`. A value of `0` means
that authentication worked but libvirt collection failed.

```sh
curl --noproxy '*' --cacert ca.crt --resolve compute01.example.org:9000:127.0.0.1 \
  -sS -o /dev/null -w '%{http_code}\n' https://compute01.example.org:9000/metrics
curl --noproxy '*' --cacert ca.crt --resolve compute01.example.org:9000:127.0.0.1 \
  -fsS --user prometheus https://compute01.example.org:9000/metrics | grep '^libvirt_exporter_scrape_success'
```

For password rotation, write
a complete replacement file with the correct permissions and rename it
atomically. Never truncate the live file. You can add a second user,
switch Prometheus, verify the target, then remove the old user.

## Prometheus side

On the Prometheus server, put the original password in a restricted file
readable by Prometheus. The bcrypt hash belongs only in `web.yml`.
If Prometheus runs in Docker, mount the password and CA files at the
paths below inside that container. Update the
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
client certificate and private key. Keep Basic Auth on both sides to
require both checks, or remove it on both sides for certificate-only access.
For the curl tests, supply `--cert client.crt --key client.key` on both
requests. Without a trusted client certificate the TLS connection can
fail before an HTTP response. For certificate-only access omit `--user`
and expect a successful request with the client certificate.

## Roll back web changes

Restore the saved web configuration, certificates and launch arguments
on the compute. Restore the matching Prometheus job and credential files,
check the configuration with `promtool`, then reload Prometheus. If the
listener or launch arguments changed, restart the service or restore the
previous container. Restrict network access before switching back to
plain HTTP. Verify the old scrape URL, `up` and libvirt collection again.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/prometheus/client_golang/prometheus"
)

type rbdConfig struct {
	enabled                    bool
	conf, user, keyring, pools string
	interval, timeout          time.Duration
}

func registerRBDFlags(f *kingpin.Application) *rbdConfig {
	c := new(rbdConfig)
	f.Flag("collector.ceph-rbd", "Collect active RBD disk usage asynchronously using the rbd CLI.").BoolVar(&c.enabled)
	f.Flag("ceph.conf", "Ceph configuration file.").Default("/etc/ceph/ceph.conf").StringVar(&c.conf)
	f.Flag("ceph.user", "Ceph client ID without client. (required for RBD).").StringVar(&c.user)
	f.Flag("ceph.keyring", "Client keyring path (default: Ceph configuration).").StringVar(&c.keyring)
	f.Flag("ceph.pools", "Comma-separated RBD pool allowlist (default: all accessible pools on the configured cluster).").StringVar(&c.pools)
	f.Flag("ceph.refresh-interval", "Minimum interval between RBD refresh starts.").Default("10m").DurationVar(&c.interval)
	f.Flag("ceph.timeout", "Timeout per rbd command.").Default("20s").DurationVar(&c.timeout)
	return c
}

var rbdLabels = []string{"host", "domain", "instanceId", "instanceName", "projectId", "projectName", "target_device", "pool", "image"}

func rbdDesc(name, help string, labels ...string) *prometheus.Desc {
	return prometheus.NewDesc("libvirt_domain_rbd_"+name, help, labels, nil)
}

var (
	rbdUsed        = rbdDesc("used_bytes", "RBD image usage including snapshots, before replication, in bytes.", rbdLabels...)
	rbdProvisioned = rbdDesc("provisioned_bytes", "Logical RBD image size in bytes.", rbdLabels...)
	rbdSnapshots   = rbdDesc("snapshot_count", "Number of RBD image snapshots.", rbdLabels...)
	rbdDisks       = rbdDesc("collector_disks", "Active RBD disks discovered in the last scan.", "host")
	rbdErrors      = rbdDesc("collector_errors", "Disks with query errors in the last scan.", "host")
	rbdSkipped     = rbdDesc("collector_skipped", "Disks excluded or missing valid fast-diff in the last scan.", "host")
	rbdUpdated     = rbdDesc("last_update_timestamp_seconds", "Unix time of the last completed RBD scan, including partial scans.", "host")
	rbdDescriptors = []*prometheus.Desc{rbdUsed, rbdProvisioned, rbdSnapshots, rbdDisks, rbdErrors, rbdSkipped, rbdUpdated}
	rbdPart        = regexp.MustCompile(`^[a-zA-Z0-9_.][a-zA-Z0-9_.-]*$`)
)

type rbdCollector struct {
	config  rbdConfig
	pools   map[string]bool
	run     func(context.Context, ...string) ([]byte, error)
	mu      sync.Mutex
	next    time.Time
	running bool
	metrics []prometheus.Metric
}

func newRBDCollector(c rbdConfig) (*rbdCollector, error) {
	if c.interval <= 0 || c.timeout <= 0 || c.user == "" || c.conf == "" {
		return nil, fmt.Errorf("ceph.user, ceph.conf and positive refresh interval and timeout are required")
	}
	r := &rbdCollector{config: c, pools: make(map[string]bool)}
	if c.pools != "" {
		for _, p := range strings.Split(c.pools, ",") {
			p = strings.TrimSpace(p)
			if !rbdPart.MatchString(p) {
				return nil, fmt.Errorf("invalid pool %q", p)
			}
			r.pools[p] = true
		}
	}
	r.run = func(ctx context.Context, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, "rbd", args...).Output()
	}
	return r, nil
}

// Publish only completed scans. Concurrent scrapes reuse the same immutable
// snapshot and never wait for the Ceph CLI or hold a libvirt connection for it.
func (r *rbdCollector) collect(ch chan<- prometheus.Metric, host string, domains []domainMeta) {
	r.mu.Lock()
	cached := r.metrics
	if !r.running && !time.Now().Before(r.next) {
		r.running = true
		r.next = time.Now().Add(r.config.interval)
		go func() {
			metrics := r.scan(host, domains)
			r.mu.Lock()
			r.metrics = metrics
			r.running = false
			r.mu.Unlock()
		}()
	}
	r.mu.Unlock()
	for _, m := range cached {
		ch <- m
	}
}

func (r *rbdCollector) query(command, image string, out interface{}, extra ...string) error {
	args := []string{"--conf", r.config.conf, "--id", r.config.user}
	if r.config.keyring != "" {
		args = append(args, "--keyring", r.config.keyring)
	}
	args = append(args, command, image, "--format", "json")
	ctx, cancel := context.WithTimeout(context.Background(), r.config.timeout)
	defer cancel()
	data, err := r.run(ctx, append(args, extra...)...)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

type rbdUsage struct {
	ID   string
	Size *uint64 `json:"provisioned_size"`
	Used *uint64 `json:"used_size"`
}

func (r *rbdCollector) usage(image string) (*rbdUsage, uint64, error) {
	var info struct {
		ID              string
		Size            *uint64
		Snapshots       *uint64 `json:"snapshot_count"`
		Features, Flags []string
	}
	if err := r.query("info", image, &info); err != nil {
		return nil, 0, fmt.Errorf("info: %w", err)
	}
	if info.ID == "" || info.Size == nil || info.Snapshots == nil {
		return nil, 0, fmt.Errorf("incomplete image info")
	}
	fast := false
	for _, feature := range info.Features {
		if feature == "fast-diff" {
			fast = true
		}
	}
	// A full object scan can overload OSDs. Skip invalid or unavailable maps.
	if !fast || len(info.Flags) > 0 {
		return nil, 0, nil
	}
	var du struct{ Images []rbdUsage }
	if err := r.query("du", image, &du, "--merge-snapshots"); err != nil {
		return nil, 0, fmt.Errorf("du: %w", err)
	}
	if len(du.Images) != 1 {
		return nil, 0, fmt.Errorf("expected one merged image")
	}
	v := &du.Images[0]
	if v.ID != info.ID || v.Used == nil || v.Size == nil || *v.Size != *info.Size {
		return nil, 0, fmt.Errorf("inconsistent image usage")
	}
	return v, *info.Snapshots, nil
}

func (r *rbdCollector) scan(host string, domains []domainMeta) []prometheus.Metric {
	var metrics []prometheus.Metric
	emit := func(desc *prometheus.Desc, value uint64, labels ...string) {
		metrics = append(metrics, prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, float64(value), labels...))
	}
	var disks, skipped, failures uint64
	for _, d := range domains {
		if d.libvirtDomain.ID < 0 {
			continue
		}
		for _, disk := range d.libvirtSchema.Devices.Disks {
			if disk.Device != "disk" || disk.Source.Protocol != "rbd" {
				continue
			}
			disks++
			image := disk.Source.Name
			parts := strings.Split(image, "/")
			if len(parts) != 2 || !rbdPart.MatchString(parts[0]) || !rbdPart.MatchString(parts[1]) || (len(r.pools) > 0 && !r.pools[parts[0]]) {
				skipped++
				continue
			}
			v, snapshots, err := r.usage(image)
			if err != nil {
				failures++
				logger.Warn("RBD query failed", "image", image, "err", err)
				continue
			}
			if v == nil {
				skipped++
				continue
			}
			labels := []string{host, d.domainName, d.instanceId, d.instanceName, d.projectId, d.projectName, disk.Target.Device, parts[0], parts[1]}
			emit(rbdUsed, *v.Used, labels...)
			emit(rbdProvisioned, *v.Size, labels...)
			emit(rbdSnapshots, snapshots, labels...)
		}
	}
	emit(rbdDisks, disks, host)
	emit(rbdErrors, failures, host)
	emit(rbdSkipped, skipped, host)
	emit(rbdUpdated, uint64(time.Now().Unix()), host)
	return metrics
}

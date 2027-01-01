package main

import (
	"context"
	"encoding/json"
	"errors"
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
	clustersFile               string
	legacyFlags                bool
	enabled                    bool
	conf, user, keyring, pools string
	interval, timeout          time.Duration
}

func registerRBDFlags(f *kingpin.Application) *rbdConfig {
	c := new(rbdConfig)
	f.Flag("collector.ceph-rbd", "Collect active RBD disk usage asynchronously using the rbd CLI.").BoolVar(&c.enabled)
	f.Flag("ceph.config.file", "Multi-cluster YAML file. Requires --collector.ceph-rbd.").StringVar(&c.clustersFile)
	f.Flag("ceph.conf", "Ceph configuration file.").Default("/etc/ceph/ceph.conf").IsSetByUser(&c.legacyFlags).StringVar(&c.conf)
	f.Flag("ceph.user", "Ceph client ID without client. (required for RBD).").IsSetByUser(&c.legacyFlags).StringVar(&c.user)
	f.Flag("ceph.keyring", "Client keyring path (default: Ceph configuration).").IsSetByUser(&c.legacyFlags).StringVar(&c.keyring)
	f.Flag("ceph.pools", "Comma-separated RBD pool allowlist (default: all accessible pools on the configured cluster).").IsSetByUser(&c.legacyFlags).StringVar(&c.pools)
	f.Flag("ceph.refresh-interval", "Minimum interval between RBD refresh starts.").Default("10m").IsSetByUser(&c.legacyFlags).DurationVar(&c.interval)
	f.Flag("ceph.timeout", "Timeout per rbd command.").Default("20s").IsSetByUser(&c.legacyFlags).DurationVar(&c.timeout)
	return c
}

var rbdLabels = []string{"host", "domain", "instanceId", "instanceName", "projectId", "projectName", "target_device", "pool", "image"}

type rbdMetricSet struct {
	used, provisioned, snapshots, disks, errors, skipped, updated *prometheus.Desc
}

func newRBDMetrics(labels prometheus.Labels) *rbdMetricSet {
	desc := func(name, help string, vars ...string) *prometheus.Desc {
		return prometheus.NewDesc("libvirt_domain_rbd_"+name, help, vars, labels)
	}
	return &rbdMetricSet{
		used:        desc("used_bytes", "RBD image usage including snapshots, before replication, in bytes.", rbdLabels...),
		provisioned: desc("provisioned_bytes", "Logical RBD image size in bytes.", rbdLabels...),
		snapshots:   desc("snapshot_count", "Number of RBD image snapshots.", rbdLabels...),
		disks:       desc("collector_disks", "Active RBD disks discovered in the last scan.", "host"),
		errors:      desc("collector_errors", "Disks with query errors in the last scan.", "host"),
		skipped:     desc("collector_skipped", "Disks excluded or missing valid fast-diff in the last scan.", "host"),
		updated:     desc("last_update_timestamp_seconds", "Unix time of the last completed RBD scan, including partial scans.", "host"),
	}
}

var defaultRBDMetrics = newRBDMetrics(nil)

func (r *rbdCollector) descriptors() []*prometheus.Desc {
	m := r.desc
	return []*prometheus.Desc{m.used, m.provisioned, m.snapshots, m.disks, m.errors, m.skipped, m.updated}
}

var rbdPart = regexp.MustCompile(`^[a-zA-Z0-9_.][a-zA-Z0-9_.-]*$`)

type rbdCollector struct {
	desc    *rbdMetricSet
	monHost string
	name    string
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
	r := &rbdCollector{desc: defaultRBDMetrics, config: c, pools: make(map[string]bool)}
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

// When a disk moves, disappears or becomes ambiguous, do not publish its
// previous samples while waiting for the next refresh.
type attachment struct{ id, domain, target, image string }
type diskMetric struct {
	prometheus.Metric
	attachment attachment
}

// Publish only completed scans. Concurrent scrapes reuse the same immutable
// snapshot and never wait for the Ceph CLI or hold a libvirt connection for it.
func (r *rbdCollector) collect(ch chan<- prometheus.Metric, host string, domains []domainMeta) {
	active := make(map[attachment]bool, len(domains))
	for _, d := range domains {
		if d.libvirtDomain.ID < 0 {
			continue
		}
		for _, disk := range d.libvirtSchema.Devices.Disks {
			active[attachment{d.instanceId, d.domainName, disk.Target.Device, disk.Source.Name}] = true
		}
	}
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
		if v, ok := m.(diskMetric); ok && !active[v.attachment] {
			continue
		}
		ch <- m
	}
}

func (r *rbdCollector) query(command, image string, out interface{}, extra ...string) error {
	args := []string{"--conf", r.config.conf, "--id", r.config.user}
	if r.monHost != "" {
		args = append(args, "-m", r.monHost)
	}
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
		return cephCommandError(err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("invalid rbd JSON response")
	}
	return nil
}

type rbdUsage struct {
	ID   string
	Size *uint64 `json:"provisioned_size"`
	Used *uint64 `json:"used_size"`
}

func (r *rbdCollector) allows(image string) bool {
	pool, name, ok := strings.Cut(image, "/")
	return ok && rbdPart.MatchString(pool) && rbdPart.MatchString(name) &&
		(len(r.pools) == 0 || r.pools[pool])
}

// Reading image metadata is cheap. Timeouts here mean the pool does not answer.
// A usage query can time out on one large image alone.
type rbdInfoError struct{ err error }

func (e rbdInfoError) Error() string { return "info: " + e.err.Error() }
func (e rbdInfoError) Unwrap() error { return e.err }

// Stop querying a pool after this many metadata timeouts in a row. Otherwise
// a scan of 50 disks waits for more than 16 minutes with the default timeout.
const maxPoolTimeouts = 3

func (r *rbdCollector) usage(image string) (*rbdUsage, uint64, error) {
	var info struct {
		ID              string
		Size            *uint64
		Snapshots       *uint64 `json:"snapshot_count"`
		Features, Flags []string
	}
	if err := r.query("info", image, &info); err != nil {
		return nil, 0, rbdInfoError{err}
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
	var key attachment
	emit := func(desc *prometheus.Desc, value uint64, labels ...string) {
		m := prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, float64(value), labels...)
		if key.image != "" {
			m = diskMetric{m, key}
		}
		metrics = append(metrics, m)
	}
	var disks, skipped, failures uint64
	// One example per distinct error and pool per cluster scan. Cap even
	// when a compute has many pools. Metrics still count every failure.
	logged := make(map[string]bool)
	timeouts := make(map[string]int)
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
			if !r.allows(image) {
				skipped++
				continue
			}
			parts := strings.Split(image, "/")
			if timeouts[parts[0]] >= maxPoolTimeouts {
				failures++
				continue
			}
			v, snapshots, err := r.usage(image)
			var infoErr rbdInfoError
			if errors.As(err, &infoErr) && errors.Is(err, context.DeadlineExceeded) {
				timeouts[parts[0]]++
				if timeouts[parts[0]] == maxPoolTimeouts {
					logger.Warn("RBD pool is not answering, skipping its remaining disks in this scan", "ceph_cluster", r.clusterName(), "pool", parts[0])
				}
			} else {
				timeouts[parts[0]] = 0
			}
			if err != nil {
				failures++
				reason := parts[0] + "/" + err.Error()
				if len(logged) < 5 && !logged[reason] {
					logged[reason] = true
					logger.Warn("RBD query failed", "ceph_cluster", r.clusterName(), "image", image, "err", err)
				}
				continue
			}
			if v == nil {
				skipped++
				continue
			}
			labels := []string{host, d.domainName, d.instanceId, d.instanceName, d.projectId, d.projectName, disk.Target.Device, parts[0], parts[1]}
			key = attachment{d.instanceId, d.domainName, disk.Target.Device, image}
			emit(r.desc.used, *v.Used, labels...)
			emit(r.desc.provisioned, *v.Size, labels...)
			emit(r.desc.snapshots, snapshots, labels...)
		}
	}
	key = attachment{}
	if suppressed := failures - uint64(len(logged)); suppressed > 0 {
		logger.Warn("Additional RBD query failures", "ceph_cluster", r.clusterName(), "suppressed", suppressed)
	}
	emit(r.desc.disks, disks, host)
	emit(r.desc.errors, failures, host)
	emit(r.desc.skipped, skipped, host)
	emit(r.desc.updated, uint64(time.Now().Unix()), host)
	return metrics
}

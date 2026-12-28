package main

import (
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/nguyenhuukhoi/prometheus-libvirt-exporter/libvirt_schema"
	"github.com/prometheus/client_golang/prometheus"
	"go.yaml.in/yaml/v3"
)

type rbdSource interface {
	descriptors() []*prometheus.Desc
	collect(chan<- prometheus.Metric, string, []domainMeta)
}

type clusterConfig struct {
	Name     string
	Conf     string
	User     string
	Keyring  string
	Monitors []string
	Pools    []string
	Interval string `yaml:"refresh_interval"`
	Timeout  string
}

type rbdClusters struct {
	collectors []*rbdCollector
	byMonitor  map[string]*rbdCollector
}

var routingErrors = prometheus.NewDesc("libvirt_domain_rbd_routing_errors", "Active RBD disks without a unique configured monitor match in this scrape.", []string{"host"}, nil)

func newRBDSource(c rbdConfig) (rbdSource, error) {
	if c.clustersFile == "" {
		return newRBDCollector(c)
	}
	if c.legacyFlags {
		return nil, fmt.Errorf("--ceph.config.file cannot be combined with single-cluster Ceph options")
	}
	f, err := os.Open(c.clustersFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseClusters(f)
}

func parseClusters(reader io.Reader) (*rbdClusters, error) {
	return loadClusters(reader, lookupMonHost)
}

func loadClusters(reader io.Reader, lookup func(rbdConfig) (string, error)) (*rbdClusters, error) {
	var cfg struct{ Clusters []clusterConfig }
	dec := yaml.NewDecoder(reader)
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF || len(cfg.Clusters) == 0 {
		return nil, fmt.Errorf("expected one YAML document with non-empty clusters")
	}
	group := &rbdClusters{byMonitor: make(map[string]*rbdCollector)}
	names := map[string]bool{}
	for _, entry := range cfg.Clusters {
		if !rbdPart.MatchString(entry.Name) || names[entry.Name] {
			return nil, fmt.Errorf("invalid or duplicate cluster name %q", entry.Name)
		}
		names[entry.Name] = true
		collector, err := entry.collector()
		if err != nil {
			return nil, fmt.Errorf("cluster %s: %w", entry.Name, err)
		}
		monitors := entry.Monitors
		if monitors == nil {
			raw, err := lookup(collector.config)
			if err != nil {
				return nil, fmt.Errorf("cluster %s: read mon_host: %w", entry.Name, err)
			}
			monitors, err = parseMonHost(raw)
			if err != nil {
				return nil, fmt.Errorf("cluster %s: %w", entry.Name, err)
			}
			// Keep the original address vectors, including custom protocol ports.
			collector.monHost = strings.TrimSpace(raw)
		}
		group.collectors = append(group.collectors, collector)
		for _, addr := range monitors {
			host, port, err := net.SplitHostPort(addr)
			endpoint := monitorEndpoint(host, port)
			if err != nil || endpoint == "" || group.byMonitor[endpoint] != nil {
				return nil, fmt.Errorf("cluster %s: invalid or duplicate monitor %q", entry.Name, addr)
			}
			group.byMonitor[endpoint] = collector
			if entry.Monitors == nil {
				continue
			}
			// Pin both CLI calls to this allowlist, independent of the default ceph.conf.
			if port == "3300" {
				endpoint = "v2:" + endpoint
			}
			if collector.monHost != "" {
				collector.monHost += ","
			}
			collector.monHost += endpoint
		}
	}
	return group, nil
}

func (entry clusterConfig) collector() (*rbdCollector, error) {
	if entry.Monitors != nil && len(entry.Monitors) == 0 {
		return nil, fmt.Errorf("omit monitors for discovery or provide at least one endpoint")
	}
	if !rbdPart.MatchString(entry.User) || strings.TrimSpace(entry.Conf) == "" || strings.TrimSpace(entry.Keyring) == "" {
		return nil, fmt.Errorf("conf, user and keyring are required")
	}
	for _, pool := range entry.Pools {
		if !rbdPart.MatchString(pool) {
			return nil, fmt.Errorf("invalid pool %q", pool)
		}
	}
	c := rbdConfig{user: entry.User, conf: entry.Conf, keyring: entry.Keyring, pools: strings.Join(entry.Pools, ","), interval: 10 * time.Minute, timeout: 20 * time.Second}
	for _, field := range []struct {
		raw string
		dst *time.Duration
	}{{entry.Interval, &c.interval}, {entry.Timeout, &c.timeout}} {
		if field.raw != "" {
			d, err := time.ParseDuration(field.raw)
			if err != nil {
				return nil, err
			}
			*field.dst = d
		}
	}
	r, err := newRBDCollector(c)
	if err != nil {
		return nil, err
	}
	r.name = entry.Name
	r.desc = newRBDMetrics(prometheus.Labels{"ceph_cluster": entry.Name})
	return r, nil
}

// Compare literal endpoints without DNS lookups in the scrape path.
func monitorEndpoint(host, port string) string {
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil || p == 0 || strconv.Itoa(int(p)) != port {
		return ""
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" || ip.IsUnspecified() {
			return ""
		}
		host = ip.Unmap().String()
	} else {
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		if !rbdPart.MatchString(host) || strings.Contains(host, "..") {
			return ""
		}
	}
	return net.JoinHostPort(host, port)
}

func (g *rbdClusters) descriptors() []*prometheus.Desc {
	ds := []*prometheus.Desc{routingErrors}
	for _, c := range g.collectors {
		ds = append(ds, c.descriptors()...)
	}
	return ds
}

func (g *rbdClusters) route(hosts []libvirt_schema.DiskHost) *rbdCollector {
	var matched *rbdCollector
	for _, h := range hosts {
		c := g.byMonitor[monitorEndpoint(h.Name, h.Port)]
		if c == nil || (matched != nil && matched != c) {
			return nil
		}
		matched = c
	}
	return matched
}

func (g *rbdClusters) collect(ch chan<- prometheus.Metric, host string, domains []domainMeta) {
	groups := make(map[*rbdCollector][]domainMeta)
	var unresolved int
	for _, d := range domains {
		if d.libvirtDomain.ID < 0 {
			continue
		}
		disks := d.libvirtSchema.Devices.Disks
		for i, disk := range disks {
			if disk.Device != "disk" || disk.Source.Protocol != "rbd" {
				continue
			}
			c := g.route(disk.Source.Hosts)
			if c == nil {
				unresolved++
				continue
			}
			// Copy the domain header. Never change the original XML or its disk slice.
			single := d
			single.libvirtSchema.Devices.Disks = disks[i : i+1 : i+1]
			groups[c] = append(groups[c], single)
		}
	}
	ch <- prometheus.MustNewConstMetric(routingErrors, prometheus.GaugeValue, float64(unresolved), host)
	for _, c := range g.collectors {
		c.collect(ch, host, groups[c])
	}
}

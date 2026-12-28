package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

const twoClusters = `clusters:
  - name: fast
    conf: /fast.conf
    user: alice
    keyring: /fast.key
    monitors: ["192.0.2.1:6789", "mon2.example:6789"]
    pools: [volumes]
    refresh_interval: 3m
    timeout: 7s
  - name: slow
    conf: /slow.conf
    user: bob
    keyring: /slow.key
    monitors: ["[2001:db8::1]:3300"]
    pools: [volumes]
`

func multiFixture(t *testing.T) (*rbdClusters, domainMeta) {
	t.Helper()
	g, err := parseClusters(strings.NewReader(twoClusters))
	if err != nil {
		t.Fatal(err)
	}
	d := domainMeta{domainName: "vm", instanceId: "id"}
	d.libvirtDomain.ID = 1
	err = xml.Unmarshal([]byte(`<domain><devices>
 <disk device="disk"><source protocol="rbd" name="volumes/shared"><host name="MON2.example." port="6789"/><host name="192.0.2.1" port="6789"/></source><target dev="vda"/></disk>
 <disk device="disk"><source protocol="rbd" name="volumes/shared"><host name="2001:0db8::1" port="3300"/></source><target dev="vdb"/></disk>
 <disk device="disk"><source file="/tmp/local"/></disk>
 <disk device="cdrom"><source protocol="rbd" name="volumes/shared"/></disk>
 </devices></domain>`), &d.libvirtSchema)
	if err != nil {
		t.Fatal(err)
	}
	return g, d
}

type multiFixtureCollector struct {
	g *rbdClusters
	d domainMeta
}

func (f multiFixtureCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range f.g.descriptors() {
		ch <- desc
	}
}

func (f multiFixtureCollector) Collect(ch chan<- prometheus.Metric) {
	f.g.collect(ch, "host", []domainMeta{f.d})
}

func waitScan(t *testing.T, r *rbdCollector) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		r.mu.Lock()
		done := !r.running && !r.next.IsZero()
		r.mu.Unlock()
		if done {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("scan timed out", r.name)
}

func TestMultiClusterSameImage(t *testing.T) {
	g, d := multiFixture(t)
	a, b := g.collectors[0], g.collectors[1]
	if a.config.interval != 3*time.Minute || a.config.timeout != 7*time.Second || b.config.interval != 10*time.Minute || b.config.timeout != 20*time.Second {
		t.Fatal("wrong refresh or timeout")
	}
	var calls [2]atomic.Int32
	for i, r := range g.collectors {
		r.run = func(ctx context.Context, args ...string) ([]byte, error) {
			calls[i].Add(1)
			prefix := []string{
				"--conf /fast.conf --id alice -m 192.0.2.1:6789,mon2.example:6789 --keyring /fast.key ",
				"--conf /slow.conf --id bob -m v2:[2001:db8::1]:3300 --keyring /slow.key ",
			}[i]
			switch strings.Join(args, " ") {
			case prefix + "info volumes/shared --format json":
				return []byte(infoJSON), nil
			case prefix + "du volumes/shared --format json --merge-snapshots":
				return []byte(strings.Replace(duJSON, "3787456512", fmt.Sprint(100+i), 1)), nil
			}
			t.Errorf("wrong cluster or image %v", args)
			return nil, fmt.Errorf("unexpected query")
		}
	}
	registry := prometheus.NewPedanticRegistry()
	registry.MustRegister(multiFixtureCollector{g, d})
	if _, err := registry.Gather(); err != nil {
		t.Fatal(err)
	}
	waitScan(t, a)
	waitScan(t, b)
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if len(families) != 8 {
		t.Fatal("expected seven labeled families and routing status", len(families))
	}
	for _, f := range families {
		if strings.HasSuffix(f.GetName(), "routing_errors") {
			if len(f.Metric[0].Label) != 1 || f.Metric[0].Label[0].GetName() != "host" {
				t.Fatalf("unexpected routing labels: %v", f)
			}
			if f.Metric[0].GetGauge().GetValue() != 0 {
				t.Fatal(f)
			}
			continue
		}
		if len(f.Metric) != 2 {
			t.Fatal(f)
		}
		for _, m := range f.Metric {
			labels := map[string]string{}
			for _, l := range m.Label {
				labels[l.GetName()] = l.GetValue()
			}
			want := []string{"host", "ceph_cluster"}
			switch f.GetName() {
			case "libvirt_domain_rbd_used_bytes", "libvirt_domain_rbd_provisioned_bytes", "libvirt_domain_rbd_snapshot_count":
				want = append(want, "domain", "instanceId", "instanceName", "projectId", "projectName", "target_device", "pool", "image")
			}
			if len(labels) != len(want) {
				t.Fatalf("%s: unexpected labels %v", f.GetName(), labels)
			}
			for _, key := range want {
				if _, ok := labels[key]; !ok {
					t.Fatalf("%s: missing %s", f.GetName(), key)
				}
			}
			cluster := labels["ceph_cluster"]
			if cluster != "fast" && cluster != "slow" {
				t.Fatal(labels)
			}
			if strings.HasSuffix(f.GetName(), "used_bytes") {
				want := map[string]float64{"fast": 100, "slow": 101}[cluster]
				if m.GetGauge().GetValue() != want || labels["target_device"] != map[string]string{"fast": "vda", "slow": "vdb"}[cluster] || labels["pool"] != "volumes" || labels["image"] != "shared" {
					t.Fatal(m)
				}
			}
		}
	}
	// Move vda to the other backend while both caches are warm.
	d.libvirtSchema.Devices.Disks[0].Source.Hosts = d.libvirtSchema.Devices.Disks[1].Source.Hosts
	samples := scrapeMulti(g, d)
	if _, found := samples[a.desc.used]; found || samples[b.desc.used] != 101 {
		t.Fatal("stale attachment after move")
	}
	if calls[0].Load() != 2 || calls[1].Load() != 2 {
		t.Fatal("cache miss")
	}
}

func scrapeMulti(g *rbdClusters, d domainMeta) map[*prometheus.Desc]float64 {
	ch := make(chan prometheus.Metric, 50)
	g.collect(ch, "host", []domainMeta{d})
	close(ch)
	values := map[*prometheus.Desc]float64{}
	for m := range ch {
		var v dto.Metric
		if err := m.Write(&v); err != nil {
			panic(err)
		}
		values[m.Desc()] = v.GetGauge().GetValue()
	}
	return values
}

func TestMultiClusterFailClosed(t *testing.T) {
	for _, mode := range []string{"missing", "unknown", "mixed", "partial", "wrong-port", "no-port", "pool", "inactive"} {
		t.Run(mode, func(t *testing.T) {
			g, d := multiFixture(t)
			disks := d.libvirtSchema.Devices.Disks
			d.libvirtSchema.Devices.Disks = disks[:1]
			src := &disks[0].Source
			want := float64(1)
			switch mode {
			case "missing":
				src.Hosts = nil
			case "unknown":
				src.Hosts = src.Hosts[:1]
				src.Hosts[0].Name = "unknown"
			case "mixed":
				src.Hosts[0] = disks[1].Source.Hosts[0]
			case "partial":
				src.Hosts[0].Name = "unknown"
			case "wrong-port":
				src.Hosts[0].Port = "3300"
			case "no-port":
				src.Hosts[0].Port = ""
			case "pool":
				src.Name = "other/shared"
				want = 0
			case "inactive":
				d.libvirtDomain.ID = -1
				want = 0
			}
			for _, r := range g.collectors {
				r.run = func(context.Context, ...string) ([]byte, error) {
					t.Error("unexpected rbd query")
					return nil, fmt.Errorf("unexpected")
				}
			}
			if v := scrapeMulti(g, d)[routingErrors]; v != want {
				t.Fatal(v)
			}
			for _, r := range g.collectors {
				waitScan(t, r)
			}
			if mode == "pool" && scrapeMulti(g, d)[g.collectors[0].desc.skipped] != 1 {
				t.Fatal("pool filter")
			}
		})
	}
}

func TestMultiClusterIsolation(t *testing.T) {
	g, d := multiFixture(t)
	a, b := g.collectors[0], g.collectors[1]
	var calls atomic.Int32
	release := make(chan struct{})
	a.run = func(ctx context.Context, args ...string) ([]byte, error) {
		calls.Add(1)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, context.DeadlineExceeded
	}
	b.run = func(ctx context.Context, args ...string) ([]byte, error) {
		if len(args) > 8 && args[8] == "info" {
			return []byte(infoJSON), nil
		}
		return []byte(duJSON), nil
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { scrapeMulti(g, d) })
	}
	wg.Wait()
	waitScan(t, b)
	v := scrapeMulti(g, d)
	close(release)
	waitScan(t, a)
	if v[b.desc.used] != 3787456512 || v[a.desc.updated] != 0 || calls.Load() != 1 {
		t.Fatal("blocked or repeated concurrent scan")
	}
	if scrapeMulti(g, d)[a.desc.errors] != 1 {
		t.Fatal("missing per-cluster error")
	}
	a.mu.Lock()
	a.next = time.Time{}
	a.mu.Unlock()
	scrapeMulti(g, d)
	waitScan(t, a)
	if calls.Load() != 2 || scrapeMulti(g, d)[b.desc.updated] != v[b.desc.updated] {
		t.Fatal("refresh not independent")
	}
}

func TestClusterConfig(t *testing.T) {
	for _, tc := range [][2]string{
		{"name: slow", "name: fast"},
		{"[2001:db8::1]:3300", "192.0.2.1:6789"},
		{"mon2.example:6789", "192.0.2.1:6789"},
		{"192.0.2.1:6789", "192.0.2.1"},
		{"192.0.2.1:6789", "mon:0"},
		{"alice", ""},
		{"7s", "0s"},
		{"3m", "bad"},
		{"pools: [volumes]", "pools: [a/b]"},
		{"keyring: /fast.key", "keyring: ''"},
		{"timeout: 7s", "typo: 7s"},
		{"timeout: 7s", "timeout: 7s\n    timeout: 2s"},
		{"monitors: [\"[2001:db8::1]:3300\"]", "monitors: []"},
		{twoClusters, "clusters: []"},
		{twoClusters, twoClusters + "---\nclusters: []"},
	} {
		if _, err := parseClusters(strings.NewReader(strings.Replace(twoClusters, tc[0], tc[1], 1))); err == nil {
			t.Errorf("accepted %s", tc[1])
		}
	}
	path := filepath.Join(t.TempDir(), "clusters.yml")
	if err := os.WriteFile(path, []byte(twoClusters), 0600); err != nil {
		t.Fatal(err)
	}
	for _, extra := range []string{"", "--ceph.user=reader", "--ceph.conf=/etc/ceph/ceph.conf", "--ceph.timeout=20s", "--ceph.keyring=key", "--ceph.pools=volumes", "--ceph.refresh-interval=10m"} {
		app := kingpin.New("test", "")
		cfg := registerRBDFlags(app)
		args := []string{"--collector.ceph-rbd", "--ceph.config.file=" + path}
		if extra != "" {
			args = append(args, extra)
		}
		if _, err := app.Parse(args); err != nil {
			t.Fatal(err)
		}
		if _, err := newRBDSource(*cfg); (err != nil) != (extra != "") {
			t.Fatal(extra, err)
		}
	}
}

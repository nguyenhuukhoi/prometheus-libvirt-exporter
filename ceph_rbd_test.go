package main

import (
	"context"
	"encoding/xml"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

const infoJSON = `{"id":"abc","size":21474836480,"snapshot_count":0,"features":["layering","fast-diff"],"flags":[]}`
const duJSON = `{"images":[{"id":"abc","provisioned_size":21474836480,"used_size":3787456512}]}`

func testRBD(t *testing.T) (*rbdCollector, domainMeta) {
	t.Helper()
	app := kingpin.New("test", "")
	cfg := registerRBDFlags(app)
	if _, err := app.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if cfg.enabled || cfg.interval != 10*time.Minute {
		t.Fatal("unexpected RBD defaults")
	}
	cfg.user = "reader"
	cfg.pools = "volumes, vms"
	r, err := newRBDCollector(*cfg)
	if err != nil {
		t.Fatal(err)
	}
	d := domainMeta{domainName: "vm", instanceId: "uuid", instanceName: "test", projectName: "demo", projectId: "project"}
	d.libvirtDomain.ID = 1
	if err := xml.Unmarshal([]byte(`<domain><devices>
<disk device="disk"><source protocol="rbd" name="volumes/vol-1"/><target dev="vda"/></disk>
<disk device="disk"><source file="/tmp/local"/><target dev="vdb"/></disk>
<disk device="cdrom"><source protocol="rbd" name="volumes/cd"/></disk>
</devices></domain>`), &d.libvirtSchema); err != nil {
		t.Fatal(err)
	}
	return r, d
}

func gauges(t *testing.T, ms []prometheus.Metric) map[*prometheus.Desc]float64 {
	t.Helper()
	values := make(map[*prometheus.Desc]float64)
	for _, m := range ms {
		var v dto.Metric
		if err := m.Write(&v); err != nil {
			t.Fatal(err)
		}
		values[m.Desc()] = v.GetGauge().GetValue()
		if m.Desc() == defaultRBDMetrics.used {
			labels := map[string]string{}
			for _, l := range v.Label {
				labels[l.GetName()] = l.GetValue()
			}
			want := map[string]string{"host": "compute", "domain": "vm", "instanceId": "uuid", "instanceName": "test", "projectId": "project", "projectName": "demo", "target_device": "vda", "pool": "volumes", "image": "vol-1"}
			if !reflect.DeepEqual(labels, want) {
				t.Fatal(labels)
			}
		}
	}
	return values
}

func TestRBDScan(t *testing.T) {
	r, d := testRBD(t)
	off := d
	off.libvirtDomain.ID = -1
	calls := 0
	r.run = func(ctx context.Context, args ...string) ([]byte, error) {
		calls++
		switch strings.Join(args, " ") {
		case "--conf /etc/ceph/ceph.conf --id reader info volumes/vol-1 --format json":
			return []byte(infoJSON), nil
		case "--conf /etc/ceph/ceph.conf --id reader du volumes/vol-1 --format json --merge-snapshots":
			return []byte(duJSON), nil
		default:
			t.Fatal(args)
			return nil, nil
		}
	}
	v := gauges(t, r.scan("compute", []domainMeta{off, d}))
	if calls != 2 || len(v) != 7 || v[defaultRBDMetrics.used] != 3787456512 || v[defaultRBDMetrics.provisioned] != 21474836480 || v[defaultRBDMetrics.snapshots] != 0 || v[defaultRBDMetrics.disks] != 1 || v[defaultRBDMetrics.updated] == 0 || v[defaultRBDMetrics.skipped]+v[defaultRBDMetrics.errors] != 0 {
		t.Fatal(v)
	}
}

func TestRBDInvalidResponses(t *testing.T) {
	for _, tc := range []struct {
		name, source, info, du string
		calls                  int
		skip                   float64
	}{
		{"excluded", "other/vol", "", "", 0, 1},
		{"namespace", "volumes/ns/vol", "", "", 0, 1},
		{"snapshot", "volumes/vol@snap", "", "", 0, 1},
		{"slow", "volumes/vol-1", strings.Replace(infoJSON, "fast-diff", "other", 1), "", 1, 1},
		{"invalid map", "volumes/vol-1", strings.Replace(infoJSON, "[]", `["fast diff invalid"]`, 1), "", 1, 1},
		{"malformed", "volumes/vol-1", "{", "", 1, 0},
		{"missing usage", "volumes/vol-1", infoJSON, strings.Replace(duJSON, "used_size", "other", 1), 2, 0},
		{"changed", "volumes/vol-1", infoJSON, strings.Replace(duJSON, "abc", "def", 1), 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, d := testRBD(t)
			d.libvirtSchema.Devices.Disks[0].Source.Name = tc.source
			calls := 0
			r.run = func(ctx context.Context, args ...string) ([]byte, error) {
				calls++
				if calls == 1 {
					return []byte(tc.info), nil
				}
				return []byte(tc.du), nil
			}
			v := gauges(t, r.scan("compute", []domainMeta{d}))
			if calls != tc.calls || len(v) != 4 || v[defaultRBDMetrics.skipped] != tc.skip || v[defaultRBDMetrics.errors] != 1-tc.skip {
				t.Fatal(calls, v)
			}
		})
	}
}

func TestRBDNonblockingCache(t *testing.T) {
	r, d := testRBD(t)
	release := make(chan struct{})
	var calls int32
	r.run = func(ctx context.Context, args ...string) ([]byte, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			<-release
			return []byte(infoJSON), nil
		}
		return []byte(duJSON), nil
	}
	out := make(chan prometheus.Metric, 100)
	scrape := func() { r.collect(out, "compute", []domainMeta{d}) }
	done := make(chan struct{})
	go func() { scrape(); scrape(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("scrape blocked on Ceph")
	}
	if len(out) != 0 {
		t.Fatal("unexpected cold cache results")
	}
	close(release)
	deadline := time.Now().Add(time.Second)
	for len(out) == 0 && time.Now().Before(deadline) {
		scrape()
		time.Sleep(time.Millisecond)
	}
	scrape()
	if len(out) != 14 || atomic.LoadInt32(&calls) != 2 {
		t.Fatal("expected two identical scrapes and one scan")
	}
}

func TestRBDOptionalDescriptors(t *testing.T) {
	r, _ := testRBD(t)
	exporter := &LibvirtExporter{}
	describe := func() []*prometheus.Desc {
		ch := make(chan *prometheus.Desc, 100)
		exporter.Describe(ch)
		close(ch)
		var descs []*prometheus.Desc
		for d := range ch {
			descs = append(descs, d)
		}
		return descs
	}
	base := describe()
	for _, desc := range base {
		if strings.Contains(desc.String(), "libvirt_domain_rbd_") {
			t.Fatal("RBD enabled by default")
		}
	}
	exporter.rbd = r
	if !reflect.DeepEqual(describe(), append(base, r.descriptors()...)) {
		t.Fatal("existing metrics changed when RBD was enabled")
	}
	if err := prometheus.NewPedanticRegistry().Register(exporter); err != nil {
		t.Fatal(err)
	}
}

func TestRBDTimeout(t *testing.T) {
	r, d := testRBD(t)
	r.config.timeout = time.Millisecond
	r.run = func(ctx context.Context, args ...string) ([]byte, error) { <-ctx.Done(); return nil, ctx.Err() }
	v := gauges(t, r.scan("compute", []domainMeta{d}))
	if v[defaultRBDMetrics.errors] != 1 || len(v) != 4 {
		t.Fatal(v)
	}
}

func TestRBDDetachedDisk(t *testing.T) {
	r, d := testRBD(t)
	r.run = func(_ context.Context, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), " du ") {
			return []byte(duJSON), nil
		}
		return []byte(infoJSON), nil
	}
	r.metrics = r.scan("compute", []domainMeta{d})
	r.next = time.Now().Add(time.Hour)
	off := d
	off.libvirtDomain.ID = -1
	for _, tc := range []struct {
		domains []domainMeta
		want    int
	}{{[]domainMeta{d}, 7}, {nil, 4}, {[]domainMeta{off}, 4}} {
		out := make(chan prometheus.Metric, 20)
		r.collect(out, "compute", tc.domains)
		if len(out) != tc.want {
			t.Fatalf("got %d samples, want %d", len(out), tc.want)
		}
	}
}

func TestRBDUnreachablePool(t *testing.T) {
	r, d := testRBD(t)
	r.config.timeout = time.Millisecond
	disk := d.libvirtSchema.Devices.Disks[0]
	d.libvirtSchema.Devices.Disks = nil
	for range 20 {
		disk.Source.Name = "volumes/vol-1"
		d.libvirtSchema.Devices.Disks = append(d.libvirtSchema.Devices.Disks, disk)
	}
	disk.Source.Name = "vms/ok"
	d.libvirtSchema.Devices.Disks = append(d.libvirtSchema.Devices.Disks, disk)
	for _, tc := range []struct {
		slow  string
		calls int
	}{{"info", maxPoolTimeouts + 2}, {"du", 42}} {
		calls := 0
		r.run = func(ctx context.Context, args ...string) ([]byte, error) {
			calls++
			line := strings.Join(args, " ")
			if strings.Contains(line, " "+tc.slow+" volumes/") {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			if strings.Contains(line, " du ") {
				return []byte(duJSON), nil
			}
			return []byte(infoJSON), nil
		}
		v := map[*prometheus.Desc]float64{}
		for _, m := range r.scan("compute", []domainMeta{d}) {
			var out dto.Metric
			if err := m.Write(&out); err != nil {
				t.Fatal(err)
			}
			v[m.Desc()] = out.GetGauge().GetValue()
		}
		// Every disk in the slow pool failed. The other pool was still queried.
		if calls != tc.calls || v[r.desc.errors] != 20 || v[r.desc.used] == 0 {
			t.Fatalf("slow %s: %d calls, %v", tc.slow, calls, v)
		}
	}
}

package main

import (
	"reflect"
	"testing"

	"github.com/digitalocean/go-libvirt"
	"github.com/prometheus/client_golang/prometheus"
)

// Use the production descriptors and the real Prometheus registry checks.
type swapFixture struct {
	LibvirtExporter
	stats []libvirt.DomainMemoryStat
}

func (f *swapFixture) Collect(ch chan<- prometheus.Metric) {
	emitMemoryStats(ch, f.stats, []string{"domain", "vm", "uuid", "flavor", "user", "uid", "project", "pid", "host"})
}

func TestSwapCounters(t *testing.T) {
	f := &swapFixture{}
	r := prometheus.NewPedanticRegistry()
	if err := r.Register(f); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tag  libvirt.DomainMemoryStatTags
		name string
		kb   uint64
	}{
		{libvirt.DomainMemoryStatSwapIn, "in", 123},
		{libvirt.DomainMemoryStatSwapOut, "out", 456},
		{libvirt.DomainMemoryStatSwapOut, "out", 0},
	} {
		f.stats = []libvirt.DomainMemoryStat{{Tag: int32(tc.tag), Val: tc.kb}}
		families, err := r.Gather()
		if err != nil || len(families) != 2 {
			t.Fatalf("expected only one swap pair: %v %v", families, err)
		}
		legacy, counter := families[0], families[1]
		name := "libvirt_domain_stat_memory_swap_" + tc.name + "_bytes"
		if legacy.GetName() != name || counter.GetName() != name+"_total" || legacy.GetType().String() != "GAUGE" || counter.GetType().String() != "COUNTER" {
			t.Fatal(families)
		}
		a, b := legacy.Metric[0], counter.Metric[0]
		if len(a.Label) != 9 || !reflect.DeepEqual(a.Label, b.Label) || a.Gauge.GetValue() != float64(tc.kb)*1024 || b.Counter.GetValue() != a.Gauge.GetValue() {
			t.Fatal(a, b)
		}
	}
}

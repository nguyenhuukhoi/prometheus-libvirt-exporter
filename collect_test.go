package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitalocean/go-libvirt"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"
)

type fixtureClient struct {
	domainClient
	calls    atomic.Int32
	fallback bool
}

func (f *fixtureClient) ConnectListAllDomains(int32, libvirt.ConnectListAllDomainsFlags) ([]libvirt.Domain, uint32, error) {
	return []libvirt.Domain{{Name: "gone", ID: 1}, {Name: "vm", ID: 2, UUID: libvirt.UUID{2}}, {Name: "off", ID: -1}}, 3, nil
}
func (f *fixtureClient) DomainGetXMLDesc(d libvirt.Domain, _ libvirt.DomainXMLFlags) (string, error) {
	if d.Name == "gone" {
		return "<broken>", nil
	}
	return "<domain><uuid>" + d.Name + "</uuid><devices><disk device='disk'><target dev='vda'/></disk><interface><target dev='tap0'/></interface></devices></domain>", nil
}
func (f *fixtureClient) DomainGetInfo(d libvirt.Domain) (uint8, uint64, uint64, uint16, uint64, error) {
	if d.ID < 0 {
		return 5, 6, 0, 2, 0, nil
	}
	if !f.fallback {
		panic("unexpected info RPC")
	}
	return 1, 6, 4, 2, 1500000000, nil
}
func (f *fixtureClient) DomainMemoryStats(libvirt.Domain, uint32, uint32) ([]libvirt.DomainMemoryStat, error) {
	if !f.fallback {
		panic("unexpected memory RPC")
	}
	return []libvirt.DomainMemoryStat{{Tag: int32(libvirt.DomainMemoryStatUsable), Val: 2}}, nil
}
func (f *fixtureClient) ConnectGetAllDomainStats(d []libvirt.Domain, stats, flags uint32) ([]libvirt.DomainStatsRecord, error) {
	f.calls.Add(1)
	batch := stats&uint32(libvirt.DomainStatsState) != 0
	if len(d) > 0 && !slices.ContainsFunc(d, func(d libvirt.Domain) bool { return d.UUID == libvirt.UUID{2} }) {
		return nil, nil
	}
	if f.fallback && batch {
		return nil, errors.New("batch unsupported")
	}
	r := libvirt.DomainStatsRecord{Dom: libvirt.Domain{UUID: libvirt.UUID{2}}}
	add := func(k string, v any) {
		r.Params = append(r.Params, libvirt.TypedParam{Field: k, Value: libvirt.TypedParamValue{D: typedParamULLong, I: v}})
	}
	if stats&uint32(libvirt.DomainStatsBlock) != 0 {
		add("balloon.current", uint64(4))
		add("balloon.maximum", uint64(6))
		add("balloon.usable", uint64(2))
		add("block.7.name", "vda")
		for n, k := range []string{"rd.reqs", "rd.bytes", "wr.reqs", "wr.bytes"} {
			add("block.7."+k, uint64(n+1))
		}
	}
	if stats&uint32(libvirt.DomainStatsVCPU) != 0 {
		add("vcpu.0.delay", uint64(250000000))
		add("vcpu.0.wait", uint64(100000000))
		add("vcpu.0.time", uint64(2000000000))
		add("vcpu.current", uint32(2))
	}
	if batch {
		add("net.3.name", "tap0")
		add("cpu.time", uint64(1500000000))
		add("state.state", int32(1))
		for n, k := range []string{"rx.bytes", "rx.pkts", "rx.errs", "rx.drop", "tx.bytes", "tx.pkts", "tx.errs", "tx.drop"} {
			add("net.3."+k, int64(n+5))
		}
	}
	return []libvirt.DomainStatsRecord{r}, nil
}
func (f *fixtureClient) DomainBlockStats(libvirt.Domain, string) (int64, int64, int64, int64, int64, error) {
	if !f.fallback {
		panic("unexpected block RPC")
	}
	return 1, 2, 3, 4, 0, nil
}
func (f *fixtureClient) DomainInterfaceStats(libvirt.Domain, string) (int64, int64, int64, int64, int64, int64, int64, int64, error) {
	if !f.fallback {
		panic("unexpected network RPC")
	}
	return 5, 6, 7, 8, 9, 10, 11, 12, nil
}
func TestBatchAndFallback(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		f := &fixtureClient{fallback: fallback}
		out := make(chan prometheus.Metric, 100)
		failures, err := (&LibvirtExporter{}).collectDomains(out, f, "compute")
		if failures != 1 || err != nil || f.calls.Load() != map[bool]int32{false: 2, true: 3}[fallback] {
			t.Fatalf("failures %d err %v calls %d", failures, err, f.calls.Load())
		}
		close(out)
		want := map[*prometheus.Desc]float64{
			libvirtDomainNumbers: 3, libvirtDomainState: 1, libvirtDomainInfoMaxMemDesc: 6144, libvirtDomainInfoMemoryDesc: 4096, libvirtDomainInfoNrVirtCpuDesc: 2, libvirtDomainInfoCpuTimeDesc: 1.5, libvirtDomainStatMemoryUsableBytesDesc: 2048,
			libvirtDomainVcpuTimeDesc: 2, libvirtDomainVcpuDelayDesc: .25, libvirtDomainVcpuWaitDesc: .1,
			libvirtDomainBlockRdReqDesc: 1, libvirtDomainBlockRdBytesDesc: 2, libvirtDomainBlockWrReqDesc: 3, libvirtDomainBlockWrBytesDesc: 4,
			libvirtDomainInterfaceRxBytesDesc: 5, libvirtDomainInterfaceRxPacketsDesc: 6, libvirtDomainInterfaceRxErrsDesc: 7, libvirtDomainInterfaceRxDropDesc: 8,
			libvirtDomainInterfaceTxBytesDesc: 9, libvirtDomainInterfaceTxPacketsDesc: 10, libvirtDomainInterfaceTxErrsDesc: 11, libvirtDomainInterfaceTxDropDesc: 12,
		}
		off := 0
		for m := range out {
			var v dto.Metric
			if err := m.Write(&v); err != nil {
				t.Fatal(err)
			}
			domain := ""
			for _, l := range v.Label {
				if l.GetName() == "domain" {
					domain = l.GetValue()
				}
			}
			if domain == "off" {
				off++
				continue
			}
			expected, ok := want[m.Desc()]
			got := v.Counter.GetValue() + v.Gauge.GetValue()
			if !ok || got != expected {
				t.Fatalf("%s got %v want %v", m.Desc(), got, expected)
			}
			delete(want, m.Desc())
		}
		if len(want) != 0 || off != 5 {
			t.Fatalf("missing %v inactive metrics %d", want, off)
		}
	}
}

func TestPrometheusNegotiation(t *testing.T) {
	r := prometheus.NewPedanticRegistry()
	r.MustRegister(&swapFixture{stats: []libvirt.DomainMemoryStat{{Tag: int32(libvirt.DomainMemoryStatSwapIn), Val: 1}}})
	for _, accept := range []string{"text/plain", "application/openmetrics-text;version=1.0.0, text/plain;q=0.5"} {
		req := httptest.NewRequest("GET", "/metrics", nil)
		req.Header.Set("Accept", accept)
		w := httptest.NewRecorder()
		promhttp.HandlerFor(r, promhttp.HandlerOpts{}).ServeHTTP(w, req)
		if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
			t.Fatal(w.Header())
		}
		for _, s := range []string{"# TYPE libvirt_domain_stat_memory_swap_in_bytes gauge", "# TYPE libvirt_domain_stat_memory_swap_in_bytes_total counter"} {
			if strings.Count(w.Body.String(), s) != 1 {
				t.Fatal(w.Body.String())
			}
		}
	}
}
func TestScrapeFailure(t *testing.T) {
	out := make(chan prometheus.Metric, 10)
	(&LibvirtExporter{uri: ""}).Collect(out)
	close(out)
	var ms []prometheus.Metric
	for m := range out {
		ms = append(ms, m)
	}
	v := gauges(t, ms)
	if len(v) != 4 || v[successDesc] != 0 || v[errorsDesc] != 1 {
		t.Fatal(v)
	}
}

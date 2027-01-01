package main

import (
	"errors"
	"io"
	"net"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitalocean/go-libvirt"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// An expired connection must end a call that libvirt never answers.
func TestSilentLibvirt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sock")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go io.Copy(io.Discard, c)
		}
	}()
	done := make(chan error, 1)
	go func() {
		_, _, err := (&LibvirtExporter{uri: path, driver: libvirt.QEMUSystem}).connectLibvirt(time.Second, 50*time.Millisecond)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("call outlived its connection")
	}
}

// frozenClient blocks like libvirtd. The first call that needs the frozen
// domain holds its job. NOWAIT calls skip it from then on, others wait.
type frozenClient struct {
	fixtureClient
	mu      sync.Mutex
	frozen  []string
	held    map[string]bool
	release chan struct{}
	blocked []string
}

func (f *frozenClient) ConnectListAllDomains(int32, libvirt.ConnectListAllDomainsFlags) ([]libvirt.Domain, uint32, error) {
	var ds []libvirt.Domain
	for i, name := range []string{"a", "b", "c", "d", "e", "f", "vm"} {
		ds = append(ds, libvirt.Domain{Name: name, ID: int32(i + 1), UUID: libvirt.UUID{byte(i + 10)}})
	}
	return ds, 7, nil
}

func (f *frozenClient) wait(name string) {
	f.mu.Lock()
	f.blocked = append(f.blocked, name)
	f.held[name] = true
	f.mu.Unlock()
	<-f.release
}

func (f *frozenClient) blockedCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.blocked)
}

func (f *frozenClient) isHeld(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.held[name]
}

func (f *frozenClient) DomainGetInfo(libvirt.Domain) (uint8, uint64, uint64, uint16, uint64, error) {
	return 1, 6, 4, 2, 1500000000, nil
}

func (f *frozenClient) ConnectGetAllDomainStats(d []libvirt.Domain, stats, flags uint32) ([]libvirt.DomainStatsRecord, error) {
	all, _, _ := f.ConnectListAllDomains(0, 0)
	if len(d) > 0 {
		all = d
	}
	var out []libvirt.DomainStatsRecord
	for _, dom := range all {
		frozen := slices.Contains(f.frozen, dom.Name)
		if frozen && stats&uint32(libvirt.DomainStatsBlock) != 0 && !f.isHeld(dom.Name) {
			f.wait(dom.Name)
			return nil, errors.New("closed")
		}
		records, _ := f.fixtureClient.ConnectGetAllDomainStats(nil, stats, flags)
		r := records[0]
		r.Dom = dom
		if frozen {
			r.Params = slices.DeleteFunc(r.Params, func(p libvirt.TypedParam) bool { return p.Field == "balloon.usable" || p.Field == "block.7.name" })
		}
		out = append(out, r)
	}
	return out, nil
}

func (f *frozenClient) DomainMemoryStats(d libvirt.Domain, _, _ uint32) ([]libvirt.DomainMemoryStat, error) {
	if !slices.Contains(f.frozen, d.Name) {
		return []libvirt.DomainMemoryStat{{Tag: int32(libvirt.DomainMemoryStatUsable), Val: 2}}, nil
	}
	f.wait(d.Name)
	return nil, errors.New("closed")
}

func (f *frozenClient) DomainBlockStats(d libvirt.Domain, _ string) (int64, int64, int64, int64, int64, error) {
	if slices.Contains(f.frozen, d.Name) {
		f.wait(d.Name)
	}
	return 1, 2, 3, 4, 0, nil
}

func TestFrozenDomain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &frozenClient{frozen: []string{"b"}, held: map[string]bool{}, release: make(chan struct{})}
		e := &LibvirtExporter{}
		scrape := func() (map[string]int, int, time.Duration) {
			out := make(chan prometheus.Metric, 1000)
			start := time.Now()
			failures, err := e.collectDomains(out, f, "compute")
			if err != nil {
				t.Fatal(err)
			}
			took := time.Since(start)
			close(out)
			count := map[string]int{}
			for m := range out {
				var v dto.Metric
				if err := m.Write(&v); err != nil {
					t.Fatal(err)
				}
				for _, l := range v.Label {
					if l.GetName() == "domain" {
						count[l.GetValue()]++
					}
				}
			}
			return count, failures, took
		}
		// The first scrape waits for one batch and one memory call, below the
		// default 10 second Prometheus timeout. Later scrapes never wait.
		for n, limit := range []time.Duration{batchTimeout + 4*batchTimeoutPerDomain + callTimeout, 0} {
			count, failures, took := scrape()
			if took != limit || failures != 1 {
				t.Fatalf("scrape %d took %s with %d failures", n, took, failures)
			}
			for _, name := range []string{"a", "c", "vm"} {
				if count[name] != 21 {
					t.Fatalf("scrape %d: %s has %d samples", n, name, count[name])
				}
			}
			if count["b"] != 16 {
				t.Fatalf("scrape %d: frozen domain has %d samples", n, count["b"])
			}
		}
		if n := f.blockedCalls(); n != 2 {
			t.Fatal("added calls for a stuck domain", n)
		}
		// Full statistics return as soon as the domain answers.
		f.frozen = nil
		if count, failures, took := scrape(); count["b"] != 21 || failures != 0 || took != 0 {
			t.Fatal(count, failures, took)
		}
		close(f.release)
	})
}

// One scrape must not use up the calls libvirtd accepts from a client.
func TestManyFrozenDomains(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &frozenClient{frozen: []string{"a", "b", "c", "d", "e", "f"}, held: map[string]bool{}, release: make(chan struct{})}
		out := make(chan prometheus.Metric, 1000)
		failures, err := (&LibvirtExporter{}).collectDomains(out, f, "compute")
		if err != nil || failures != 7 || f.blockedCalls() > 4+maxStuckCalls {
			t.Fatal(failures, err, f.blockedCalls())
		}
		close(f.release)
	})
}

func TestSplitActive(t *testing.T) {
	off := libvirt.Domain{ID: -1}
	for n := range 6 {
		ds := []libvirt.Domain{off}
		for i := range n {
			ds = append(ds, libvirt.Domain{ID: int32(i)}, off)
		}
		next := int32(0)
		parts := splitActive(ds)
		for _, part := range parts {
			for _, d := range part {
				if d.ID != next {
					t.Fatal(n, parts)
				}
				next++
			}
		}
		if next != int32(n) || len(parts) > 2 {
			t.Fatal(n, parts)
		}
	}
}

func TestBatchWithoutNowait(t *testing.T) {
	f := &oldLibvirt{}
	if _, err := batchStats(f, []libvirt.Domain{{ID: 1}}); err != nil || !slices.Equal(f.flags, []uint32{1<<29 | 1, 1}) {
		t.Fatal(f.flags, err)
	}
}

type oldLibvirt struct {
	domainClient
	flags []uint32
}

func (o *oldLibvirt) ConnectGetAllDomainStats(_ []libvirt.Domain, _, flags uint32) ([]libvirt.DomainStatsRecord, error) {
	o.flags = append(o.flags, flags)
	if flags&uint32(libvirt.ConnectGetAllDomainsStatsNowait) != 0 {
		return nil, errors.New("unsupported flags (0x20000000) in function qemuConnectGetAllDomainStats")
	}
	return nil, nil
}

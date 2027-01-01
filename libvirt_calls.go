package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/digitalocean/go-libvirt"
)

// A QEMU process that stops answering its monitor blocks every libvirt call
// that needs it. go-libvirt cannot cancel a call, so stop waiting instead. The
// abandoned goroutine ends when the scrape closes its connection.
const (
	batchTimeout          = 4 * time.Second
	batchTimeoutPerDomain = 20 * time.Millisecond
	callTimeout           = 2 * time.Second
	// Each abandoned call can hold a libvirtd worker for 30 seconds. Leave
	// a stuck domain alone for a while instead of adding one per scrape.
	stuckRetryInterval = time.Minute
	// libvirtd stops reading a client with 5 unanswered calls by default.
	maxStuckCalls = 3
)

var (
	errCallTimeout = errors.New("libvirt did not answer in time")
	errCallSkipped = errors.New("skipped because the domain or connection is not responding")
)

func bounded[T any](limit time.Duration, call func() (T, error)) (T, error) {
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		v, err := call()
		done <- result{v, err}
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.value, r.err
	case <-timer.C:
		var zero T
		return zero, fmt.Errorf("%w (%s)", errCallTimeout, limit)
	}
}

const batchGroups = libvirt.DomainStatsState | libvirt.DomainStatsCPUTotal | libvirt.DomainStatsVCPU |
	libvirt.DomainStatsInterface | libvirt.DomainStatsBalloon | libvirt.DomainStatsBlock

// Split the active domains between two concurrent batches. Two batches for the
// same domain would compete for its job, so NOWAIT would skip healthy domains.
func splitActive(domains []libvirt.Domain) [][]libvirt.Domain {
	var active []libvirt.Domain
	for _, d := range domains {
		if d.ID >= 0 {
			active = append(active, d)
		}
	}
	half := (len(active) + 1) / 2
	if half == len(active) {
		return [][]libvirt.Domain{active}
	}
	return [][]libvirt.Domain{active[:half], active[half:]}
}

// Query several domains. NOWAIT omits details of a domain that is busy
// instead of waiting for it. The first call after a QEMU process freezes still
// hangs because no job is pending yet. A retry then skips that domain.
func batchStats(l domainClient, domains []libvirt.Domain) ([]libvirt.DomainStatsRecord, error) {
	limit := batchTimeout + time.Duration(len(domains))*batchTimeoutPerDomain
	flags := libvirt.ConnectGetAllDomainsStatsActive | libvirt.ConnectGetAllDomainsStatsNowait
	query := func() ([]libvirt.DomainStatsRecord, error) {
		return bounded(limit, func() ([]libvirt.DomainStatsRecord, error) {
			return l.ConnectGetAllDomainStats(domains, uint32(batchGroups), uint32(flags))
		})
	}
	records, err := query()
	switch {
	case errors.Is(err, errCallTimeout):
		logger.Warn("batch stats timed out, retrying without the busy domain", "err", err)
		records, err = query()
	case err != nil && strings.Contains(err.Error(), "unsupported flags"):
		// NOWAIT requires libvirt 4.5.
		flags = libvirt.ConnectGetAllDomainsStatsActive
		records, err = query()
	}
	return records, err
}

// Remember stuck domains across scrapes.
func (e *LibvirtExporter) isStuck(id libvirt.UUID) bool {
	e.stuckMu.Lock()
	defer e.stuckMu.Unlock()
	return time.Now().Before(e.stuckUntil[id])
}

func (e *LibvirtExporter) markStuck(id libvirt.UUID) {
	e.stuckMu.Lock()
	defer e.stuckMu.Unlock()
	now := time.Now()
	for other, until := range e.stuckUntil {
		if !now.Before(until) {
			delete(e.stuckUntil, other)
		}
	}
	if e.stuckUntil == nil {
		e.stuckUntil = make(map[libvirt.UUID]time.Time)
	}
	e.stuckUntil[id] = now.Add(stuckRetryInterval)
}

// domainCalls limits the individual calls for one domain. After one timeout
// the remaining calls for that domain fail immediately.
type domainCalls struct {
	domainClient
	skip    bool
	onStuck func()
}

func guard[T any](c *domainCalls, call func() (T, error)) (T, error) {
	if c.skip {
		var zero T
		return zero, errCallSkipped
	}
	v, err := bounded(callTimeout, call)
	if errors.Is(err, errCallTimeout) {
		c.skip = true
		c.onStuck()
	}
	return v, err
}

func (c *domainCalls) DomainGetInfo(d libvirt.Domain) (uint8, uint64, uint64, uint16, uint64, error) {
	type info struct {
		state       uint8
		maxMem, mem uint64
		cpus        uint16
		cpuTime     uint64
	}
	v, err := guard(c, func() (v info, err error) {
		v.state, v.maxMem, v.mem, v.cpus, v.cpuTime, err = c.domainClient.DomainGetInfo(d)
		return
	})
	return v.state, v.maxMem, v.mem, v.cpus, v.cpuTime, err
}

func (c *domainCalls) ConnectGetAllDomainStats(d []libvirt.Domain, stats, flags uint32) ([]libvirt.DomainStatsRecord, error) {
	return guard(c, func() ([]libvirt.DomainStatsRecord, error) {
		return c.domainClient.ConnectGetAllDomainStats(d, stats, flags)
	})
}

func (c *domainCalls) DomainMemoryStats(d libvirt.Domain, maxStats, flags uint32) ([]libvirt.DomainMemoryStat, error) {
	return guard(c, func() ([]libvirt.DomainMemoryStat, error) {
		return c.domainClient.DomainMemoryStats(d, maxStats, flags)
	})
}

func (c *domainCalls) DomainBlockStats(d libvirt.Domain, target string) (int64, int64, int64, int64, int64, error) {
	v, err := guard(c, func() (v [5]int64, err error) {
		v[0], v[1], v[2], v[3], v[4], err = c.domainClient.DomainBlockStats(d, target)
		return
	})
	return v[0], v[1], v[2], v[3], v[4], err
}

func (c *domainCalls) DomainInterfaceStats(d libvirt.Domain, target string) (int64, int64, int64, int64, int64, int64, int64, int64, error) {
	v, err := guard(c, func() (v [8]int64, err error) {
		v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7], err = c.domainClient.DomainInterfaceStats(d, target)
		return
	})
	return v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7], err
}

package main

import (
	_ "embed"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/digitalocean/go-libvirt"
	"github.com/digitalocean/go-libvirt/socket/dialers"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/nguyenhuukhoi/prometheus-libvirt-exporter/libvirt_schema"
)

// The release build supplies the revision. Keep the version available to go build too.
var revision = "unknown"

//go:embed VERSION
var rawVersion string
var version = strings.TrimSpace(rawVersion)

var (
	buildInfo         = prometheus.NewDesc("libvirt_exporter_build_info", "Exporter release, source revision and Go toolchain.", []string{"version", "revision", "go_version"}, nil)
	durationDesc      = prometheus.NewDesc("libvirt_exporter_scrape_duration_seconds", "Time spent gathering libvirt metrics.", nil, nil)
	successDesc       = prometheus.NewDesc("libvirt_exporter_scrape_success", "One when the libvirt scrape completed without errors.", nil, nil)
	errorsDesc        = prometheus.NewDesc("libvirt_exporter_scrape_errors", "Failed libvirt operations in this scrape.", nil, nil)
	healthDescriptors = []*prometheus.Desc{buildInfo, durationDesc, successDesc, errorsDesc}
)

type domainClient interface {
	ConnectListAllDomains(int32, libvirt.ConnectListAllDomainsFlags) ([]libvirt.Domain, uint32, error)
	DomainGetXMLDesc(libvirt.Domain, libvirt.DomainXMLFlags) (string, error)
	DomainGetInfo(libvirt.Domain) (uint8, uint64, uint64, uint16, uint64, error)
	ConnectGetAllDomainStats([]libvirt.Domain, uint32, uint32) ([]libvirt.DomainStatsRecord, error)
	DomainMemoryStats(libvirt.Domain, uint32, uint32) ([]libvirt.DomainMemoryStat, error)
	DomainBlockStats(libvirt.Domain, string) (int64, int64, int64, int64, int64, error)
	DomainInterfaceStats(libvirt.Domain, string) (int64, int64, int64, int64, int64, int64, int64, int64, error)
}

func (e *LibvirtExporter) Collect(ch chan<- prometheus.Metric) {
	start := time.Now()
	failures, err := e.scrape(ch)
	if err != nil {
		failures++
		logger.Error("libvirt scrape failed", "err", err)
	}
	success := 0.
	if failures == 0 {
		success = 1
	}
	ch <- prometheus.MustNewConstMetric(buildInfo, prometheus.GaugeValue, 1, version, revision, runtime.Version())
	ch <- prometheus.MustNewConstMetric(errorsDesc, prometheus.GaugeValue, float64(failures))
	ch <- prometheus.MustNewConstMetric(successDesc, prometheus.GaugeValue, success)
	ch <- prometheus.MustNewConstMetric(durationDesc, prometheus.GaugeValue, time.Since(start).Seconds())
}

// Use the same transport, deadlines and authentication for checks and scrapes.
func (e *LibvirtExporter) openLibvirt() (*libvirt.Libvirt, func(), error) {
	return e.connectLibvirt(5*time.Second, 30*time.Second)
}

func (e *LibvirtExporter) connectLibvirt(dialTimeout, requestTimeout time.Duration) (*libvirt.Libvirt, func(), error) {
	conn, err := net.DialTimeout("unix", e.uri, dialTimeout)
	if err != nil {
		return nil, nil, err
	}
	// Close the connection instead of setting a read deadline. go-libvirt treats
	// an expired deadline as temporary and retries the read in a busy loop.
	expire := time.AfterFunc(requestTimeout, func() { conn.Close() })
	l := libvirt.NewWithDialer(dialers.NewAlreadyConnected(conn))
	if err = l.ConnectToURI(e.driver); err != nil {
		expire.Stop()
		conn.Close()
		return nil, nil, err
	}
	return l, func() {
		// Closing the socket ends the session in libvirtd. An RPC to say
		// goodbye could wait behind a call that never finishes.
		expire.Stop()
		conn.Close()
		<-l.Disconnected()
	}, nil
}

func (e *LibvirtExporter) scrape(ch chan<- prometheus.Metric) (int, error) {
	l, closeConn, err := e.openLibvirt()
	if err != nil {
		return 0, err
	}
	defer closeConn()
	host, err := l.ConnectGetHostname()
	if err != nil {
		return 0, err
	}
	ch <- prometheus.MustNewConstMetric(libvirtUpDesc, prometheus.GaugeValue, 1, host)
	return e.collectDomains(ch, l, host)
}

func readDomain(l domainClient, d libvirt.Domain) (domainMeta, error) {
	raw, err := l.DomainGetXMLDesc(d, 0)
	if err != nil {
		return domainMeta{}, err
	}
	var schema libvirt_schema.Domain
	if err = xml.Unmarshal([]byte(raw), &schema); err != nil {
		return domainMeta{}, err
	}
	nova := schema.Metadata.NovaInstance
	return domainMeta{domainName: d.Name, instanceName: nova.Name, instanceId: schema.UUID, flavorName: nova.Flavor.FlavorName,
		userName: nova.Owner.User.UserName, userId: nova.Owner.User.UserId, projectName: nova.Owner.Project.ProjectName, projectId: nova.Owner.Project.ProjectId,
		libvirtDomain: d, libvirtSchema: schema}, nil
}

func (e *LibvirtExporter) collectDomains(ch chan<- prometheus.Metric, l domainClient, host string) (int, error) {
	domains, _, err := l.ConnectListAllDomains(1, 0)
	if err != nil {
		return 0, err
	}
	ch <- prometheus.MustNewConstMetric(libvirtDomainNumbers, prometheus.GaugeValue, float64(len(domains)), host)
	var failures int
	var metadata []domainMeta
	// Overlap both batches with XML retrieval. Limit concurrency to two batch
	// calls per host regardless of VM count.
	batch := make(map[libvirt.UUID][]libvirt.TypedParam)
	stuck := 0
	markStuck := func(id libvirt.UUID) {
		stuck++
		e.markStuck(id)
	}
	parts := splitActive(domains)
	results := make(chan []libvirt.DomainStatsRecord, len(parts))
	for _, part := range parts {
		go func() {
			if len(part) == 0 {
				results <- nil
				return
			}
			records, err := batchStats(l, part)
			if err != nil {
				logger.Warn("batch stats unavailable, using individual RPCs", "err", err)
				records = nil
			}
			results <- records
		}()
	}
	for _, d := range domains {
		if stuck >= maxStuckCalls {
			failures++
			logger.Warn("domain metadata unavailable", "domain", d.Name, "err", errCallSkipped)
			continue
		}
		m, err := bounded(callTimeout, func() (domainMeta, error) { return readDomain(l, d) })
		if err != nil {
			failures++
			if errors.Is(err, errCallTimeout) {
				markStuck(d.UUID)
			}
			logger.Warn("domain metadata unavailable", "domain", d.Name, "err", err)
			continue
		}
		metadata = append(metadata, m)
	}
	for range parts {
		for _, r := range <-results {
			batch[r.Dom.UUID] = r.Params
		}
	}
	for _, m := range metadata {
		id := m.libvirtDomain.UUID
		calls := &domainCalls{domainClient: l, skip: stuck >= maxStuckCalls || e.isStuck(id), onStuck: func() { markStuck(id) }}
		failures += collectDomain(ch, calls, host, m, batch[id])
	}
	if e.rbd != nil {
		e.rbd.collect(ch, host, metadata)
	}
	return failures, nil
}

func collectDomain(ch chan<- prometheus.Metric, l domainClient, host string, m domainMeta, params []libvirt.TypedParam) int {
	d := m.libvirtDomain
	info, err := readStats(l, d, params)
	if err != nil {
		logger.Warn("domain info unavailable", "domain", d.Name, "err", err)
		return 1
	}
	labels := []string{m.domainName, m.instanceName, m.instanceId, m.flavorName, m.userName, m.userId, m.projectName, m.projectId, host}
	ch <- prometheus.MustNewConstMetric(libvirtDomainState, prometheus.GaugeValue, float64(info.state), append(labels, domainState[libvirt_schema.DomainState(info.state)])...)
	ch <- prometheus.MustNewConstMetric(libvirtDomainInfoMaxMemDesc, prometheus.GaugeValue, float64(info.maxMem)*1024, labels...)
	ch <- prometheus.MustNewConstMetric(libvirtDomainInfoMemoryDesc, prometheus.GaugeValue, float64(info.mem)*1024, labels...)
	ch <- prometheus.MustNewConstMetric(libvirtDomainInfoNrVirtCpuDesc, prometheus.GaugeValue, float64(info.cpus), labels...)
	ch <- prometheus.MustNewConstMetric(libvirtDomainInfoCpuTimeDesc, prometheus.CounterValue, float64(info.cpuTime)/1e9, labels...)
	if d.ID < 0 {
		return 0
	}
	failures := 0
	skipped := false
	fail := func(op string, err error) {
		// Report the calls skipped for one stuck domain once.
		if errors.Is(err, errCallTimeout) || errors.Is(err, errCallSkipped) {
			if skipped {
				return
			}
			skipped = true
		}
		failures++
		logger.Warn(op, "domain", d.Name, "err", err)
	}
	if !slices.ContainsFunc(params, func(p libvirt.TypedParam) bool { return strings.HasPrefix(p.Field, "vcpu.") }) {
		records, err := l.ConnectGetAllDomainStats([]libvirt.Domain{d}, uint32(libvirt.DomainStatsVCPU), 0)
		if err != nil {
			fail("vCPU stats unavailable", err)
		} else if len(records) > 0 {
			params = append(params, records[0].Params...)
		}
	}
	emitVCPU(ch, params, labels)
	stats := info.balloon
	if len(stats) == 0 {
		stats, err = l.DomainMemoryStats(d, domainMemoryStatsMax, 0)
	}
	if err != nil {
		fail("memory stats unavailable", err)
	} else {
		emitMemoryStats(ch, stats, labels)
	}
	devices := indexDevices(params)
	for _, disk := range m.libvirtSchema.Devices.Disks {
		target := disk.Target.Device
		if target == "" || disk.Device == "cdrom" || disk.Device == "fd" {
			continue
		}
		values, ok := devices.counters("block", target, blockFields)
		if !ok {
			rr, rb, wr, wb, _, err := l.DomainBlockStats(d, target)
			if err != nil {
				fail(fmt.Sprintf("block stats unavailable for %s", target), err)
				continue
			}
			values = []int64{rr, rb, wr, wb}
		}
		emitDevice(ch, append(labels, disk.Source.File, target), blockFields, values)
	}
	for _, iface := range m.libvirtSchema.Devices.Interfaces {
		target := iface.Target.Device
		if target == "" {
			continue
		}
		values, ok := devices.counters("net", target, netFields)
		if !ok {
			rxBytes, rxPackets, rxErrors, rxDrops, txBytes, txPackets, txErrors, txDrops, err := l.DomainInterfaceStats(d, target)
			if err != nil {
				fail(fmt.Sprintf("network stats unavailable for %s", target), err)
				continue
			}
			values = []int64{rxBytes, rxPackets, rxErrors, rxDrops, txBytes, txPackets, txErrors, txDrops}
		}
		emitDevice(ch, append(labels, iface.Source.Bridge, target), netFields, values)
	}
	return failures
}

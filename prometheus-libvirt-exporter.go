package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/digitalocean/go-libvirt"
	"github.com/nguyenhuukhoi/prometheus-libvirt-exporter/libvirt_schema"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	promversion "github.com/prometheus/common/version"
	"github.com/prometheus/exporter-toolkit/bootstrap"
)

var (
	logger = slog.Default()

	libvirtUpDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "", "up"),
		"Whether scraping libvirt's metrics was successful.",
		[]string{"host"},
		nil)

	libvirtDomainNumbers = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "", "domains_number"),
		"Number of the domain",
		[]string{"host"},
		nil)

	libvirtDomainState = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "", "domain_state_code"),
		"Code of the domain state",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host", "stateDesc"},
		nil)

	libvirtDomainInfoMaxMemDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_info", "maximum_memory_bytes"),
		"Maximum allowed memory of the domain, in bytes.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host"},
		nil)
	libvirtDomainInfoMemoryDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_info", "memory_usage_bytes"),
		"Memory usage of the domain, in bytes.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host"},
		nil)
	swapLabels                                  = []string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host"}
	libvirtDomainStatMemorySwapInBytesTotalDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_stat", "memory_swap_in_bytes_total"),
		"Total bytes read from swap space by the guest.", swapLabels, nil)
	libvirtDomainStatMemorySwapOutBytesTotalDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_stat", "memory_swap_out_bytes_total"),
		"Total bytes written to swap space by the guest.", swapLabels, nil)
	// Keep the original gauges for dashboards using the legacy names.
	libvirtDomainStatMemorySwapInBytesDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_stat", "memory_swap_in_bytes"),
		"Memory swap in of domain(the total amount of data read from swap space), in bytes.",
		swapLabels, nil)
	libvirtDomainStatMemorySwapOutBytesDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_stat", "memory_swap_out_bytes"),
		"Memory swap out of the domain(the total amount of memory written out to swap space), in bytes.",
		swapLabels, nil)
	libvirtDomainStatMemoryUnusedBytesDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_stat", "memory_unused_bytes"),
		"Memory unused of the domain, in bytes.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host"},
		nil)
	libvirtDomainStatMemoryAvailableInBytesDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_stat", "memory_available_bytes"),
		"Memory available of the domain, in bytes.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host"},
		nil)
	libvirtDomainStatMemoryUsableBytesDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_stat", "memory_usable_bytes"),
		"Memory usable of the domain(corresponds to 'Available' in /proc/meminfo), in bytes.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host"},
		nil)
	libvirtDomainStatMemoryRssBytesDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_stat", "memory_rss_bytes"),
		"Resident Set Size of the process running the domain, in bytes.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host"},
		nil)
	libvirtDomainStatMemoryDiskCachesBytesDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_stat", "memory_disk_caches_bytes"),
		"Memory of the domain that can be reclaimed without additional I/O, typically disk caches, in bytes.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host"},
		nil)
	libvirtDomainInfoNrVirtCpuDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_info", "virtual_cpus"),
		"Number of virtual CPUs for the domain.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host"},
		nil)
	libvirtDomainInfoCpuTimeDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_info", "cpu_time_seconds_total"),
		"Amount of CPU time used by the domain, in seconds.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host"},
		nil)

	libvirtDomainBlockRdBytesDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_block_stats", "read_bytes_total"),
		"Number of bytes read from a block device, in bytes.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host", "source_file", "target_device"},
		nil)
	libvirtDomainBlockRdReqDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_block_stats", "read_requests_total"),
		"Number of read requests from a block device.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host", "source_file", "target_device"},
		nil)
	libvirtDomainBlockWrBytesDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_block_stats", "write_bytes_total"),
		"Number of bytes written from a block device, in bytes.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host", "source_file", "target_device"},
		nil)
	libvirtDomainBlockWrReqDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_block_stats", "write_requests_total"),
		"Number of write requests from a block device.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host", "source_file", "target_device"},
		nil)

	//DomainInterface
	libvirtDomainInterfaceRxBytesDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_interface_stats", "receive_bytes_total"),
		"Number of bytes received on a network interface, in bytes.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host", "source_bridge", "target_device"},
		nil)
	libvirtDomainInterfaceRxPacketsDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_interface_stats", "receive_packets_total"),
		"Number of packets received on a network interface.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host", "source_bridge", "target_device"},
		nil)
	libvirtDomainInterfaceRxErrsDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_interface_stats", "receive_errors_total"),
		"Number of packet receive errors on a network interface.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host", "source_bridge", "target_device"},
		nil)
	libvirtDomainInterfaceRxDropDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_interface_stats", "receive_drops_total"),
		"Number of packet receive drops on a network interface.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host", "source_bridge", "target_device"},
		nil)
	libvirtDomainInterfaceTxBytesDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_interface_stats", "transmit_bytes_total"),
		"Number of bytes transmitted on a network interface, in bytes.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host", "source_bridge", "target_device"},
		nil)
	libvirtDomainInterfaceTxPacketsDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_interface_stats", "transmit_packets_total"),
		"Number of packets transmitted on a network interface.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host", "source_bridge", "target_device"},
		nil)
	libvirtDomainInterfaceTxErrsDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_interface_stats", "transmit_errors_total"),
		"Number of packet transmit errors on a network interface.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host", "source_bridge", "target_device"},
		nil)
	libvirtDomainInterfaceTxDropDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_interface_stats", "transmit_drops_total"),
		"Number of packet transmit drops on a network interface.",
		[]string{"domain", "instanceName", "instanceId", "flavorName", "userName", "userId", "projectName", "projectId", "host", "source_bridge", "target_device"},
		nil)

	domainState = map[libvirt_schema.DomainState]string{
		libvirt_schema.DOMAIN_NOSTATE:     "no state",
		libvirt_schema.DOMAIN_RUNNING:     "the domain is running",
		libvirt_schema.DOMAIN_BLOCKED:     "the domain is blocked on resource",
		libvirt_schema.DOMAIN_PAUSED:      "the domain is paused",
		libvirt_schema.DOMAIN_SHUTDOWN:    "the domain is being shut down",
		libvirt_schema.DOMAIN_SHUTOFF:     "the domain is shut off",
		libvirt_schema.DOMAIN_CRASHED:     "the domain is crashed",
		libvirt_schema.DOMAIN_PMSUSPENDED: "the domain is suspended by guest power management",
		libvirt_schema.DOMAIN_LAST:        "this enum value will increase over time as new events are added to the libvirt API",
	}
)

const domainMemoryStatsMax = 16

type domainMeta struct {
	domainName   string
	instanceName string
	instanceId   string
	flavorName   string

	userName string
	userId   string

	projectName string
	projectId   string

	libvirtDomain libvirt.Domain
	libvirtSchema libvirt_schema.Domain
}

// LibvirtExporter implements a Prometheus exporter for libvirt state.
type LibvirtExporter struct {
	uri    string
	driver libvirt.ConnectURI
	rbd    rbdSource

	stuckMu    sync.Mutex
	stuckUntil map[libvirt.UUID]time.Time
}

// NewLibvirtExporter creates a new Prometheus exporter for libvirt.
func NewLibvirtExporter(uri string, driver libvirt.ConnectURI) (*LibvirtExporter, error) {
	return &LibvirtExporter{
		uri:    uri,
		driver: driver,
	}, nil
}

func emitMemoryStats(ch chan<- prometheus.Metric, stats []libvirt.DomainMemoryStat, promLabels []string) {
	for _, stat := range stats {
		switch stat.Tag {
		case int32(libvirt.DomainMemoryStatSwapIn):
			value := float64(stat.Val) * 1024
			ch <- prometheus.MustNewConstMetric(libvirtDomainStatMemorySwapInBytesTotalDesc, prometheus.CounterValue, value, promLabels...)
			ch <- prometheus.MustNewConstMetric(libvirtDomainStatMemorySwapInBytesDesc, prometheus.GaugeValue, value, promLabels...)
		case int32(libvirt.DomainMemoryStatSwapOut):
			value := float64(stat.Val) * 1024
			ch <- prometheus.MustNewConstMetric(libvirtDomainStatMemorySwapOutBytesTotalDesc, prometheus.CounterValue, value, promLabels...)
			ch <- prometheus.MustNewConstMetric(libvirtDomainStatMemorySwapOutBytesDesc, prometheus.GaugeValue, value, promLabels...)
		case int32(libvirt.DomainMemoryStatUnused):
			ch <- prometheus.MustNewConstMetric(
				libvirtDomainStatMemoryUnusedBytesDesc,
				prometheus.GaugeValue,
				float64(stat.Val*1024),
				promLabels...)
		case int32(libvirt.DomainMemoryStatAvailable):
			ch <- prometheus.MustNewConstMetric(
				libvirtDomainStatMemoryAvailableInBytesDesc,
				prometheus.GaugeValue,
				float64(stat.Val*1024),
				promLabels...)
		case int32(libvirt.DomainMemoryStatUsable):
			ch <- prometheus.MustNewConstMetric(
				libvirtDomainStatMemoryUsableBytesDesc,
				prometheus.GaugeValue,
				float64(stat.Val*1024),
				promLabels...)
		case int32(libvirt.DomainMemoryStatRss):
			ch <- prometheus.MustNewConstMetric(
				libvirtDomainStatMemoryRssBytesDesc,
				prometheus.GaugeValue,
				float64(stat.Val*1024),
				promLabels...)
		case int32(libvirt.DomainMemoryStatDiskCaches):
			ch <- prometheus.MustNewConstMetric(
				libvirtDomainStatMemoryDiskCachesBytesDesc,
				prometheus.GaugeValue,
				float64(stat.Val*1024),
				promLabels...)
		}
	}
}

// Describe returns metadata for all Prometheus metrics that may be exported.
func (e *LibvirtExporter) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range healthDescriptors {
		ch <- desc
	}
	ch <- libvirtUpDesc
	ch <- libvirtDomainNumbers

	//domain info
	ch <- libvirtDomainState
	ch <- libvirtDomainInfoMaxMemDesc
	ch <- libvirtDomainInfoMemoryDesc
	ch <- libvirtDomainInfoNrVirtCpuDesc
	ch <- libvirtDomainInfoCpuTimeDesc

	//domain block
	ch <- libvirtDomainBlockRdBytesDesc
	ch <- libvirtDomainBlockRdReqDesc
	ch <- libvirtDomainBlockWrBytesDesc
	ch <- libvirtDomainBlockWrReqDesc

	//domain interface
	ch <- libvirtDomainInterfaceRxBytesDesc
	ch <- libvirtDomainInterfaceRxPacketsDesc
	ch <- libvirtDomainInterfaceRxErrsDesc
	ch <- libvirtDomainInterfaceRxDropDesc
	ch <- libvirtDomainInterfaceTxBytesDesc
	ch <- libvirtDomainInterfaceTxPacketsDesc
	ch <- libvirtDomainInterfaceTxErrsDesc
	ch <- libvirtDomainInterfaceTxDropDesc

	//domain mem stat
	ch <- libvirtDomainStatMemorySwapInBytesTotalDesc
	ch <- libvirtDomainStatMemorySwapOutBytesTotalDesc
	ch <- libvirtDomainStatMemorySwapInBytesDesc
	ch <- libvirtDomainStatMemorySwapOutBytesDesc
	ch <- libvirtDomainStatMemoryUnusedBytesDesc
	ch <- libvirtDomainStatMemoryAvailableInBytesDesc
	ch <- libvirtDomainStatMemoryUsableBytesDesc
	ch <- libvirtDomainStatMemoryRssBytesDesc
	ch <- libvirtDomainStatMemoryDiskCachesBytesDesc

	//domain vcpu
	ch <- libvirtDomainVcpuTimeDesc
	ch <- libvirtDomainVcpuWaitDesc
	ch <- libvirtDomainVcpuDelayDesc
	if e.rbd != nil {
		for _, desc := range e.rbd.descriptors() {
			ch <- desc
		}
	}
}

func main() {
	promversion.Version, promversion.Revision = version, revision
	app := kingpin.New("prometheus-libvirt-exporter", "Export libvirt domain metrics for Prometheus.")
	health := app.Flag("healthcheck", "Check the running web listener and libvirt connection, then exit.").Bool()
	check := app.Flag("check-config", "Check web, libvirt and optional Ceph access, then exit without listening.").Bool()
	uri := app.Flag("libvirt.uri", "Libvirt socket path.").Default("/var/run/libvirt/libvirt-sock-ro").String()
	driver := app.Flag("libvirt.driver", "Libvirt connection driver.").Default(string(libvirt.QEMUSystem)).String()
	rbd := registerRBDFlags(app)
	runner := bootstrap.New(bootstrap.Config{
		App:               app,
		Name:              app.Name,
		Description:       app.Help,
		DefaultAddress:    ":9000",
		ReadHeaderTimeout: 5 * time.Second,
		MetricsHandlerFactory: func(b *bootstrap.Bootstrap) (http.Handler, error) {
			logger = b.Logger
			if err := validateMetricsPath(b.MetricsPath); err != nil {
				return nil, err
			}
			exporter, err := NewLibvirtExporter(*uri, libvirt.ConnectURI(*driver))
			if err != nil {
				return nil, err
			}
			if *health {
				if *check {
					return nil, fmt.Errorf("choose either --healthcheck or --check-config")
				}
				return nil, exporter.checkHealth()
			}
			if *check {
				return nil, checkConfig(os.Stdout, exporter, *b.FlagConfig.WebConfigFile, *rbd)
			}
			if rbd.enabled {
				exporter.rbd, err = newRBDSource(*rbd)
				if err != nil {
					return nil, fmt.Errorf("invalid Ceph RBD configuration: %w", err)
				}
				logRBDFileIssues(exporter.rbd)
			}
			if err := b.Registry.Register(exporter); err != nil {
				return nil, err
			}
			mux := http.NewServeMux()
			mux.Handle("GET /", promhttp.HandlerFor(b.Registry, promhttp.HandlerOpts{}))
			return mux, nil
		},
	})
	// Toolkit v0.21 enables profiling by default. Keep it opt-in.
	app.GetFlag("web.enable-pprof").Default("false")
	if err := normalizeFlags(os.Args[1:]); err != nil {
		logger.Error("invalid arguments", "err", err)
		os.Exit(1)
	}
	if err := runner.Run(); err != nil && err != errCheckPassed {
		logger.Error("exporter failed", "err", err)
		os.Exit(1)
	}
}

// The previous Go flag parser also accepted -name and -name=value.
func normalizeFlags(args []string) error {
	for i, arg := range args {
		if arg == "--" {
			break
		}
		if len(arg) > 2 && arg[0] == '-' && arg[1] != '-' {
			arg = "-" + arg
			args[i] = arg
		}
		// Kingpin requires --no-flag for an explicit false.
		name, value, ok := strings.Cut(arg, "=")
		if ok && name == "--collector.ceph-rbd" {
			enabled, err := strconv.ParseBool(value)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			args[i] = name
			if !enabled {
				args[i] = "--no-collector.ceph-rbd"
			}
		}
	}
	return nil
}

func validateMetricsPath(p string) error {
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "{}?# \t\r\n") ||
		(p != path.Clean(p) && p != path.Clean(p)+"/") ||
		p == "/-/healthy" || p == "/-/ready" || p == "/debug/pprof" || strings.HasPrefix(p, "/debug/pprof/") {
		return fmt.Errorf("invalid or reserved metrics path %q", p)
	}
	return nil
}

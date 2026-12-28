package main

import (
	"strconv"
	"strings"

	"github.com/digitalocean/go-libvirt"
	"github.com/prometheus/client_golang/prometheus"
)

const (
	typedParamULLong = uint32(libvirt.TypedParamUllong)

	// libvirt reports vcpu.<n>.time, .wait and .delay in nanoseconds. The
	// exporter's existing cpu_time metric already divides by the same constant.
	nanosecondsPerSecond = 1e9
)

// Same label set as every other domain metric, plus the vCPU index appended
// last — mirroring how libvirtDomainState appends stateDesc.
var vcpuStatLabels = []string{
	"domain", "instanceName", "instanceId", "flavorName",
	"userName", "userId", "projectName", "projectId",
	"host", "vcpu",
}

var (
	libvirtDomainVcpuTimeDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_vcpu", "time_seconds_total"),
		"Time this virtual CPU spent running, in seconds.",
		vcpuStatLabels,
		nil)

	libvirtDomainVcpuWaitDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_vcpu", "wait_seconds_total"),
		"Time this virtual CPU wanted to run while the host scheduler ran something else, in seconds.",
		vcpuStatLabels,
		nil)

	libvirtDomainVcpuDelayDesc = prometheus.NewDesc(
		prometheus.BuildFQName("libvirt", "domain_vcpu", "delay_seconds_total"),
		"Time this virtual CPU thread was enqueued by the host scheduler but waited in the run queue instead of running, in seconds. This is what the guest sees as steal time.",
		vcpuStatLabels,
		nil)
)

// parseVcpuStatField splits "vcpu.3.delay" into ("3", "delay").
//
// The reply also carries aggregate fields with no index (vcpu.current,
// vcpu.maximum); those are rejected here so the caller can ignore them.
func parseVcpuStatField(field string) (index string, suffix string, ok bool) {
	if !strings.HasPrefix(field, "vcpu.") {
		return "", "", false
	}

	rest := strings.TrimPrefix(field, "vcpu.")
	dot := strings.IndexByte(rest, '.')
	if dot <= 0 {
		return "", "", false
	}

	index, suffix = rest[:dot], rest[dot+1:]
	if _, err := strconv.Atoi(index); err != nil {
		return "", "", false
	}

	return index, suffix, true
}

// vcpuStatValue extracts an unsigned long long typed parameter.
//
// The XDR decoder hands the value back as interface{}; accept both signednesses
// rather than silently dropping samples if decoding differs by version.
func vcpuStatValue(value libvirt.TypedParamValue) (uint64, bool) {
	if value.D != typedParamULLong {
		return 0, false
	}

	switch n := value.I.(type) {
	case uint64:
		return n, true
	case int64:
		if n < 0 {
			return 0, false
		}
		return uint64(n), true
	}

	return 0, false
}

func emitVCPU(ch chan<- prometheus.Metric, params []libvirt.TypedParam, promLabels []string) {
	for _, param := range params {
		index, suffix, ok := parseVcpuStatField(param.Field)
		if !ok {
			continue
		}

		var desc *prometheus.Desc
		switch suffix {
		case "time":
			desc = libvirtDomainVcpuTimeDesc
		case "wait":
			desc = libvirtDomainVcpuWaitDesc
		case "delay":
			desc = libvirtDomainVcpuDelayDesc
		default:
			// .state and .halted are not counters; skip them here.
			continue
		}

		raw, ok := vcpuStatValue(param.Value)
		if !ok {
			continue
		}

		// Build a fresh slice rather than append() onto promLabels: the
		// caller reuses that slice for every metric of this domain, and
		// appending in a loop could write through a shared backing array.
		labels := make([]string, 0, len(promLabels)+1)
		labels = append(labels, promLabels...)
		labels = append(labels, index)

		ch <- prometheus.MustNewConstMetric(
			desc,
			prometheus.CounterValue,
			float64(raw)/nanosecondsPerSecond,
			labels...)
	}
}

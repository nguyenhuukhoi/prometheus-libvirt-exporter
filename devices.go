package main

import (
	"github.com/digitalocean/go-libvirt"
	"github.com/prometheus/client_golang/prometheus"
	"math"
	"strings"
)

type deviceField struct {
	suffix string
	desc   *prometheus.Desc
}

var blockFields = []deviceField{
	{"rd.reqs", libvirtDomainBlockRdReqDesc}, {"rd.bytes", libvirtDomainBlockRdBytesDesc},
	{"wr.reqs", libvirtDomainBlockWrReqDesc}, {"wr.bytes", libvirtDomainBlockWrBytesDesc},
}
var netFields = []deviceField{
	{"rx.bytes", libvirtDomainInterfaceRxBytesDesc}, {"rx.pkts", libvirtDomainInterfaceRxPacketsDesc},
	{"rx.errs", libvirtDomainInterfaceRxErrsDesc}, {"rx.drop", libvirtDomainInterfaceRxDropDesc},
	{"tx.bytes", libvirtDomainInterfaceTxBytesDesc}, {"tx.pkts", libvirtDomainInterfaceTxPacketsDesc},
	{"tx.errs", libvirtDomainInterfaceTxErrsDesc}, {"tx.drop", libvirtDomainInterfaceTxDropDesc},
}

// The libvirt index is local to a stats record. Join its name to the XML target.
type deviceIndex struct {
	prefix map[string]string
	values map[string]int64
}

func indexDevices(params []libvirt.TypedParam) deviceIndex {
	i := deviceIndex{map[string]string{}, map[string]int64{}}
	for _, p := range params {
		kind, _, _ := strings.Cut(p.Field, ".")
		if kind != "net" && kind != "block" {
			continue
		}
		if prefix, ok := strings.CutSuffix(p.Field, "name"); ok {
			if name, ok := p.Value.I.(string); ok {
				i.prefix[kind+"/"+name] = prefix
			}
			continue
		}
		switch v := p.Value.I.(type) {
		case uint64:
			if v <= math.MaxInt64 {
				i.values[p.Field] = int64(v)
			}
		case int64:
			i.values[p.Field] = v
		}
	}
	return i
}
func (i deviceIndex) counters(kind, target string, fields []deviceField) ([]int64, bool) {
	prefix, ok := i.prefix[kind+"/"+target]
	if !ok {
		return nil, false
	}
	values := make([]int64, len(fields))
	for n, f := range fields {
		v, ok := i.values[prefix+f.suffix]
		if !ok {
			return nil, false
		}
		values[n] = v
	}
	return values, true
}
func emitDevice(ch chan<- prometheus.Metric, labels []string, fields []deviceField, values []int64) {
	for n, v := range values {
		// Individual libvirt RPCs return -1 for unsupported counters.
		if v >= 0 {
			ch <- prometheus.MustNewConstMetric(fields[n].desc, prometheus.CounterValue, float64(v), labels...)
		}
	}
}

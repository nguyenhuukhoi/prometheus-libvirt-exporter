package main

import (
	"github.com/digitalocean/go-libvirt"
)

// Keep units identical to DomainGetInfo and DomainMemoryStats until emission.
type domainStats struct {
	state       uint8
	maxMem, mem uint64
	cpus        uint16
	cpuTime     uint64
	balloon     []libvirt.DomainMemoryStat
}

var balloonTags = map[string]libvirt.DomainMemoryStatTags{
	libvirt.DomainStatsBalloonSwapIn:     libvirt.DomainMemoryStatSwapIn,
	libvirt.DomainStatsBalloonSwapOut:    libvirt.DomainMemoryStatSwapOut,
	libvirt.DomainStatsBalloonUnused:     libvirt.DomainMemoryStatUnused,
	libvirt.DomainStatsBalloonAvailable:  libvirt.DomainMemoryStatAvailable,
	libvirt.DomainStatsBalloonUsable:     libvirt.DomainMemoryStatUsable,
	libvirt.DomainStatsBalloonRss:        libvirt.DomainMemoryStatRss,
	libvirt.DomainStatsBalloonDiskCaches: libvirt.DomainMemoryStatDiskCaches,
}

// Do not confuse a missing field with a genuine zero. Older drivers can
// omit whole groups, in which case the individual API is the fallback.
func readStats(l domainClient, d libvirt.Domain, params []libvirt.TypedParam) (domainStats, error) {
	var s domainStats
	var stateOK, maxOK, memOK, cpuOK, timeOK bool
	for _, p := range params {
		switch p.Field {
		case libvirt.DomainStatsStateState:
			v, ok := p.Value.I.(int32)
			s.state, stateOK = uint8(v), ok
		case libvirt.DomainStatsVCPUCurrent:
			v, ok := p.Value.I.(uint32)
			s.cpus, cpuOK = uint16(v), ok
		case libvirt.DomainStatsCPUTime:
			s.cpuTime, timeOK = p.Value.I.(uint64)
		case libvirt.DomainStatsBalloonMaximum:
			s.maxMem, maxOK = p.Value.I.(uint64)
		case libvirt.DomainStatsBalloonCurrent:
			s.mem, memOK = p.Value.I.(uint64)
		default:
			if tag, ok := balloonTags[p.Field]; ok {
				if v, ok := p.Value.I.(uint64); ok {
					s.balloon = append(s.balloon, libvirt.DomainMemoryStat{Tag: int32(tag), Val: v})
				}
			}
		}
	}
	if !stateOK || !maxOK || !memOK || !cpuOK || !timeOK {
		var err error
		s.state, s.maxMem, s.mem, s.cpus, s.cpuTime, err = l.DomainGetInfo(d)
		return s, err
	}
	return s, nil
}

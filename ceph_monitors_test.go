package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseMonHost(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  []string
	}{
		{"[v2:192.0.2.11:3300/0,v1:192.0.2.11:6789/0] [v2:192.0.2.12:3300/0,v1:192.0.2.12:6789/0]", []string{"192.0.2.11:3300", "192.0.2.11:6789", "192.0.2.12:3300", "192.0.2.12:6789"}},
		{"[v2:[2001:db8::1]:3300/0, v1:[2001:db8::1]:6789/0]", []string{"[2001:db8::1]:3300", "[2001:db8::1]:6789"}},
		{"MON.example.; 192.0.2.1:6789,192.0.2.1:6789", []string{"mon.example:6789", "mon.example:3300", "192.0.2.1:6789"}},
		{"v1:mon1 v2:mon2 v2:mon3:4400/12", []string{"mon1:6789", "mon2:3300", "mon3:4400"}},
		{"[2001:db8::1]:6789", []string{"[2001:db8::1]:6789"}},
	} {
		got, err := parseMonHost(tc.input)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q: %v %v", tc.input, got, err)
		}
	}
	for _, input := range []string{"", ", ;", "mon:0", "mon:65536", "mon:", "mon:abc", "[v1:mon:6789", "mon:6789]", "[v1:mon:6789,]", "v3:mon:6789", "mon:6789/no", "0.0.0.0", "[::]:3300", "mon:6789/0/0", "-x"} {
		if _, err := parseMonHost(input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}

func TestDiscoveredMonitors(t *testing.T) {
	_, d := multiFixture(t)
	auto := strings.Replace(twoClusters, `    monitors: ["192.0.2.1:6789", "mon2.example:6789"]`, "", 1)
	raw := "[v2:192.0.2.1:3300/0,v1:192.0.2.1:6789/0] mon2.example:6789"
	calls := 0
	g, err := loadClusters(strings.NewReader(auto), func(c rbdConfig) (string, error) {
		calls++
		if c.conf != "/fast.conf" || c.user != "alice" {
			t.Fatal("manual override triggered discovery")
		}
		return raw, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		r := g.route(d.libvirtSchema.Devices.Disks[i].Source.Hosts)
		if r != g.collectors[i] {
			t.Fatal("wrong route", i)
		}
	}
	if calls != 1 || g.collectors[0].monHost != raw {
		t.Fatal("lost address vectors or unexpected lookup")
	}
	for _, bad := range []string{"", "malformed:0", "[2001:db8::1]:3300", "failure"} {
		_, err := loadClusters(strings.NewReader(auto), func(rbdConfig) (string, error) {
			if bad == "failure" {
				return "", fmt.Errorf("ceph-conf missing")
			}
			return bad, nil
		})
		if err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestLookupCephConf(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux CLI")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "ceph-conf")
	script := `#!/bin/sh
[ "$#" = 6 ] && [ "$1" = -c ] && [ "$2" = "/tmp/ceph test.conf" ] && [ "$3" = -n ] && [ "$4" = client.metrics ] && [ "$5" = --lookup ] && [ "$6" = mon_host ] || exit 1
echo "mon1:6789"
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	c := rbdConfig{user: "metrics", conf: "/tmp/ceph test.conf", timeout: time.Second}
	if got, err := lookupMonHost(c); err != nil || got != "mon1:6789" {
		t.Fatal(got, err)
	}
	c.user = "other"
	if _, err := lookupMonHost(c); err == nil {
		t.Fatal("ignored CLI failure")
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := lookupMonHost(c); err == nil {
		t.Fatal("ignored missing executable")
	}
}

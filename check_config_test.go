package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestCheckFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestExporterProcess$", "--", "--check-config", "--libvirt.uri="+os.Args[0], "--ceph.config.file=unused")
	cmd.Env = append(os.Environ(), "LIBVIRT_TEST_PROCESS=1")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "expected a Unix socket") || !strings.Contains(string(out), "requires --collector.ceph-rbd") {
		t.Fatalf("%v %s", err, out)
	}
}

func TestCheckHints(t *testing.T) {
	for err, hint := range map[error]string{
		os.ErrPermission: "socket",
		errors.New("Failed to find user record for uid '996'"):  "UID mapping",
		errors.New("Failed to find group record for gid '986'"): "GID mapping",
		errors.New("polkit denied"):                             "unix.monitor",
	} {
		if got := libvirtHint(err); !errors.Is(got, err) || !strings.Contains(got.Error(), hint) {
			t.Error(got)
		}
	}
}

func TestCheckImages(t *testing.T) {
	g, d := multiFixture(t)
	samples, n := checkSamples(g, g.collectors, []domainMeta{d, d})
	if len(samples) != 2 || n != 0 {
		t.Fatal(samples, n)
	}
	for r, image := range samples {
		if image != "volumes/shared" {
			t.Fatal(image)
		}
		r.run = func(_ context.Context, args ...string) ([]byte, error) {
			if !strings.HasSuffix(strings.Join(args, " "), " info volumes/shared --format json") {
				t.Fatal(args)
			}
			return []byte(infoJSON), nil
		}
		if err := r.probeImage(image); err != nil {
			t.Fatal(err)
		}
	}
	d.libvirtSchema.Devices.Disks[0].Source.Hosts = nil
	g.collectors[1].pools = map[string]bool{"other": true}
	if s, n := checkSamples(g, g.collectors, []domainMeta{d}); n != 1 || len(s) != 0 {
		t.Fatal(s, n)
	}
}

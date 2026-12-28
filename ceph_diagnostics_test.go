package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCephFailureProcess(t *testing.T) {
	if os.Getenv("CEPH_TEST_FAILURE") != "1" {
		return
	}
	fmt.Fprintln(os.Stderr, "handle_auth_bad_method\nno keyring found; disabled cephx authentication\nkey = SECRET_VALUE")
	os.Exit(13)
}

func TestCephCommandDiagnostics(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestCephFailureProcess$")
	cmd.Env = append(os.Environ(), "CEPH_TEST_FAILURE=1")
	_, err := cmd.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 13 {
		t.Fatal(err)
	}
	for _, tc := range []struct{ stderr, want string }{
		{string(exit.Stderr), "no keyring found"},
		{"keyring: permission denied", "keyring access denied"},
		{"handle_auth_bad_method", "authentication failed"},
		{"unable to open config file", "cannot open Ceph configuration"},
		{"unrecognized diagnostic", "access denied"},
	} {
		exit.Stderr = []byte(tc.stderr + " key = SECRET_VALUE")
		got := cephCommandError(err)
		if !errors.Is(got, err) || !strings.Contains(got.Error(), tc.want) || strings.Contains(got.Error(), "SECRET_VALUE") {
			t.Fatal(got)
		}
	}
}

func TestKeyringSections(t *testing.T) {
	c := rbdConfig{keyring: filepath.Join(t.TempDir(), "keyring"), user: "reader"}
	if err := checkKeyring(c); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		contents string
		valid    bool
	}{
		{"", false},
		{"[client.reader-other]\nkey = SECRET_VALUE\n# [client.reader]", false},
		{"[client.first]\nkey = SECRET_VALUE\n [client.reader] \nkey = SECRET_VALUE", true},
	} {
		if err := os.WriteFile(c.keyring, []byte(tc.contents), 0600); err != nil {
			t.Fatal(err)
		}
		err := checkKeyring(c)
		if (err == nil) != tc.valid || strings.Contains(fmt.Sprint(err), "SECRET_VALUE") {
			t.Fatal(err)
		}
	}
}

func TestRBDLogLimitAndFailureGauge(t *testing.T) {
	r, d := testRBD(t)
	var logs bytes.Buffer
	prev := logger
	logger = slog.New(slog.NewTextHandler(&logs, nil))
	defer func() { logger = prev }()
	r.config.conf = filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(r.config.conf, []byte("[global]"), 0600); err != nil {
		t.Fatal(err)
	}
	r.config.keyring = filepath.Join(t.TempDir(), "missing.keyring")
	logRBDFileIssues(r)
	for _, s := range []string{"file=keyring", "missing.keyring", "uid=", "gid=", "ceph_cluster=default"} {
		if !strings.Contains(logs.String(), s) {
			t.Fatal(logs.String())
		}
	}
	r.run = func(_ context.Context, args ...string) ([]byte, error) { return nil, errors.New("access denied") }
	domains := make([]domainMeta, 100)
	for i := range domains {
		domains[i] = d
	}
	for range 2 {
		logs.Reset()
		values := gauges(t, r.scan("compute", domains))
		if values[r.desc.errors] != 100 || strings.Count(logs.String(), "RBD query failed") != 1 || !strings.Contains(logs.String(), "suppressed=99") {
			t.Fatal(logs.String(), values)
		}
	}
	logs.Reset()
	n := 0
	r.run = func(_ context.Context, args ...string) ([]byte, error) { n++; return nil, fmt.Errorf("failure %d", n) }
	r.scan("compute", domains)
	if strings.Count(logs.String(), "RBD query failed") != 5 || !strings.Contains(logs.String(), "suppressed=95") {
		t.Fatal(logs.String())
	}
}

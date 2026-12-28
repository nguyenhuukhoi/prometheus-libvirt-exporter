package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"github.com/prometheus/exporter-toolkit/web"
	"golang.org/x/crypto/bcrypt"
)

// Exercise the real CLI and HTTP stack. Bootstrap.Run owns its listeners.
func TestExporterProcess(t *testing.T) {
	if os.Getenv("LIBVIRT_TEST_PROCESS") != "1" {
		return
	}
	os.Args = append([]string{os.Args[0]}, os.Args[3:]...)
	main()
}

func runWebTest(t *testing.T, flags ...string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	args := []string{"-test.run=^TestExporterProcess$", "--", "-web.listen-address=" + addr}
	if len(flags) == 0 || !strings.HasPrefix(flags[0], "--libvirt.uri=") {
		args = append(args, "--libvirt.uri="+filepath.Join(t.TempDir(), "missing.sock"))
	}
	cmd := exec.Command(os.Args[0], append(args, flags...)...)
	cmd.Env = append(os.Environ(), "LIBVIRT_TEST_PROCESS=1")
	var logs bytes.Buffer
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		cmd.Process.Kill()
		<-done
		if t.Failed() {
			t.Log(logs.String())
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			t.Fatal("exporter exited")
		default:
		}
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			return addr
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("exporter did not start")
	return ""
}

func TestWebAuth(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "web.yml")
	// Use a local test certificate and verify the server against that exact root.
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	cert := fixture.TLS.Certificates[0]
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	fixture.Close()
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string]*pem.Block{
		"tls.crt": {Type: "CERTIFICATE", Bytes: cert.Certificate[0]},
		"tls.key": {Type: "PRIVATE KEY", Bytes: key},
	} {
		if err := os.WriteFile(filepath.Join(dir, name), pem.EncodeToMemory(b), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig := func(password string) {
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		data := fmt.Sprintf("tls_server_config:\n  cert_file: tls.crt\n  key_file: tls.key\nbasic_auth_users:\n  reader: %s\n", hash)
		if err := os.WriteFile(config, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig("first")
	url := "https://" + runWebTest(t, "--web.config.file="+config, "-web.telemetry-path=/custom", "--web.disable-exporter-metrics")
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
	defer client.CloseIdleConnections()
	check := func(path, user, pass string, want int) {
		t.Helper()
		req, err := http.NewRequest("GET", url+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if user != "" {
			req.SetBasicAuth(user, pass)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want {
			t.Fatalf("%s status %d, want %d, read error %v", path, res.StatusCode, want, err)
		}
		if want == 401 && !strings.HasPrefix(res.Header.Get("WWW-Authenticate"), "Basic") {
			t.Fatal("missing challenge")
		}
		if want == 200 && path == "/custom" && !bytes.Contains(body, []byte("libvirt_exporter_scrape_success 0")) {
			t.Fatal("missing metrics")
		}
	}
	check("/", "", "", 401)
	check("/custom", "", "", 401)
	check("/custom", "reader", "bad", 401)
	check("/custom", "unknown", "first", 401)
	for _, path := range []string{"/-/healthy", "/-/ready"} {
		check(path, "", "", 401)
		check(path, "reader", "first", 200)
	}
	check("/metrics", "reader", "first", 404)
	check("/debug/pprof/", "reader", "first", 404)
	check("/", "reader", "first", 200)
	check("/custom", "reader", "first", 200)
	writeConfig("second")
	check("/custom", "reader", "first", 401)
	check("/custom", "reader", "second", 200)
	url = "http://" + runWebTest(t, "--web.telemetry-path=/custom")
	check("/custom", "", "", 200)
}

func TestBadWebConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "web.yml")
	if err := os.WriteFile(path, []byte("basic_auth_users:\n  reader: not-a-hash\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{path, path + ".missing"} {
		if err := web.Validate(file); err == nil {
			t.Errorf("accepted %s", file)
		}
	}
}

func TestBootstrapMetrics(t *testing.T) {
	for _, disable := range []bool{false, true} {
		flags := []string{"-collector.ceph-rbd=false", "--web.max-requests=1"}
		if disable {
			flags = append(flags, "--web.disable-exporter-metrics", "--web.enable-pprof")
		}
		base := "http://" + runWebTest(t, flags...)
		client := http.Client{Timeout: 5 * time.Second}
		get := func(path string, want int) string {
			t.Helper()
			resp, err := client.Get(base + path)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != want {
				t.Fatalf("%s: %d %v", path, resp.StatusCode, err)
			}
			return string(body)
		}
		if get("/-/healthy", 200) != "OK\n" || get("/-/ready", 200) != "OK\n" {
			t.Fatal("health endpoints")
		}
		if disable {
			get("/debug/pprof/", 200)
		} else {
			get("/debug/pprof/", 404)
		}
		body := get("/metrics", 200)
		if !strings.Contains(body, "libvirt_exporter_scrape_success 0") {
			t.Fatal("missing scrape status")
		}
		for _, prefix := range []string{"go_", "process_", "promhttp_"} {
			if strings.Contains(body, "\n"+prefix) == disable {
				t.Errorf("unexpected %s metrics, disabled=%v", prefix, disable)
			}
		}
	}
}

func TestBootstrapLimit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux libvirt socket")
	}
	socket := filepath.Join(t.TempDir(), "libvirt.sock")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	base := "http://" + runWebTest(t, "--libvirt.uri="+socket, "--web.max-requests=1")
	client := http.Client{Timeout: 8 * time.Second}
	status := func(path string) int {
		r, err := client.Get(base + path)
		if err != nil {
			return 0
		}
		r.Body.Close()
		return r.StatusCode
	}
	done := make(chan int, 1)
	go func() { done <- status("/metrics") }()
	l.SetDeadline(time.Now().Add(5 * time.Second))
	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if status("/metrics") != 503 || status("/-/ready") != 200 {
		t.Fatal("expected only concurrent scrape to be rejected")
	}
	c.Close()
	if <-done != 200 {
		t.Fatal("missing failed scrape metrics")
	}
}

func TestLegacyFlags(t *testing.T) {
	args := []string{"-collector.ceph-rbd=true", "--ceph.user=reader", "-ceph.timeout=15s", "-ceph.refresh-interval=2m", "--ceph.pools=vms,volumes", "--ceph.keyring=/test/key", "--ceph.conf=/test/conf"}
	if err := normalizeFlags(args); err != nil {
		t.Fatal(err)
	}
	app := kingpin.New("test", "")
	cfg := registerRBDFlags(app)
	if _, err := app.Parse(args); err != nil {
		t.Fatal(err)
	}
	if !cfg.enabled || cfg.user != "reader" || cfg.timeout != 15*time.Second || cfg.interval != 2*time.Minute || cfg.pools != "vms,volumes" || cfg.keyring != "/test/key" || cfg.conf != "/test/conf" {
		t.Fatalf("%+v", cfg)
	}
	if normalizeFlags([]string{"--collector.ceph-rbd=unknown"}) == nil {
		t.Fatal("accepted invalid boolean")
	}
	for _, p := range []string{"", "metrics", "/-/healthy", "/-/ready", "/debug/pprof/", "/a/{id}", "//metrics"} {
		if validateMetricsPath(p) == nil {
			t.Errorf("accepted %q", p)
		}
	}
}

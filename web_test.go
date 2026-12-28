package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/exporter-toolkit/web"
	"golang.org/x/crypto/bcrypt"
)

func runWebTest(t *testing.T, config string, handler http.Handler) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	srv := newWebServer(addr, "/custom", handler)
	done := make(chan error, 1)
	go func() { done <- web.Serve(l, srv, webFlags(addr, config), slog.Default()) }()
	t.Cleanup(func() {
		srv.Close()
		l.Close()
		if err := <-done; err != http.ErrServerClosed {
			t.Errorf("serve: %v", err)
		}
	})
	return addr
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
	var hits atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); fmt.Fprint(w, "metric 1") })
	url := "https://" + runWebTest(t, config, handler)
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
		if want == 200 && path == "/custom" && string(body) != "metric 1" {
			t.Fatal("missing metrics")
		}
	}
	check("/", "", "", 401)
	check("/custom", "", "", 401)
	check("/custom", "reader", "bad", 401)
	check("/custom", "unknown", "first", 401)
	if hits.Load() != 0 {
		t.Fatal("unauthorized requests triggered collection")
	}
	check("/", "reader", "first", 200)
	check("/custom", "reader", "first", 200)
	writeConfig("second")
	check("/custom", "reader", "first", 401)
	check("/custom", "reader", "second", 200)
	if hits.Load() != 2 {
		t.Fatal(hits.Load())
	}
	url = "http://" + runWebTest(t, "", handler)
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

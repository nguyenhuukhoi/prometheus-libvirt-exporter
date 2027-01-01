package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"
)

// The Docker probe runs in a separate process without the server's flags.
func (e *LibvirtExporter) checkHealth() error {
	address := os.Getenv("LIBVIRT_HEALTH_ADDRESS")
	if address == "" {
		address = "127.0.0.1:9000"
	}
	if err := checkListener(address, os.Getenv("LIBVIRT_HEALTH_MODE")); err != nil {
		return fmt.Errorf("web health check: %w", err)
	}
	probe := &LibvirtExporter{uri: e.uri, driver: e.driver}
	if socket := os.Getenv("LIBVIRT_HEALTH_SOCKET"); socket != "" {
		probe.uri = socket
	} else if probe.uri == "/var/run/libvirt/libvirt-sock-ro" {
		// The scratch image has no /var/run symlink.
		if _, err := os.Stat(probe.uri); os.IsNotExist(err) {
			probe.uri = "/run/libvirt/libvirt-sock-ro"
		}
	}
	l, closeConn, err := probe.connectLibvirt(2*time.Second, 4*time.Second)
	if err != nil {
		return fmt.Errorf("libvirt connection: %w", err)
	}
	defer closeConn()
	if _, err := l.ConnectGetHostname(); err != nil {
		return fmt.Errorf("libvirt hostname: %w", err)
	}
	return errCheckPassed
}

func checkListener(address, mode string) error {
	const timeout = 2 * time.Second
	switch mode {
	case "tcp":
		conn, err := net.DialTimeout("tcp", address, timeout)
		if err != nil {
			return err
		}
		return conn.Close()
	case "", "http":
	default:
		return fmt.Errorf("LIBVIRT_HEALTH_MODE must be http or tcp")
	}
	if _, _, err := net.SplitHostPort(address); err != nil {
		return err
	}
	endpoint := url.URL{Scheme: "http", Host: address, Path: "/-/healthy"}
	client := http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true},
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Get(endpoint.String())
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET /-/healthy returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4))
	if err != nil || string(body) != "OK\n" {
		return fmt.Errorf("unexpected /-/healthy response")
	}
	return nil
}

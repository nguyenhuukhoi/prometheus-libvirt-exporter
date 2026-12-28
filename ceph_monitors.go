package main

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Resolve once at startup using the same client and config as rbd. ceph-conf
// understands client-specific sections and includes without contacting a MON.
func lookupMonHost(c rbdConfig) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), min(c.timeout, 5*time.Second))
	defer cancel()
	out, err := exec.CommandContext(ctx, "ceph-conf", "-c", c.conf, "-n", "client."+c.user, "--lookup", "mon_host").Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		if fileErr := readableFile(c.conf); fileErr != nil {
			return "", fmt.Errorf("read Ceph config %s: %w", c.conf, fileErr)
		}
		return "", fmt.Errorf("ceph-conf for %s: %w (check ceph-common and mon_host or set monitors explicitly)", c.conf, cephCommandError(err))
	}
	return strings.TrimSpace(string(out)), nil
}

// Ceph lists monitors as individual addresses or vectors such as
// [v2:192.0.2.1:3300/0,v1:192.0.2.1:6789/0]. IPv6 has its own brackets.
func parseMonHost(raw string) ([]string, error) {
	var endpoints []string
	seen := map[string]bool{}
	// Split only outside brackets so the commas inside a vector stay intact.
	start, depth := 0, 0
	var entries []string
	for i, c := range raw {
		switch c {
		case '[':
			depth++
		case ']':
			depth--
		}
		if depth < 0 || depth > 2 {
			return nil, fmt.Errorf("malformed mon_host brackets")
		}
		if depth == 0 && (c == ',' || c == ';' || unicode.IsSpace(c)) {
			if i > start {
				entries = append(entries, raw[start:i])
			}
			start = i + len(string(c))
		}
	}
	if start < len(raw) {
		entries = append(entries, raw[start:])
	}
	if depth != 0 || len(entries) == 0 {
		return nil, fmt.Errorf("empty or malformed mon_host, set monitors explicitly")
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry, "[v1:") || strings.HasPrefix(entry, "[v2:") {
			if !strings.HasSuffix(entry, "]") {
				return nil, fmt.Errorf("invalid mon_host vector")
			}
			entry = entry[1 : len(entry)-1]
		}
		for _, token := range strings.Split(entry, ",") {
			addresses, err := monAddresses(strings.TrimSpace(token))
			if err != nil {
				return nil, err
			}
			for _, addr := range addresses {
				if !seen[addr] {
					seen[addr] = true
					endpoints = append(endpoints, addr)
				}
			}
		}
	}
	return endpoints, nil
}

func monAddresses(token string) ([]string, error) {
	invalid := fmt.Errorf("invalid mon_host endpoint %q", token)
	addr, nonce, hasNonce := strings.Cut(token, "/")
	if hasNonce {
		if _, err := strconv.ParseUint(nonce, 10, 32); err != nil {
			return nil, invalid
		}
	}
	proto := ""
	if strings.HasPrefix(addr, "v1:") || strings.HasPrefix(addr, "v2:") {
		proto, addr = addr[:2], addr[3:]
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
		if strings.HasPrefix(addr, "[") && strings.HasSuffix(addr, "]") {
			host = addr[1 : len(addr)-1]
			if ip, err := netip.ParseAddr(host); err != nil || !ip.Is6() {
				return nil, invalid
			}
		}
		if strings.Contains(host, ":") {
			if _, err := netip.ParseAddr(host); err != nil {
				return nil, invalid
			}
		}
		port = "6789"
		if proto == "v2" {
			port = "3300"
		}
		if proto == "" {
			// An unqualified MON host can use either standard messenger port.
			v1, v2 := monitorEndpoint(host, "6789"), monitorEndpoint(host, "3300")
			if v1 == "" || v2 == "" {
				return nil, invalid
			}
			return []string{v1, v2}, nil
		}
	}
	endpoint := monitorEndpoint(host, port)
	if endpoint == "" {
		return nil, invalid
	}
	return []string{endpoint}, nil
}

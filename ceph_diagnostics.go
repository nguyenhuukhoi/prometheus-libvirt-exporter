package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Never log raw CLI output. Ceph diagnostics can contain credentials or
// fragments of the config. Match known failures and use only fixed text.
func cephCommandError(err error) error {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return err
	}
	msg := strings.ToLower(string(exit.Stderr))
	var reason string
	switch {
	case strings.Contains(msg, "permission denied") && strings.Contains(msg, "keyring"):
		reason = "keyring access denied; check the file and parent directory permissions"
	case strings.Contains(msg, "no keyring found"), strings.Contains(msg, "unable to find a keyring"), strings.Contains(msg, "failed to locate a keyring"):
		reason = "no keyring found; check the keyring path and service account permissions"
	case strings.Contains(msg, "error parsing config"), strings.Contains(msg, "failed to parse config"):
		reason = "invalid Ceph configuration"
	case strings.Contains(msg, "unable to open config file"):
		reason = "cannot open Ceph configuration"
	case strings.Contains(msg, "handle_auth_bad_method"), strings.Contains(msg, "authentication failed"), strings.Contains(msg, "failed to authenticate"):
		reason = "authentication failed; check the client ID, keyring and monitor endpoints"
	case strings.Contains(msg, "permission denied"), strings.Contains(msg, "operation not permitted"), exit.ExitCode() == 13:
		reason = "access denied; check local file permissions, Ceph authentication and pool caps"
	case strings.Contains(msg, "no such file or directory"):
		reason = "file or RBD resource not found"
	case strings.Contains(msg, "connection refused"), strings.Contains(msg, "no route to host"):
		reason = "Ceph endpoint unreachable"
	case strings.Contains(msg, "timed out"):
		reason = "Ceph command timed out"
	default:
		return err
	}
	return fmt.Errorf("%w: %s", err, reason)
}

// Keyrings may contain more than one client. Do not include file contents
// in errors, even when parsing fails.
func checkKeyring(c rbdConfig) error {
	if err := readableFile(c.keyring); err != nil {
		return err
	}
	f, err := os.Open(c.keyring)
	if err != nil {
		return err
	}
	defer f.Close()
	expected := "client." + c.user
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "[") {
			continue
		}
		section, _, ok := strings.Cut(line[1:], "]")
		if ok && strings.TrimSpace(section) == expected {
			return nil
		}
	}
	if err := scanner.Err(); err != nil {
		return errors.New("cannot read keyring sections")
	}
	return fmt.Errorf("missing [%s] section in keyring", expected)
}

func rbdCollectors(source rbdSource) ([]*rbdCollector, *rbdClusters) {
	if group, ok := source.(*rbdClusters); ok {
		return group.collectors, group
	}
	return []*rbdCollector{source.(*rbdCollector)}, nil
}

func (r *rbdCollector) clusterName() string {
	if r.name == "" {
		return "default"
	}
	return r.name
}

// File issues should not disable libvirt or collectors for healthy clusters.
// The standalone check treats them as failures.
func logRBDFileIssues(source rbdSource) {
	collectors, _ := rbdCollectors(source)
	for _, r := range collectors {
		for kind, path := range map[string]string{"config": r.config.conf, "keyring": r.config.keyring} {
			if path == "" {
				continue
			}
			if err := readableFile(path); err != nil {
				logger.Error("Ceph file check failed", "ceph_cluster", r.clusterName(), "file", kind, "path", path, "uid", os.Geteuid(), "gid", os.Getegid(), "err", err)
			}
		}
	}
}

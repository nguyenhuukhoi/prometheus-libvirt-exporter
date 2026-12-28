package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/prometheus/exporter-toolkit/web"
)

// A handler factory must return an error to stop bootstrap before it binds.
var errCheckPassed = errors.New("configuration checks passed")

func checkConfig(out io.Writer, e *LibvirtExporter, webFile string, cfg rbdConfig) error {
	failed := false
	report := func(what string, err error) {
		if err != nil {
			failed = true
			fmt.Fprintf(out, "[FAIL] %s: %v\n", what, err)
			return
		}
		fmt.Fprintf(out, "[OK] %s\n", what)
	}
	fmt.Fprintf(out, "Checking as uid=%d gid=%d\n", os.Geteuid(), os.Getegid())
	if webFile != "" {
		err := web.Validate(webFile)
		if err != nil {
			err = errors.New("check file permissions, YAML, bcrypt hashes and TLS files")
		}
		report("web configuration "+webFile, err)
	}
	domains, err := e.checkLibvirt(cfg.enabled)
	report("libvirt "+e.uri, err)
	if !cfg.enabled && cfg.clustersFile != "" {
		report("Ceph", errors.New("--ceph.config.file requires --collector.ceph-rbd"))
	}
	if cfg.enabled {
		source, parseErr := newRBDSource(cfg)
		report("Ceph configuration", parseErr)
		_, cliErr := exec.LookPath("rbd")
		report("rbd CLI", cliErr)
		if parseErr == nil {
			var collectors []*rbdCollector
			var group *rbdClusters
			switch r := source.(type) {
			case *rbdCollector:
				collectors = []*rbdCollector{r}
			case *rbdClusters:
				group = r
				collectors = r.collectors
			}
			samples, unmatched := checkSamples(group, collectors, domains)
			if unmatched > 0 {
				report("Ceph routing", fmt.Errorf("%d disk(s) with unknown or mixed monitor endpoints", unmatched))
			}
			for _, r := range collectors {
				name := r.name
				if name == "" {
					name = "default"
				}
				prefix := "Ceph " + name + " "
				report(prefix+"config "+r.config.conf, readableFile(r.config.conf))
				if r.config.keyring != "" {
					report(prefix+"keyring "+r.config.keyring, readableFile(r.config.keyring))
				} else {
					fmt.Fprintf(out, "[WARN] %skeyring uses Ceph client defaults\n", prefix)
				}
				if err != nil || cliErr != nil || samples[r] == "" {
					fmt.Fprintf(out, "[WARN] %simage access unverified (no eligible disk or dependency unavailable)\n", prefix)
					continue
				}
				report(prefix+"rbd info", r.probeImage(samples[r]))
			}
		}
	}
	if failed {
		return errors.New("configuration check failed")
	}
	return errCheckPassed
}

func readableFile(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() == 0 {
		return errors.New("expected a non-empty regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return f.Close()
}

func libvirtHint(err error) error {
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "group record") || strings.Contains(msg, "unknown gid"):
		return fmt.Errorf("%w (check primary GID mapping in the libvirt daemon's namespace)", err)
	case strings.Contains(msg, "user record") || strings.Contains(msg, "unknown uid"):
		return fmt.Errorf("%w (check UID mapping in the libvirt daemon's namespace)", err)
	case errors.Is(err, os.ErrPermission):
		return fmt.Errorf("%w (check socket and parent directory permissions)", err)
	case strings.Contains(msg, "polkit") || strings.Contains(msg, "denied by policy"):
		return fmt.Errorf("%w (verify read-only authorization, including org.libvirt.unix.monitor if Polkit is enabled)", err)
	default:
		return err
	}
}

func (e *LibvirtExporter) checkLibvirt(readDisks bool) ([]domainMeta, error) {
	st, err := os.Stat(e.uri)
	if err != nil {
		return nil, libvirtHint(err)
	}
	if st.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("expected a Unix socket")
	}
	l, closeConn, err := e.openLibvirt()
	if err != nil {
		return nil, libvirtHint(err)
	}
	defer closeConn()
	if _, err = l.ConnectGetHostname(); err != nil {
		return nil, libvirtHint(err)
	}
	domains, _, err := l.ConnectListAllDomains(1, 0)
	if err != nil {
		return nil, libvirtHint(err)
	}
	if !readDisks {
		return nil, nil
	}
	var result []domainMeta
	for _, d := range domains {
		if d.ID < 0 {
			continue
		}
		m, err := readDomain(l, d)
		if err != nil {
			return nil, fmt.Errorf("domain XML for %s: %w", d.Name, libvirtHint(err))
		}
		result = append(result, m)
	}
	return result, nil
}

// Select at most one active, allowed image per cluster. Never fall back to
// another cluster on an ambiguous monitor match.
func checkSamples(group *rbdClusters, collectors []*rbdCollector, domains []domainMeta) (map[*rbdCollector]string, int) {
	images := map[*rbdCollector]string{}
	unmatched := 0
	for _, d := range domains {
		for _, disk := range d.libvirtSchema.Devices.Disks {
			if disk.Device != "disk" || disk.Source.Protocol != "rbd" {
				continue
			}
			r := collectors[0]
			if group != nil {
				r = group.route(disk.Source.Hosts)
			}
			if r == nil {
				unmatched++
				continue
			}
			if images[r] == "" && r.allows(disk.Source.Name) {
				images[r] = disk.Source.Name
			}
		}
	}
	return images, unmatched
}

func (r *rbdCollector) probeImage(image string) error {
	var info struct {
		ID   string
		Size *uint64
	}
	if err := r.query("info", image, &info); err != nil {
		return fmt.Errorf("%w (verify client ID, keyring, pool permissions and monitor connectivity)", err)
	}
	if info.ID == "" || info.Size == nil {
		return errors.New("incomplete image info")
	}
	return nil
}

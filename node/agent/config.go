package agent

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	machineIDPath  = "/host/etc/machine-id"
	kernelHostname = "/proc/sys/kernel/hostname"
)

var hostnamePaths = []string{"/host/etc/hostname", kernelHostname}

// Config is what the agent reports about this server besides what it observes.
type Config struct {
	Labels    map[string]string
	MachineID string
	Hostname  string
}

var errNoMachineID = errors.New("no machine id: mount the host's /etc/machine-id at /host/etc/machine-id")

// ConfigFromEnv reads MERIDIAN_LABELS and the host's machine id and hostname.
func ConfigFromEnv() (Config, error) {
	labels, err := parseLabels(os.Getenv("MERIDIAN_LABELS"))
	if err != nil {
		return Config{}, err
	}
	machineID := firstFile([]string{machineIDPath})
	if machineID == "" {
		return Config{}, errNoMachineID
	}
	return Config{
		Labels:    labels,
		MachineID: machineID,
		Hostname:  firstFile(hostnamePaths),
	}, nil
}

func parseLabels(raw string) (map[string]string, error) {
	labels := map[string]string{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, value, found := strings.Cut(part, "=")
		key = strings.TrimSpace(key)
		if !found || key == "" {
			return nil, fmt.Errorf("MERIDIAN_LABELS: %q is not key=value", part)
		}
		labels[key] = strings.TrimSpace(value)
	}
	return labels, nil
}

func firstFile(paths []string) string {
	for _, path := range paths {
		text, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		trimmed := strings.TrimSpace(string(text))
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

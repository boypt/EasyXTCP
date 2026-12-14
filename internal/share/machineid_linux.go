//go:build linux

package share

import (
	"os"
	"strings"
)

// platformMachineID reads the Linux machine id: /etc/machine-id first,
// /var/lib/dbus/machine-id as fallback. Empty when neither is readable.
func platformMachineID() string {
	for _, p := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if id := strings.TrimSpace(string(raw)); id != "" {
			return id
		}
	}
	return ""
}

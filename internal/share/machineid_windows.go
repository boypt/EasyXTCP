//go:build windows

package share

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// platformMachineID reads the Windows MachineGuid
// (HKLM\SOFTWARE\Microsoft\Cryptography\MachineGuid). Empty on failure.
func platformMachineID() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, err := k.GetStringValue("MachineGuid")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

package share

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// readMachineID returns the OS machine identity (platformMachineID per build).
// It is a variable so tests can inject a fake machine id.
var readMachineID = platformMachineID

// deviceUserTag derives the stable frp user for this device + OS user:
// "<os-user-tag>-<first 16 hex of sha256(domain, machineID, os-user-tag)>".
// The tag isolates OS users on a shared machine (same machine id, different
// users get different frp users), dots become dashes so they never blur with
// the user.proxy separator on frps, and only the hash is exposed — never the
// raw machine id. Returns "" when no machine id is readable (fallback mode).
func deviceUserTag() string {
	id := strings.TrimSpace(readMachineID())
	if id == "" {
		return ""
	}
	tag := cacheUserTag()
	sum := sha256.Sum256([]byte("easyxtcp-device-v1\x00" + id + "\x00" + tag))
	return strings.ReplaceAll(tag, ".", "-") + "-" + hex.EncodeToString(sum[:])[:16]
}

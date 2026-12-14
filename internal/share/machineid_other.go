//go:build !linux && !windows

package share

// platformMachineID has no source on unsupported platforms; deviceUserTag
// falls back to the random-suffix user cached in the temp directory.
func platformMachineID() string { return "" }

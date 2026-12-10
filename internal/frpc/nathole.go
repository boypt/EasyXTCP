package frpc

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
	"xfrp/internal/i18n"
)

// DefaultNATStunServer is frp's built-in default STUN (identical to the natHoleStunServer default of frpc).
// When server.toml does not configure natHoleStunServer, NAT detection uses it, keeping the conclusion consistent with actual hole punching.
const DefaultNATStunServer = "stun.easyvoip.com:3478"

// NATInfo is the detection result of `frpc nathole discover`.
type NATInfo struct {
	Type     string // EasyNAT | HardNAT
	Behavior string // BehaviorNoChange | BehaviorIPChanged | BehaviorPortChanged | BehaviorBothChanged
	Public   bool   // whether this is a direct public network connection
	Raw      string // raw output (for display/troubleshooting)
}

// SuitableForP2P decides from the detection result whether this machine's environment suits hole punching:
// a direct public network connection or EasyNAT is suitable; HardNAT (address/port changes) has a low success rate and is not.
func SuitableForP2P(info NATInfo) bool {
	if info.Public {
		return true
	}
	return info.Type == "EasyNAT"
}

// DiscoverNAT calls frpc's nathole discover subcommand to detect this machine's NAT type.
// An empty stun uses the built-in default; timeout/execution failure returns err (callers should fail open and go dual-protocol).
func DiscoverNAT(binPath, stun string, timeout time.Duration) (NATInfo, error) {
	if stun == "" {
		stun = DefaultNATStunServer
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, "nathole", "discover", "--nat_hole_stun_server", stun)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	info, perr := ParseDiscoverOutput(string(out))
	if err != nil {
		if perr == nil {
			return info, fmt.Errorf(i18n.T("nathole discover failed: %v"), err)
		}
		return NATInfo{}, fmt.Errorf(i18n.T("nathole discover failed: %v (output: %s)"), err, strings.TrimSpace(string(out)))
	}
	if perr != nil {
		return NATInfo{}, perr
	}
	return info, nil
}

// ParseDiscoverOutput parses the discover output (pure function, unit-testable).
func ParseDiscoverOutput(out string) (NATInfo, error) {
	var info NATInfo
	info.Raw = out
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if v, ok := cutPrefix(line, "Your NAT type is:"); ok {
			info.Type = strings.TrimSpace(v)
		} else if v, ok := cutPrefix(line, "Behavior is:"); ok {
			if f := strings.Fields(strings.TrimSpace(v)); len(f) > 0 {
				info.Behavior = f[0]
			}
		} else if v, ok := cutPrefix(line, "Public Network:"); ok {
			info.Public = strings.EqualFold(strings.TrimSpace(v), "true")
		}
	}
	if info.Type == "" {
		return NATInfo{}, fmt.Errorf(i18n.T("NAT type not recognized (output: %s)"), strings.TrimSpace(out))
	}
	return info, nil
}

func cutPrefix(s, prefix string) (string, bool) {
	if strings.HasPrefix(s, prefix) {
		return strings.TrimPrefix(s, prefix), true
	}
	return "", false
}

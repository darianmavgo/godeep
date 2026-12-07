//go:build !godeep && !windows

package focus

import (
	"bufio"
	"net/netip"
	"os"
	"strings"
)

// dnsServers reads the nameservers from resolv.conf (macOS keeps
// /etc/resolv.conf in step with the current network).
func dnsServers() []string {
	f, err := os.Open("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) >= 2 && fs[0] == "nameserver" {
			if a, err := netip.ParseAddr(fs[1]); err == nil {
				out = append(out, netip.AddrPortFrom(a, 53).String())
			}
		}
	}
	return out
}

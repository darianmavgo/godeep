//go:build !godeep && windows

package focus

import (
	"net"
	"net/netip"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// dnsServers reads configured IPv4 and IPv6 DNS servers from Windows' TCP/IP
// registry keys without using unsafe pointers. Servers on currently up,
// non-loopback network interfaces are placed first, followed by any fallback
// interface or global DNS servers.
func dnsServers() []string {
	liveIPs := activeInterfaceIPs()
	var live, fallback []netip.Addr

	readInterfaces := func(basePath string) {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, basePath, registry.READ)
		if err != nil {
			return
		}
		defer k.Close()
		names, err := k.ReadSubKeyNames(-1)
		if err != nil {
			return
		}
		for _, sub := range names {
			sk, err := registry.OpenKey(k, sub, registry.READ)
			if err != nil {
				continue
			}
			var addrs []netip.Addr
			for _, valName := range []string{"NameServer", "DhcpNameServer"} {
				if v, _, err := sk.GetStringValue(valName); err == nil && strings.TrimSpace(v) != "" {
					addrs = append(addrs, parseDNSServerList(v)...)
				}
			}
			if len(addrs) > 0 {
				if interfaceKeyActive(sk, liveIPs) {
					live = append(live, addrs...)
				} else {
					fallback = append(fallback, addrs...)
				}
			}
			sk.Close()
		}
	}

	readInterfaces(`SYSTEM\CurrentControlSet\Services\Tcpip\Parameters\Interfaces`)
	readInterfaces(`SYSTEM\CurrentControlSet\Services\Tcpip6\Parameters\Interfaces`)

	if gk, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\Tcpip\Parameters`, registry.READ); err == nil {
		for _, valName := range []string{"NameServer", "DhcpNameServer"} {
			if v, _, err := gk.GetStringValue(valName); err == nil && strings.TrimSpace(v) != "" {
				fallback = append(fallback, parseDNSServerList(v)...)
			}
		}
		gk.Close()
	}

	seen := map[netip.Addr]bool{}
	var out []string
	appendUnique := func(addrs []netip.Addr) {
		for _, a := range addrs {
			if seen[a] {
				continue
			}
			seen[a] = true
			out = append(out, netip.AddrPortFrom(a, 53).String())
		}
	}
	appendUnique(live)
	appendUnique(fallback)
	return out
}

func activeInterfaceIPs() map[netip.Addr]bool {
	out := map[netip.Addr]bool{}
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			if addr, ok := netip.AddrFromSlice(ipNet.IP); ok {
				addr = addr.Unmap().WithZone("")
				if addr.IsValid() && !addr.IsLoopback() && !addr.IsUnspecified() {
					out[addr] = true
				}
			}
		}
	}
	return out
}

func interfaceKeyActive(sk registry.Key, liveIPs map[netip.Addr]bool) bool {
	if len(liveIPs) == 0 {
		return false
	}
	if ips, _, err := sk.GetStringsValue("IPAddress"); err == nil {
		for _, s := range ips {
			if a, err := netip.ParseAddr(strings.TrimSpace(s)); err == nil && liveIPs[a.Unmap().WithZone("")] {
				return true
			}
		}
	}
	for _, valName := range []string{"DhcpIPAddress", "IPAddress"} {
		if v, _, err := sk.GetStringValue(valName); err == nil {
			for _, a := range parseDNSServerList(v) {
				if liveIPs[a] {
					return true
				}
			}
		}
	}
	return false
}

//go:build !godeep

package sh

import (
	"net"
	"strings"
)

func hostLocalInterfaces() []localIface {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []localIface
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		var v4, v6 []string
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP == nil || ipn.IP.IsLoopback() {
				continue
			}
			if ipn.IP.To4() != nil {
				v4 = append(v4, ipn.String())
			} else if !ipn.IP.IsLinkLocalUnicast() {
				v6 = append(v6, ipn.String())
			}
		}
		if len(v4) == 0 && len(v6) == 0 && ifc.Flags&net.FlagUp == 0 {
			continue
		}
		state := "down"
		if ifc.Flags&net.FlagUp != 0 {
			state = "up"
		}
		all := append(v4, v6...)
		kind := "interface"
		low := strings.ToLower(ifc.Name)
		switch {
		case strings.Contains(low, "wi-fi") || strings.Contains(low, "wlan") || strings.HasPrefix(low, "wl"):
			kind = "wi-fi"
		case strings.Contains(low, "eth") || strings.HasPrefix(low, "en"):
			kind = "ethernet"
		case strings.Contains(low, "tailscale") || strings.HasPrefix(low, "utun") || strings.HasPrefix(low, "tun"):
			kind = "tunnel"
		}
		mac := ""
		if len(ifc.HardwareAddr) > 0 {
			mac = ifc.HardwareAddr.String()
		}
		out = append(out, localIface{
			Name:  ifc.Name,
			Kind:  kind,
			State: state,
			Addr:  strings.Join(all, ", "),
			MAC:   mac,
		})
	}
	return out
}

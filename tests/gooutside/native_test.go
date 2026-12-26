//go:build gooutside

package gooutside_live

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/gooutside"
	"godeep/tests/target"
)

// TestNativeConnectivity dials a running native godeep and reads
// proc:/version from it. A hosted tray (windows/amd64, darwin, linux)
// is not accepted. Set GOOUTSIDE_TARGET (or TARGET) to host:5640, or
// leave it unset and the test uses a real LAN beacon whose OS is godeep.
//
//	go test -tags gooutside -v -count=1 -timeout 2m -run TestNativeConnectivity ./tests/gooutside/
func TestNativeConnectivity(t *testing.T) {
	addrs := nativeCandidates(t)
	var errs []string
	for _, addr := range addrs {
		cl, cleanup, ver, err := confirmNative(t, addr)
		if err != nil {
			errs = append(errs, addr+": "+err.Error())
			t.Logf("%s: %v", addr, err)
			continue
		}
		defer cleanup()
		t.Logf("native godeep at %s: %s", addr, ver)
		t.Run("NPU", func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			out, err := cl.Exec(ctx, "selftest TestANE")
			if err != nil {
				t.Fatalf("selftest TestANE failed: %v\n%s", err, out)
			}
			r, ok := findSelftestResult(string(out), "TestANE")
			if !ok {
				t.Fatalf("no TestANE result in output:\n%s", out)
			}
			if r.Status != "PASS" {
				t.Fatalf("TestANE %s: %s\n%s", r.Status, r.Reason, out)
			}
			t.Log(r.Reason)
		})
		t.Run("Tailscale", func(t *testing.T) {
			wantTailnet := strings.TrimSpace(os.Getenv("GOOUTSIDE_TAILNET"))
			if wantTailnet == "" {
				wantTailnet = "darianmavgo.github"
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			out, err := cl.Exec(ctx, "selftest TestTailscale")
			if err != nil {
				t.Fatalf("selftest TestTailscale failed: %v\n%s", err, out)
			}
			r, ok := findSelftestResult(string(out), "TestTailscale")
			if !ok {
				t.Fatalf("no TestTailscale result in output:\n%s", out)
			}
			if r.Status != "PASS" {
				t.Fatalf("TestTailscale %s: %s\n%s", r.Status, r.Reason, out)
			}
			wantTag := "tailnet=" + strings.ToLower(wantTailnet)
			if !strings.Contains(strings.ToLower(r.Reason), wantTag) {
				t.Fatalf("TestTailscale reason %q does not confirm %s", r.Reason, wantTag)
			}
			t.Log(r.Reason)
		})
		t.Run("GomiumTelemetry", func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			mem, err := cl.Exec(ctx, "cat proc:/meminfo")
			if err != nil {
				t.Fatalf("cat proc:/meminfo failed: %v\n%s", err, mem)
			}
			memText := strings.TrimSpace(string(mem))
			if !strings.Contains(memText, "HeapAlloc") {
				t.Fatalf("proc:/meminfo missing HeapAlloc:\n%s", memText)
			}
			t.Logf("proc:/meminfo:\n%s", memText)
			if ps, err := cl.Exec(ctx, "ps"); err == nil {
				t.Logf("ps:\n%s", strings.TrimSpace(string(ps)))
			}
		})
		return
	}
	t.Fatalf("not connected to native godeep:\n%s", strings.Join(errs, "\n"))
}

func findSelftestResult(text, name string) (target.Result, bool) {
	results, ok := target.ParseSelftest(text)
	if !ok {
		return target.Result{}, false
	}
	for _, r := range results {
		if r.Name == name {
			return r, true
		}
	}
	return target.Result{}, false
}

func nativeCandidates(t *testing.T) []string {
	t.Helper()
	if addr := explicitTarget(); addr != "" {
		return []string{addr}
	}
	found := discoverNative(8 * time.Second)
	if len(found) == 0 {
		// The USB-C gadget address, when the cable is up. A refused
		// dial is a failed connect, not a stand-in.
		found = append(found, gooutside.USBAddr)
	}
	return found
}

func explicitTarget() string {
	for _, key := range []string{"GOOUTSIDE_TARGET", "TARGET"} {
		addr := strings.TrimSpace(os.Getenv(key))
		if addr == "" || addr == "usb" {
			continue
		}
		if addr == "usb-c" {
			return gooutside.USBAddr
		}
		if !strings.Contains(addr, ":") {
			addr = net.JoinHostPort(addr, strconv.Itoa(gooutside.DefaultPort))
		}
		return addr
	}
	return ""
}

// discoverNative sends a real discovery probe and collects peers that
// announce themselves as GOOS=godeep. Each address is that peer's
// gooutside port (5640), not a made-up endpoint.
func discoverNative(wait time.Duration) []string {
	pc, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		return nil
	}
	defer pc.Close()
	setBroadcast(pc)

	probe, _ := json.Marshal(gooutside.Beacon{Magic: gooutside.ProbeMagic, ID: "native-connectivity"})
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	_ = pc.SetReadDeadline(time.Now().Add(wait))
	sendProbe := func() {
		for _, dst := range announceTargets(gooutside.DiscoveryPort) {
			_, _ = pc.WriteTo(probe, dst)
		}
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		sendProbe()
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				sendProbe()
			}
		}
	}()
	defer func() {
		cancel()
		wg.Wait()
	}()

	seen := map[string]bool{}
	var out []string
	add := func(host string) {
		if host == "" || seen[host] {
			return
		}
		seen[host] = true
		out = append(out, net.JoinHostPort(host, strconv.Itoa(gooutside.DefaultPort)))
	}
	buf := make([]byte, 4096)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return out
		}
		var b gooutside.Beacon
		if json.Unmarshal(buf[:n], &b) != nil || b.Magic != gooutside.BeaconMagic || b.OS != "godeep" {
			continue
		}
		if ua, ok := from.(*net.UDPAddr); ok && ua.IP != nil {
			add(ua.IP.String())
		}
		add(b.TailscaleIP)
		if len(out) > 0 {
			return out
		}
	}
}

func announceTargets(port int) []*net.UDPAddr {
	seen := map[string]bool{}
	var out []*net.UDPAddr
	add := func(ip net.IP) {
		ip4 := ip.To4()
		if ip4 == nil {
			return
		}
		s := ip4.String()
		if seen[s] {
			return
		}
		seen[s] = true
		out = append(out, &net.UDPAddr{IP: ip4, Port: port})
	}
	add(net.IPv4bcast)
	add(net.ParseIP("239.255.56.45")) // gooutside discovery group
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipn.IP.To4()
			if ip4 == nil || len(ipn.Mask) != net.IPv4len {
				continue
			}
			bcast := make(net.IP, net.IPv4len)
			for i := 0; i < net.IPv4len; i++ {
				bcast[i] = ip4[i] | ^ipn.Mask[i]
			}
			add(bcast)
		}
	}
	return out
}

func confirmNative(t *testing.T, addr string) (*gooutside.Client, func(), string, error) {
	t.Helper()
	pc, err := net.ListenPacket("udp", ":0")
	if err != nil {
		return nil, nil, "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cl, err := gooutside.DialWithConfig(ctx, pc, addr, clientKey())
	if err != nil {
		pc.Close()
		return nil, nil, "", fmt.Errorf("dial: %w", err)
	}
	cleanup := func() {
		cl.Close()
		pc.Close()
	}
	if hi, err := cl.Hello(ctx); err == nil && hi.OS != "" && hi.OS != "godeep" {
		cleanup()
		return nil, nil, "", fmt.Errorf("hello OS %q, want godeep", hi.OS)
	}
	out, err := cl.Exec(ctx, "cat proc:/version")
	if err != nil {
		cleanup()
		return nil, nil, "", fmt.Errorf("exec: %w", err)
	}
	line := strings.TrimSpace(string(out))
	if !strings.Contains(line, "godeep/arm64") {
		cleanup()
		return nil, nil, "", fmt.Errorf("proc:/version %q is not native godeep/arm64", line)
	}
	return cl, cleanup, line, nil
}

// clientKey is the dev station's GoOutside key when one is on disk.
// Native godeep does not require it; a keyed listener does.
func clientKey() gooutside.ClientConfig {
	path := strings.TrimSpace(os.Getenv("GOOUTSIDE_KEY"))
	if path == "" {
		if root, err := target.RepoRoot(); err == nil {
			p := filepath.Join(root, "bin", "ssh", "id_ed25519")
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				path = p
			}
		}
	}
	if path == "" {
		return gooutside.ClientConfig{}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return gooutside.ClientConfig{}
	}
	priv, err := gooutside.ParseSSHPrivateKey(b)
	if err != nil {
		return gooutside.ClientConfig{}
	}
	return gooutside.ClientConfig{ClientKey: priv}
}

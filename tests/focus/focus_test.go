//go:build focus

//go:debug netdns=cgo

// Package focus checks that godeep's site blocker works on this computer
// now, against the real system (docs/Testing.md): the focus policy in the
// real godeep.db, the real /etc/hosts, the operating system's own
// resolver and real connections.
//
//	go test -tags focus -v -count=1 ./tests/focus/      (make check-focus)
//
// With a block running it checks that every blocked name resolves only to
// a sinkhole and can't be reached on 443, and that allowed exceptions still
// resolve normally. With no block it checks the hosts file holds no godeep
// section. Either way /etc/hosts must match the policy.
//
// netdns=cgo makes Go ask the system resolver (getaddrinfo, which on macOS
// goes through mDNSResponder) instead of Go's own, which reads /etc/hosts
// itself and so would accept the 0.0.0.0 lines macOS ignores: the bug that
// let x.com through on 2026-12-07.
package focus

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"godeep/apps/focus"
	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

func policy(t *testing.T) (focus.Policy, bool) {
	t.Helper()
	vol, err := hostdir.OpenUserData()
	if err != nil {
		t.Fatalf("godeep's user data: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pol, err := focus.Load(ctx, settings.Open(vol))
	if err != nil {
		t.Fatalf("focus policy from %s: %v", hostdir.UserData(), err)
	}
	active := pol.Active && time.Now().Before(pol.End)
	if active {
		t.Logf("block on until %s (%s left)", pol.End.Local().Format("15:04:05"), time.Until(pol.End).Truncate(time.Second))
	} else {
		t.Logf("no block running")
	}
	t.Logf("block list: %s", strings.Join(pol.Block, ", "))
	if len(pol.Allow) > 0 {
		t.Logf("allow list: %s", strings.Join(pol.Allow, ", "))
	}
	return pol, active
}

// The system resolver's answers for name.
func resolve(name string) ([]netip.Addr, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return (&net.Resolver{PreferGo: false}).LookupNetIP(ctx, "ip", name)
}

// A sinkhole: loopback (godeep's choice on macOS) or unspecified.
func sinkhole(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsUnspecified()
}

func TestHostsFileMatchesPolicy(t *testing.T) {
	pol, active := policy(t)
	hf, err := focus.PlanHosts(pol)
	if err != nil {
		t.Fatalf("reading the hosts file: %v", err)
	}
	have, _ := os.ReadFile(hf.Path)
	got := focus.SectionNames(string(have))
	t.Logf("%s blocks %d names; the policy wants %d", hf.Path, len(got), len(hf.Names))
	if !hf.InSync {
		t.Errorf("%s doesn't match the policy: it blocks %d names, the policy %d.\n"+
			"  Approve the change: GoDeep's Focus page (Block in All Apps…) or its menu bar item.",
			hf.Path, len(got), len(hf.Names))
	}
	if !active && strings.Contains(string(have), focus.MarkBegin) {
		t.Errorf("no block is running but %s still has godeep's section", hf.Path)
	}
	// The section must use this OS's sinkholes (macOS ignores 0.0.0.0/::).
	v4, v6 := focus.Sinkholes(runtime.GOOS)
	in := false
	for _, ln := range strings.Split(string(have), "\n") {
		f := strings.Fields(ln)
		switch {
		case strings.TrimSpace(ln) == focus.MarkBegin:
			in = true
		case strings.TrimSpace(ln) == focus.MarkEnd:
			in = false
		case in && len(f) == 2 && !strings.HasPrefix(f[0], "#") && f[0] != v4 && f[0] != v6:
			t.Errorf("%s: %s points at %s; on %s godeep blocks with %s and %s (an old section: approve the change)",
				hf.Path, f[1], f[0], runtime.GOOS, v4, v6)
		}
	}
}

func TestBlockedSitesDontResolve(t *testing.T) {
	pol, active := policy(t)
	if !active {
		t.Skip("no block running: nothing should be blocked (start one: shell `focus 25m`, or GoDeep's Focus page)")
	}
	names := focus.HostNames(pol)
	sort.Strings(names)
	var leaks []string
	for _, n := range names {
		// On macOS the resolver answers from DNS whatever /etc/hosts says,
		// and a browser's own DNS skips the hosts file everywhere. The
		// firewall (pf, nftables) refuses those addresses;
		// TestBlockedSitesCantConnect decides.
		firewalled := (runtime.GOOS == "darwin" || runtime.GOOS == "linux") && !focus.FirewallExempt(n)
		addrs, err := resolve(n)
		switch {
		case err != nil:
			// Not resolving at all also keeps a browser out.
			t.Logf("  %-28s blocked (doesn't resolve: %v)", n, shortErr(err))
		case allSink(addrs):
			t.Logf("  %-28s blocked → %s", n, join(addrs))
		case firewalled:
			t.Logf("  %-28s resolves → %s (the firewall's to refuse)", n, join(addrs))
		default:
			t.Logf("  %-28s REACHABLE → %s", n, join(addrs))
			leaks = append(leaks, fmt.Sprintf("%s → %s", n, join(addrs)))
		}
	}
	if len(leaks) > 0 {
		t.Errorf("%d of %d blocked names resolve to real addresses through the system resolver (browsers reach them):\n  %s",
			len(leaks), len(names), strings.Join(leaks, "\n  "))
	}
}

func TestBlockedSitesCantConnect(t *testing.T) {
	pol, active := policy(t)
	if !active {
		t.Skip("no block running")
	}
	// A real connection to 443 is a site a browser can open: that's the
	// test of a block, whichever half (hosts file or firewall) holds it.
	for _, n := range focus.HostNames(pol) {
		d := net.Dialer{Timeout: 3 * time.Second, Resolver: &net.Resolver{PreferGo: false}}
		c, err := d.Dial("tcp", net.JoinHostPort(n, "443"))
		if err != nil {
			t.Logf("  %-28s refused (%s)", n, shortErr(err))
			continue
		}
		remote := c.RemoteAddr().String()
		c.Close()
		ap, perr := netip.ParseAddrPort(remote)
		if perr == nil && sinkhole(ap.Addr()) {
			// Something on this computer listens on 443: the browser
			// reaches it, not the site. Blocked, but say so.
			t.Logf("  %-28s blocked, but a local server answered on %s", n, remote)
			continue
		}
		why := ""
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" || runtime.GOOS == "linux" {
			if focus.FirewallExempt(n) {
				why = " (kept out of the firewall: it shares Google's servers; only the hosts file blocks it)"
			} else {
				why = " (the firewall half isn't in force: open GoDeep's Focus page and apply the block)"
			}
		}
		t.Errorf("%s:443 connected to %s: the site is reachable%s", n, remote, why)
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" || runtime.GOOS == "linux" {
		addrs, _ := focus.PlanFirewall(context.Background(), pol)
		d := net.Dialer{Timeout: 2 * time.Second}
		for _, ip := range addrs {
			c, err := d.Dial("tcp", net.JoinHostPort(ip, "443"))
			if err != nil {
				t.Logf("  ip %-26s refused (%s)", ip, shortErr(err))
				continue
			}
			c.Close()
			t.Errorf("firewall bypass: direct IP %s:443 connected (a DoH browser like Chrome will bypass hosts and reach it)", ip)
		}
	}
}

func TestAllowedExceptionsStillResolve(t *testing.T) {
	pol, active := policy(t)
	if !active || len(pol.Allow) == 0 {
		t.Skip("no block running, or no allow-list exceptions")
	}
	for _, n := range pol.Allow {
		addrs, err := resolve(n)
		if err != nil {
			t.Logf("  %-28s doesn't resolve (%v): can't tell", n, shortErr(err))
			continue
		}
		if allSink(addrs) {
			t.Errorf("%s is on the allow list but resolves to %s", n, join(addrs))
		} else {
			t.Logf("  %-28s allowed → %s", n, join(addrs))
		}
	}
}

func allSink(as []netip.Addr) bool {
	for _, a := range as {
		if !sinkhole(a) {
			return false
		}
	}
	return len(as) > 0
}

func join(as []netip.Addr) string {
	s := make([]string, len(as))
	for i, a := range as {
		s[i] = a.Unmap().String()
	}
	return strings.Join(s, " ")
}

func shortErr(err error) string {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return dns.Err
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return "connection refused"
	}
	return err.Error()
}

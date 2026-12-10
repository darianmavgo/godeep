//go:build !godeep

package focus

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"godeep/pkg/settings"
)

// hostsMu keeps focusd and the shell from rewriting the hosts file at once.
var hostsMu sync.Mutex

// SyncHost makes the operating system's hosts file match the policy.
// An inactive policy removes focus's section. A permission failure is
// returned with the path; the caller still enforces the block inside godeep.
// An unchanged file returns an empty message.
func SyncHost(ctx context.Context, p Policy) (string, error) {
	return syncHostAt(ctx, p, hostsPath())
}

// SyncHostStore is SyncHost using the configured hosts_file from st when set.
func SyncHostStore(ctx context.Context, st *settings.Store, p Policy) (string, error) {
	return syncHostAt(ctx, p, ConfiguredHostsPath(ctx, st))
}

func defaultHostsPath() string { return hostsPath() }

func syncHostAt(ctx context.Context, p Policy, path string) (string, error) {
	if path == "" {
		return "", nil
	}
	hostsMu.Lock()
	defer hostsMu.Unlock()
	names := HostNames(p)
	changed, err := writeHosts(path, names)
	if err != nil && os.IsPermission(err) {
		changed, err = elevateHosts(ctx, path, names)
	}
	if err != nil {
		return "", fmt.Errorf("host file %s: %w (godeep's own network still enforces the block; system browsers need root on Linux and macOS, or an Administrator prompt on Windows)", path, err)
	}
	if !changed {
		return "", nil
	}
	note := flushDNS(ctx)
	if len(names) == 0 {
		return "cleared " + path + note, nil
	}
	msg := fmt.Sprintf("%d names in %s%s", len(names), path, note)
	if ips := AddressBlocks(p); len(ips) > 0 {
		msg += "; addresses stay blocked in godeep's network (" + join(ips) + ")"
	}
	return msg, nil
}

func join(ss []string) string {
	out := ss[0]
	for _, s := range ss[1:] {
		out += ", " + s
	}
	return out
}

// HostNote describes the hosts file for `focus` with no arguments.
func HostNote() string {
	return hostNoteAt(hostsPath())
}

// HostNoteStore is HostNote using the configured hosts_file from st when set.
func HostNoteStore(ctx context.Context, st *settings.Store) string {
	return hostNoteAt(ConfiguredHostsPath(ctx, st))
}

func hostNoteAt(path string) string {
	if path == "" {
		return "in-app network only (no host file on this platform)"
	}
	hostsMu.Lock()
	defer hostsMu.Unlock()
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("host file %s: %v", path, err)
	}
	n := SectionNames(string(b))
	if len(n) == 0 {
		return "host file " + path + ": no focus section"
	}
	return fmt.Sprintf("host file %s: %d names", path, len(n))
}

// HostsFile is what the system hosts file should hold for a policy:
// ApplySystem (system.go) has it written, as an administrator, when
// InSync is false.
type HostsFile struct {
	Path   string
	Want   string
	InSync bool
	Names  []string
	// Cleared is the file without godeep's section: what it goes back to
	// when the block ends.
	Cleared string
}

// PlanHosts reads the hosts file and returns what it should hold for p.
// It writes nothing.
func PlanHosts(p Policy) (HostsFile, error) {
	return planHostsAt(p, hostsPath())
}

// PlanHostsStore is PlanHosts using the configured hosts_file from st when set.
func PlanHostsStore(ctx context.Context, st *settings.Store, p Policy) (HostsFile, error) {
	return planHostsAt(p, ConfiguredHostsPath(ctx, st))
}

func planHostsAt(p Policy, path string) (HostsFile, error) {
	names := HostNames(p)
	if path == "" {
		return HostsFile{InSync: true, Names: names}, nil
	}
	prev, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return HostsFile{}, err
	}
	want := RewriteHosts(string(prev), names)
	return HostsFile{Path: path, Want: want, InSync: want == string(prev), Names: names,
		Cleared: RewriteHosts(string(prev), nil)}, nil
}

// PlanFirewall resolves the policy's blocked names, as SelfControl does
// when a block starts, and returns the
// addresses the host firewall should refuse and the names kept out (FirewallExempt).
// Supported on macOS (pf, PFAnchor), Windows (Windows Defender Firewall)
// and Linux (nftables, NFTTable), each loaded by godeep's own elevated
// side (root_*.go); elsewhere the hosts file holds and this returns nothing.
func PlanFirewall(ctx context.Context, p Policy) (addrs, exempt []string) {
	if (runtime.GOOS != "darwin" && runtime.GOOS != "windows" && runtime.GOOS != "linux") || !p.Active {
		return nil, nil
	}
	names, exempt := FirewallNames(p)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// DNS itself, not the system resolver, which answers with the hosts
	// file's sinkholes once the block's section holds (dnsquery.go); the
	// resolver is the fallback when no server answers. Merge system and public
	// resolvers and query authoritative NSes so rotating CDN pools yield all IPs.
	servers := mergeDNSServers(dnsServers())
	nsCache := make(map[string][]string, len(names))
	r := &net.Resolver{PreferGo: false}
	var found []netip.Addr
	for _, n := range names {
		nctx, ncancel := context.WithTimeout(ctx, 3*time.Second)
		as, err := lookupAllDNS(nctx, servers, n, nsCache)
		if (err != nil || len(as) == 0) && ctx.Err() == nil {
			as, err = r.LookupNetIP(nctx, "ip", n)
		}
		ncancel()
		if err == nil {
			found = append(found, as...)
		}
		if ctx.Err() != nil {
			break
		}
	}
	return FirewallAddrs(p, found), exempt
}

func writeHosts(path string, names []string) (bool, error) {
	prev, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	next := RewriteHosts(string(prev), names)
	if string(prev) == next {
		return false, nil
	}
	mode := os.FileMode(0o644)
	if err == nil {
		if info, serr := os.Stat(path); serr == nil {
			mode = info.Mode().Perm()
		}
	}
	if err := writeAtomic(path, []byte(next), mode); err != nil {
		return false, err
	}
	return true, nil
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".godeep-focus-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		os.Remove(name)
		if werr != nil {
			return werr
		}
		return cerr
	}
	if mode == 0 {
		mode = 0o644
	}
	os.Chmod(name, mode)
	if err := os.Rename(name, path); err == nil {
		return nil
	}
	if rerr := os.Remove(path); rerr == nil {
		if err := os.Rename(name, path); err == nil {
			return nil
		}
	}
	os.Remove(name)
	return os.WriteFile(path, data, mode)
}

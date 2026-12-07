package focus

import (
	"net/netip"
	"runtime"
	"sort"
	"strings"
)

// Marker lines around the block in a hosts file. The lines between them
// belong to focus; everything else in the file is left as it was.
const (
	MarkBegin = "# godeep-focus begin"
	MarkEnd   = "# godeep-focus end"
)

// HostNames is the names to put in the operating system's hosts file while
// the block is on. A hosts file has no wildcard, so each blocked domain is
// written as itself and as www., except where the allow list covers that
// name. IP addresses are not listed: a hosts file maps names to addresses,
// it does not drop an address. The network stack still refuses those dials.
func HostNames(p Policy) []string {
	if !p.Active {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(n string) {
		if n == "" || seen[n] || exempt(n, p.Allow) {
			return
		}
		if _, err := netip.ParseAddr(n); err == nil {
			return
		}
		seen[n] = true
		out = append(out, n)
	}
	for _, b := range p.Block {
		if _, err := netip.ParseAddr(b); err == nil {
			continue
		}
		add(b)
		if !strings.HasPrefix(b, "www.") {
			add("www." + b)
		}
	}
	sort.Strings(out)
	return out
}

// AddressBlocks is the block-list entries that are IP addresses.
func AddressBlocks(p Policy) []string {
	var out []string
	for _, b := range p.Block {
		if _, err := netip.ParseAddr(b); err == nil {
			out = append(out, b)
		}
	}
	sort.Strings(out)
	return out
}

func exempt(host string, allow []string) bool {
	for _, a := range allow {
		if Matches(host, a) {
			return true
		}
	}
	return false
}

// RewriteHosts returns the hosts file text with focus's section replaced.
// names empty removes the section. Other lines, and the file's newline
// style, stay. A file that has no focus section is returned unchanged
// when names is empty, so a quiet block does not rewrite the system file.
func RewriteHosts(prev string, names []string) string {
	return RewriteHostsFor(runtime.GOOS, prev, names)
}

// Sinkholes are the addresses a blocked name is pointed at on goos.
// macOS ignores hosts-file entries for the unspecified addresses (0.0.0.0
// and ::): its resolver falls through to DNS, so the block did nothing
// there (seen 2026-12-07 on macOS 26.6.2: x.com in /etc/hosts as 0.0.0.0
// still resolved to 172.66.0.227, while localhost's 127.0.0.1 line was
// honored). Loopback works on macOS; Linux and Windows keep 0.0.0.0 and ::,
// which fail at once instead of reaching a local server.
func Sinkholes(goos string) (v4, v6 string) {
	if goos == "darwin" {
		return "127.0.0.1", "::1"
	}
	return "0.0.0.0", "::"
}

// RewriteHostsFor is RewriteHosts for the hosts file of goos.
func RewriteHostsFor(goos, prev string, names []string) string {
	v4, v6 := Sinkholes(goos)
	if len(names) == 0 && !strings.Contains(prev, MarkBegin) {
		return prev
	}
	nl := "\n"
	if strings.Contains(prev, "\r\n") {
		nl = "\r\n"
	}
	raw := strings.Split(strings.ReplaceAll(prev, "\r\n", "\n"), "\n")
	if len(raw) > 0 && raw[len(raw)-1] == "" {
		raw = raw[:len(raw)-1]
	}
	lines := stripSection(raw)
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(names) > 0 {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, MarkBegin, "# kept by godeep focus until the block ends")
		for _, n := range names {
			lines = append(lines, v4+" "+n, v6+" "+n)
		}
		lines = append(lines, MarkEnd)
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, nl) + nl
}

func stripSection(lines []string) []string {
	var out []string
	skipping := false
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		switch {
		case t == MarkBegin:
			skipping = true
		case skipping && t == MarkEnd:
			skipping = false
		case !skipping:
			out = append(out, ln)
		}
	}
	return out
}

// SectionNames reads the names focus wrote (the 0.0.0.0 lines in its section).
func SectionNames(text string) []string {
	var out []string
	in := false
	for _, ln := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(ln)
		switch {
		case t == MarkBegin:
			in = true
		case t == MarkEnd:
			in = false
		case in && (strings.HasPrefix(t, "0.0.0.0 ") || strings.HasPrefix(t, "127.0.0.1 ")):
			out = append(out, strings.TrimSpace(t[strings.IndexByte(t, ' '):]))
		}
	}
	return out
}

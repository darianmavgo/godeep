// Package focus is a time-based site blocker, in the shape of the
// SelfControl app: a block list, an allow list, and an end time. The lists
// and the end time live in godeep.db (pkg/settings). While the end time is
// in the future the block cannot be stopped, the block list cannot shrink,
// and the allow list cannot grow.
//
// godeep's own network (net/netstack on a board, net/hostnet when hosted)
// asks the lists before every dial and name lookup. A hosted build also
// writes the block into the operating system's hosts file, and (Linux
// nftables, macOS pf, Windows Firewall) refuses the sites' addresses, so
// other programs on Linux, macOS, and Windows hit it too.
package focus

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/idna"
)

// MaxBlock is the longest a block may run from the moment it is started
// or extended. A typo should not lock the machine for a month.
const MaxBlock = 7 * 24 * time.Hour

// MinBlock is the shortest block the shell will start.
const MinBlock = time.Minute

// SessionKey is the settings key of the one running (or last) block.
const SessionKey = "current"

// Session is the timer. Times are UTC.
type Session struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// Active reports whether now is still inside the block.
func (s Session) Active(now time.Time) bool {
	return !s.End.IsZero() && now.Before(s.End)
}

// Policy is the lists plus the timer, as the network and the hosts file see them.
type Policy struct {
	Block  []string
	Allow  []string
	Start  time.Time
	End    time.Time
	Active bool
}

// Locked is the error for a change that would weaken a block that is still running.
func (p Policy) Locked(now time.Time) error {
	if !p.Active {
		return nil
	}
	left := p.End.Sub(now).Truncate(time.Second)
	if left < 0 {
		left = 0
	}
	return fmt.Errorf("focus: on until %s (%s left); it cannot be stopped or weakened before then", p.End.Local().Format("2006-01-02 15:04"), left)
}

// SplitSites splits what someone typed or pasted into separate sites:
// "cnn.com, foxnews.com", one per line, or separated by spaces or
// semicolons. Empty pieces are dropped; Canonical checks each one.
func SplitSites(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case ',', ';', ' ', '\t', '\n', '\r':
			return true
		}
		return false
	})
}

// Canonical turns a user-typed site into the host the lists store.
// https://WWW.Example.com/x and *.example.com both become example.com
// (or www.example.com when that label was written out).
func Canonical(s string) (string, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if h, _, err := splitHost(s); err == nil {
		s = h
	}
	s = strings.TrimSuffix(s, ".")
	s = strings.TrimPrefix(s, "*.")
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	s = strings.ToLower(s)
	if s == "" || s == "*" {
		return "", fmt.Errorf("focus: %q is not a site", s)
	}
	if strings.ContainsAny(s, " \t#\\") {
		return "", fmt.Errorf("focus: %q is not a site", s)
	}
	if len(s) > 253 {
		return "", fmt.Errorf("focus: %q is too long", s)
	}
	if s == "localhost" || s == "localhost.localdomain" || strings.HasSuffix(s, ".localhost") {
		return "", fmt.Errorf("focus: %s stays reachable", s)
	}
	if ip, err := netip.ParseAddr(s); err == nil {
		if ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
			return "", fmt.Errorf("focus: %s stays reachable", ip)
		}
		return ip.String(), nil
	}
	ascii, err := idna.Lookup.ToASCII(s)
	if err != nil {
		return "", fmt.Errorf("focus: %q: %w", s, err)
	}
	s = strings.ToLower(ascii)
	if strings.Contains(s, "..") || strings.HasPrefix(s, ".") || strings.HasSuffix(s, ".") {
		return "", fmt.Errorf("focus: %q is not a site", s)
	}
	if !strings.Contains(s, ".") {
		return "", fmt.Errorf("focus: %q needs a domain (example.com) or an IP address", s)
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 {
			return "", fmt.Errorf("focus: %q is not a site", s)
		}
	}
	return s, nil
}

// splitHost is net.SplitHostPort without pulling net into the match rules
// for the common "name:port" case, and without treating a bare host as an error
// the caller must ignore. IPv6 in brackets is handled.
func splitHost(s string) (string, string, error) {
	if strings.HasPrefix(s, "[") {
		end := strings.IndexByte(s, ']')
		if end < 0 || end+1 >= len(s) || s[end+1] != ':' {
			return "", "", fmt.Errorf("no port")
		}
		return s[1:end], s[end+2:], nil
	}
	host, port, ok := strings.Cut(s, ":")
	if !ok || strings.Contains(host, ":") || port == "" {
		return "", "", fmt.Errorf("no port")
	}
	if _, err := strconv.Atoi(port); err != nil {
		return "", "", err
	}
	return host, port, nil
}

// Blocks reports whether a dial or lookup of host must fail.
// An allow-list match wins over a block-list match, so blocking
// example.com and allowing docs.example.com leaves the docs host open.
// The block list covers the name and every name under it.
func (p Policy) Blocks(host string) bool {
	if !p.Active {
		return false
	}
	return p.Listed(host)
}

// Listed reports whether host matches the block list and not the allow list,
// ignoring the timer. focus check uses it when the block is off.
func (p Policy) Listed(host string) bool {
	c, err := Canonical(host)
	if err != nil {
		return false
	}
	if ip, err := netip.ParseAddr(c); err == nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return false
	}
	for _, a := range p.Allow {
		if Matches(c, a) {
			return false
		}
	}
	for _, b := range p.Block {
		if Matches(c, b) {
			return true
		}
	}
	return false
}

// Matches reports whether host is rule or a name under rule.
// Two IP addresses match only when they are the same address.
func Matches(host, rule string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	rule = strings.ToLower(rule)
	if ip, err := netip.ParseAddr(host); err == nil {
		rip, rerr := netip.ParseAddr(rule)
		return rerr == nil && ip == rip
	}
	return host == rule || strings.HasSuffix(host, "."+rule)
}

// ParseEnd reads a duration (45m, 2h, 1h30m, 1d) or "until 17:00" / "until 5:00pm"
// and returns the absolute end time. The result is at least MinBlock and at most
// MaxBlock after now when the caller is the shell; this function itself only
// rejects a non-positive or unparseable spec, and an end that is not after now.
func ParseEnd(spec string, now time.Time) (time.Time, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return time.Time{}, fmt.Errorf("focus: missing duration (45m, 2h, until 17:00)")
	}
	low := strings.ToLower(spec)
	if strings.HasPrefix(low, "until ") {
		return parseUntil(strings.TrimSpace(spec[len("until "):]), now)
	}
	d, err := parseDuration(low)
	if err != nil {
		return time.Time{}, err
	}
	return now.Add(d), nil
}

func parseUntil(clock string, now time.Time) (time.Time, error) {
	clock = strings.ToLower(strings.TrimSpace(clock))
	var parsed time.Time
	var err error
	for _, layout := range []string{"15:04", "15:04:05", "3:04pm", "3:04:05pm", "3pm"} {
		parsed, err = time.Parse(layout, clock)
		if err == nil {
			break
		}
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("focus: until TIME, for example 17:00 or 5:00pm")
	}
	end := time.Date(now.Year(), now.Month(), now.Day(), parsed.Hour(), parsed.Minute(), parsed.Second(), 0, now.Location())
	if !end.After(now) {
		end = end.Add(24 * time.Hour)
	}
	return end, nil
}

func parseDuration(s string) (time.Duration, error) {
	var days time.Duration
	if i := strings.IndexByte(s, 'd'); i >= 0 {
		n, err := strconv.Atoi(s[:i])
		if err != nil || n < 0 {
			return 0, fmt.Errorf("focus: bad duration %q (examples: 45m, 2h, 1h30m, 1d)", s)
		}
		days = time.Duration(n) * 24 * time.Hour
		s = s[i+1:]
		if s == "" {
			if days <= 0 {
				return 0, fmt.Errorf("focus: duration must be longer than 0")
			}
			return days, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil || days+d <= 0 {
		return 0, fmt.Errorf("focus: bad duration %q (examples: 45m, 2h, 1h30m, 1d)", s)
	}
	return days + d, nil
}

// CheckEnd accepts end as the new end of a block starting from now.
// A running block may be extended. It may not be shortened.
func (p Policy) CheckEnd(now, end time.Time) error {
	if !end.After(now) {
		return fmt.Errorf("focus: the end time is not in the future")
	}
	if end.Sub(now) < MinBlock {
		return fmt.Errorf("focus: the shortest block is %s", MinBlock)
	}
	if end.Sub(now) > MaxBlock {
		return fmt.Errorf("focus: the longest block is %s", MaxBlock)
	}
	if p.Active && !end.After(p.End) {
		return p.Locked(now)
	}
	return nil
}

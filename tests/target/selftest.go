package target

import (
	"regexp"
	"strings"
)

// Result is one guest test from godeep's in-guest selftest
// (apps/sh/selftest.go): the same three outcomes as go test.
type Result struct {
	Name   string
	Status string // PASS, FAIL or SKIP
	Reason string // the indented lines under it (why it failed or skipped)
}

var (
	reStamp  = regexp.MustCompile(`^\[\s*\d+\.\d+\]\s?`) // a kernel log prefix (dmesg, log.txt)
	reResult = regexp.MustCompile(`^--- (PASS|FAIL|SKIP): (\S+)`)
)

// ParseSelftest reads the last selftest report in text: what the shell
// printed (serial, ssh) or what reached the kernel log (dmesg, log.txt,
// with "[ 12.345]" prefixes). ok is false when there's no report.
func ParseSelftest(text string) (results []Result, ok bool) {
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	start := -1
	for i, l := range lines { // the last report: its first line after a non-report line
		l = reStamp.ReplaceAllString(l, "")
		if (strings.HasPrefix(l, "=== RUN") || reResult.MatchString(l)) && (i == 0 || !isReport(reStamp.ReplaceAllString(lines[i-1], ""))) {
			start = i
		}
	}
	if start < 0 {
		return nil, false
	}
	var cur *Result
	for _, raw := range lines[start:] {
		l := reStamp.ReplaceAllString(raw, "")
		switch {
		case reResult.MatchString(l):
			m := reResult.FindStringSubmatch(l)
			results = append(results, Result{Name: m[2], Status: m[1]})
			cur = &results[len(results)-1]
		case strings.HasPrefix(l, "    ") && cur != nil:
			if cur.Reason != "" {
				cur.Reason += "\n"
			}
			cur.Reason += strings.TrimSpace(l)
		case strings.HasPrefix(l, "=== RUN"):
			cur = nil
		case l == "PASS" || l == "FAIL" || strings.HasPrefix(l, "ok\tgodeep") || strings.HasPrefix(l, "FAIL\tgodeep"):
			return results, true
		}
	}
	return results, len(results) > 0
}

func isReport(l string) bool {
	return strings.HasPrefix(l, "=== RUN") || reResult.MatchString(l) || strings.HasPrefix(l, "    ")
}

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
	// The last report starts at the first report line after the previous
	// report's end (its "ok"/"FAIL godeep" line). Other lines may come in
	// between: the kernel log is shared, so a driver or ntpd can log in the
	// middle of a report.
	start, ended := -1, true
	for i, l := range lines {
		l = reStamp.ReplaceAllString(l, "")
		switch {
		case strings.HasPrefix(l, "=== RUN") || reResult.MatchString(l):
			if ended {
				start, ended = i, false
			}
		case isEnd(l):
			ended = true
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
		case isEnd(l):
			return results, true
		}
	}
	return results, len(results) > 0
}

func isEnd(l string) bool {
	return l == "PASS" || l == "FAIL" || strings.HasPrefix(l, "ok\tgodeep") || strings.HasPrefix(l, "FAIL\tgodeep")
}

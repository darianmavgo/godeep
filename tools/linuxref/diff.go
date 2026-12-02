package main

import (
	"fmt"
	"os"
	"strings"

	"godeep/kernel/rtkit"
)

// diffFiles compares a Linux trace (linuxref rtkit output) with godeep's
// (dmesg or godeep/log.txt with godeep.rtkittrace; -dev picks one
// device's lines). Messages are compared in order: the AP's with
// rtkit.MatchMessage (so IOVAs each OS picks don't count), the firmware's
// exactly. It reports the first difference with what led up to it.
func diffFiles(linuxPath, godeepPath, dev string, mgmtOnly bool) (string, bool, error) {
	lb, err := os.ReadFile(linuxPath)
	if err != nil {
		return "", false, err
	}
	gb, err := os.ReadFile(godeepPath)
	if err != nil {
		return "", false, err
	}
	g := string(gb)
	if dev != "" {
		var keep []string
		for _, l := range strings.Split(g, "\n") {
			if strings.Contains(l, dev+": mbox ") {
				keep = append(keep, l)
			}
		}
		g = strings.Join(keep, "\n")
	}
	le, err := rtkit.ParseTrace(strings.NewReader(string(lb)))
	if err != nil {
		return "", false, err
	}
	ge, err := rtkit.ParseTrace(strings.NewReader(g))
	if err != nil {
		return "", false, err
	}
	if mgmtOnly {
		le, ge = onlyEP(le, rtkit.EPManagement), onlyEP(ge, rtkit.EPManagement)
	}
	out, same := compare(le, ge)
	return out, same, nil
}

func onlyEP(ev []rtkit.TraceEvent, ep uint8) []rtkit.TraceEvent {
	var out []rtkit.TraceEvent
	for _, e := range ev {
		if e.EP == ep {
			out = append(out, e)
		}
	}
	return out
}

func compare(linux, godeep []rtkit.TraceEvent) (string, bool) {
	var b strings.Builder
	fmt.Fprintf(&b, "Linux: %d messages, godeep: %d\n", len(linux), len(godeep))
	n := min(len(linux), len(godeep))
	for i := 0; i < n; i++ {
		l, g := linux[i], godeep[i]
		match := l.Out == g.Out
		if match && l.Out {
			match = rtkit.MatchMessage(rtkit.Message{EP: l.EP, Data: l.Data}, rtkit.Message{EP: g.EP, Data: g.Data})
		} else if match {
			match = l.EP == g.EP && l.Data == g.Data
		}
		if match {
			continue
		}
		fmt.Fprintf(&b, "first difference at message %d:\n", i+1)
		for j := max(0, i-3); j < i; j++ {
			fmt.Fprintf(&b, "  %3d  same    %v\n", j+1, linux[j])
		}
		fmt.Fprintf(&b, "  %3d  Linux   %v\n", i+1, l)
		fmt.Fprintf(&b, "  %3d  godeep  %v\n", i+1, g)
		return b.String(), false
	}
	switch {
	case len(linux) > n:
		fmt.Fprintf(&b, "godeep stopped after message %d; Linux went on with: %v\n", n, linux[n])
		return b.String(), false
	case len(godeep) > n:
		fmt.Fprintf(&b, "the same for all %d of Linux's messages; godeep sent %d more\n", n, len(godeep)-n)
		return b.String(), true
	}
	fmt.Fprintf(&b, "the same: all %d messages\n", n)
	return b.String(), true
}

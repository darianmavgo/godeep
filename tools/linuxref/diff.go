package linuxref

import (
	"os"
	"path/filepath"
	"strings"

	"godeep/drivers/apple/smc"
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
	out, same := rtkit.CompareTraces(le, ge, appDescriber(linuxPath, dev))
	return out, same, nil
}

// appDescriber picks the describer for a coprocessor's own endpoints, by
// godeep's device name or the Linux trace's file name (smc.boot.trace).
func appDescriber(linuxPath, dev string) func() rtkit.AppDescriber {
	if dev == "smc" || strings.HasPrefix(filepath.Base(linuxPath), "smc.") {
		return smc.NewDescriber
	}
	return nil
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

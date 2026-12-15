package kernel

import (
	"fmt"
	"strconv"
	"strings"

	"godeep/kernel/fdt"
)

// An unattended test boot (`godev hwloop`, docs/mac/HWLoop.md):
//
//	godeep.hwtest=TestAIC,TestRTKit   run only these selftests, then reboot
//	godeep.hwtest.id=ID               names the attempt in the kernel log
//	godeep.hwtest.limit=SECONDS       reboot by then whatever the tests do
//
// The Mac's one-shot boot selection means the reboot lands in Omarchy,
// where the loop reads godeep/log.txt.
const (
	hwtestArg      = "godeep.hwtest"
	hwtestIDArg    = "godeep.hwtest.id"
	hwtestLimitArg = "godeep.hwtest.limit"

	hwtestLimit    = 120 // seconds
	hwtestLimitMax = 1800
)

// HWTestAutorun is the autorun of an unattended test boot and the note for
// the boot banner; nil when bootargs don't ask for one. The time limit is
// a chain of its own, so a test stuck in a driver can't hold it up. (A
// machine that stops scheduling altogether is the watchdog's job.) init's
// startup services wait for every chain, so Wi-Fi and the rest never run.
func HWTestAutorun(bootargs string) (chains [][]string, note string) {
	var tests []string
	for _, t := range strings.Split(fdt.ArgValue(bootargs, hwtestArg), ",") {
		if validTestName(t) {
			tests = append(tests, t)
		}
	}
	if len(tests) == 0 {
		return nil, ""
	}
	limit, err := strconv.Atoi(fdt.ArgValue(bootargs, hwtestLimitArg))
	if err != nil || limit <= 0 {
		limit = hwtestLimit
	}
	limit = min(limit, hwtestLimitMax)
	id := fdt.ArgValue(bootargs, hwtestIDArg)
	if id == "" {
		id = "none"
	}
	return [][]string{
		{"sleep 5", "lsdev", "selftest " + strings.Join(tests, " "), "reboot"},
		{fmt.Sprintf("sleep %d", limit), "reboot"},
	}, fmt.Sprintf("UNATTENDED TEST id=%s tests=%s limit=%ds, then reboot",
		id, strings.Join(tests, ","), limit)
}

// validTestName keeps shell syntax out of the command line built above.
func validTestName(s string) bool {
	if !strings.HasPrefix(s, "Test") {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

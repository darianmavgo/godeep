package machw

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"godeep/kernel/dev"
)

// Matcher finds the hardware rows a running device is.
type Matcher struct {
	byCompatReg map[string]string
	byCompat    map[string][]string
}

func NewMatcher(rows []Row) *Matcher {
	m := &Matcher{byCompatReg: make(map[string]string, len(rows)), byCompat: map[string][]string{}}
	for _, r := range rows {
		if r.RegBase != "" {
			m.byCompatReg[r.Compatible+"|"+strings.ToLower(r.RegBase)] = r.ID
		}
		m.byCompat[r.Compatible] = append(m.byCompat[r.Compatible], r.ID)
	}
	return m
}

// IDs are the rows of st: by compatible string and first register, by the
// names board/applem1 gives, or by a compatible string only one row has.
func (m *Matcher) IDs(st dev.Status) []string {
	if len(st.Reg) > 0 {
		if id, ok := m.byCompatReg[st.Compatible+"|"+fmt.Sprintf("%#x", st.Reg[0].Base)]; ok {
			return []string{id}
		}
	}
	if ids := aliasTargets(st.Name, st.Compatible); len(ids) > 0 {
		return ids
	}
	if ids := m.byCompat[st.Compatible]; len(ids) == 1 {
		return ids
	}
	return nil
}

// driverByCompat is where the driver of a compatible string is, for nodes
// the catalog names none for (planned, or disabled on this Mac).
var driverByCompat = map[string]string{
	"apple,t6000-aop":           "drivers/apple/aop",
	"apple,t6000-aop-als":       "drivers/apple/aop/motion.go",
	"apple,t6000-aop-accel":     "drivers/apple/aop/motion.go",
	"apple,t6000-aop-gyro":      "drivers/apple/aop/motion.go",
	"apple,t6000-asc-mailbox":   "drivers/apple/asc",
	"apple,t6000-dart":          "drivers/apple/dart",
	"apple,t8110-dart":          "drivers/apple/dart",
	"apple,t6000-dcpext":        "drivers/apple/dcp/hdmi.go",
	"apple,t6000-i2c":           "drivers/apple/i2c",
	"apple,t6000-spi":           "drivers/apple/spi",
	"apple,t6000-spmi":          "drivers/apple/spmi",
	"apple,t6000-pmp-v2":        "drivers/apple/pmp",
	"apple,t6000-pmp-v2-report": "drivers/apple/pmp",
	"apple,pmgr-pwrstate":       "drivers/apple/pmgr",
}

// DriverPath is the source path in the repository of the driver for r, or ""
// and why there is none.
func DriverPath(r Row) (path, why string) {
	switch d := r.GoDeepDriver; {
	case strings.HasPrefix(d, "("):
		return "", strings.TrimPrefix(strings.Trim(d, "()"), "none — ")
	case d == "board/applem1/smp":
		return d + ".go", ""
	case d != "":
		return d, ""
	}
	return DriverForCompatible(strings.Split(r.AllCompatibles, ", ")), ""
}

// DriverForCompatible is the source path of the driver for the first of
// compats that has one, or "".
func DriverForCompatible(compats []string) string {
	for _, c := range compats {
		if d := driverByCompat[c]; d != "" {
			return d
		}
	}
	return ""
}

// Inferred says that a recorded state is one SyncLive gives a block because
// the kernel or the device that uses it ran, not something its own driver
// reported.
func Inferred(state string) bool {
	for _, p := range []string{"active", "RTKit active for ", "bound to ", "monitored by ", "online (", "ARMv8 generic timer running",
		"AIC2 polled", "MCC active", "PMGR ", "PCIe root complex active", "cluster p-states set"} {
		if strings.HasPrefix(state, p) {
			return true
		}
	}
	return false
}

// handDated holds the LastBootAt of the entries written by hand.
var handDated = sync.OnceValue(func() map[string]bool {
	m := map[string]bool{}
	for _, ev := range KnownNativeEvidence() {
		m[ev.LastBootAt] = true
	}
	return m
})

// RecordedAt is the moment a row's LastBootAt names. The kernel writes UTC
// (kernel/logd.go); the entries of KnownNativeEvidence were written by hand
// from logs and photos in the Mac's own time, New York's in winter. It is
// false for a date that isn't known: none, or one from before the clock was
// set.
func RecordedAt(at string) (time.Time, bool) {
	loc := time.UTC
	if handDated()[at] {
		loc = time.FixedZone("EST", -5*60*60)
	}
	t, err := time.ParseInLocation("2006-01-02 15:04", at, loc)
	return t, err == nil && t.Year() > 1970
}

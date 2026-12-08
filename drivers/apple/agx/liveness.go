package agx

import (
	"encoding/binary"
	"fmt"

	"godeep/drivers/apple/agx/fw"
)

// liveness reads what the running firmware writes on its own: HwDataA's
// power-loop fields (update_ts, temperature, average power, p-state) and
// FwStatus's halt flags.
type liveness struct {
	hwa, status []byte
	off         map[string]int
	first       []byte // HwDataA's watched words at MSG_INIT

	reportedHalt, reportedSilent bool
}

type liveSample struct {
	running   bool // a watched HwDataA field changed since MSG_INIT
	halted    bool
	haltCount uint64
	updateTS  uint64
	tempC     uint32
	powerMW   uint32
	pstate    uint32
}

func (s liveSample) String() string {
	return fmt.Sprintf("update_ts %#x, temp %d, avg power %d mW, p-state %d", s.updateTS, s.tempC, s.powerMW, s.pstate)
}

var liveFields = []struct {
	layout, name string
}{
	{"initdata.HwDataA", "update_ts"},
	{"initdata.HwDataA", "temp_c"},
	{"initdata.HwDataA", "avg_power_mw"},
	{"initdata.HwDataA", "cur_pstate"},
	{"initdata.HwDataA", "pwr_status"},
	{"initdata.FwStatus", "flags"},
	{"initdata.FwStatusFlags", "halt_count"},
	{"initdata.FwStatusFlags", "halted"},
}

func newLiveness(init *InitData, L fw.Layouts) *liveness {
	l := &liveness{hwa: init.HwA.Bytes(), status: init.FwStatus.Bytes(), off: map[string]int{}}
	for _, f := range liveFields {
		if fl, ok := L.Get(f.layout).Field(f.name); ok {
			l.off[f.name] = fl.Off
		}
	}
	l.first = l.snapshot()
	return l
}

func (l *liveness) u32(b []byte, name string, base int) uint32 {
	o, ok := l.off[name]
	if !ok || base+o+4 > len(b) {
		return 0
	}
	return binary.LittleEndian.Uint32(b[base+o:])
}

func (l *liveness) u64(b []byte, name string, base int) uint64 {
	o, ok := l.off[name]
	if !ok || base+o+8 > len(b) {
		return 0
	}
	return binary.LittleEndian.Uint64(b[base+o:])
}

func (l *liveness) snapshot() []byte {
	var out []byte
	for _, n := range []string{"update_ts", "temp_c", "avg_power_mw", "cur_pstate", "pwr_status"} {
		o, ok := l.off[n]
		if !ok || o+8 > len(l.hwa) {
			continue
		}
		out = append(out, l.hwa[o:o+8]...)
	}
	return out
}

func (l *liveness) sample() liveSample {
	s := liveSample{
		updateTS: l.u64(l.hwa, "update_ts", 0),
		tempC:    l.u32(l.hwa, "temp_c", 0),
		powerMW:  l.u32(l.hwa, "avg_power_mw", 0),
		pstate:   l.u32(l.hwa, "cur_pstate", 0),
	}
	flags := l.off["flags"]
	s.haltCount = l.u64(l.status, "halt_count", flags)
	s.halted = l.u32(l.status, "halted", flags) != 0 || s.haltCount != 0
	s.running = string(l.snapshot()) != string(l.first)
	return s
}

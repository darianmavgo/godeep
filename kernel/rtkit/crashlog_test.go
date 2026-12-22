package rtkit

import (
	"encoding/binary"
	"math/rand/v2"
	"strings"
	"testing"
)

func crashBytes() []byte {
	le := binary.LittleEndian
	section := func(b []byte, kind uint32, body []byte) []byte {
		b = le.AppendUint32(b, kind)
		b = append(b, make([]byte, 8)...)
		b = le.AppendUint32(b, uint32(16+len(body)))
		return append(b, body...)
	}
	b := make([]byte, 32)
	le.PutUint32(b, crashHeader)
	b = section(b, crashStr, append([]byte{1, 0, 0, 0}, "panic: no nub\nsecond\x01 line\x00junk"...))
	b = section(b, crashVer, append(make([]byte, 16), "RTKit-2062\x00"...))
	regs := make([]byte, 0x350)
	le.PutUint64(regs[8:], 0x11)        // x0
	le.PutUint64(regs[8+8*32:], 0x1234) // pc
	le.PutUint64(regs[0x330:], 0xfa)    // far
	le.PutUint64(regs[0x340:], 0xe5)    // esr
	b = section(b, crashRegs, regs)
	b = section(b, crashHeader, nil)
	le.PutUint32(b[8:], uint32(len(b)))
	return append(b, make([]byte, 100)...)
}

func TestDecodeCrashlog(t *testing.T) {
	r, err := DecodeCrashlog(crashBytes())
	if err != nil || r.Message != "panic: no nub" {
		t.Fatalf("%+v %v", r, err)
	}
	s := strings.Join(r.Lines, "\n")
	for _, want := range []string{"second. line", "version RTKit-2062", "pc 0x1234", "far 0xfa", "esr 0xe5", "x0=0x11", "x28="} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in\n%s", want, s)
		}
	}
	if strings.Contains(s, "junk") || strings.Contains(s, "damaged") {
		t.Errorf("read too far:\n%s", s)
	}
	if _, err := DecodeCrashlog(nil); err == nil {
		t.Error("nothing decoded")
	}
}

// A crashing firmware's report may be cut short or overwritten anywhere.
func TestDecodeDamagedCrashlog(t *testing.T) {
	whole := crashBytes()
	for n := range whole {
		DecodeCrashlog(whole[:n])
	}
	for range 2000 {
		b := append([]byte(nil), whole...)
		for range 1 + rand.IntN(6) {
			b[4+rand.IntN(len(b)-4)] = byte(rand.Uint32())
		}
		if r, _ := DecodeCrashlog(b); len(r.Lines) > crashLines {
			t.Fatal("unbounded")
		}
	}
}

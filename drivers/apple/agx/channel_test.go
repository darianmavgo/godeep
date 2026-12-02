package agx

import (
	"encoding/binary"
	"math"
	"testing"

	"godeep/drivers/apple/agx/fw"
)

func TestLayouts(t *testing.T) {
	for _, compat := range [][3]uint32{{12, 3, 0}, {13, 5, 0}} {
		l, err := fw.For(13, compat)
		if err != nil {
			t.Fatal(err)
		}
		// The ring states and messages agree with the hand-written sizes.
		if s := l.Get("channels.ChannelState"); s.Size != ChannelState.Size || s.Off("read_ptr") != 0 || s.Off("write_ptr") != 0x20 {
			t.Fatalf("%v ChannelState %+v", compat, s)
		}
		if s := l.Get("channels.FwCtlChannelState"); s.Size != FwCtlChannelState.Size || s.Off("write_ptr") != 0x10 {
			t.Fatalf("%v FwCtlChannelState", compat)
		}
		for name, size := range map[string]int{"channels.RawFwLogMsg": FwLogMsgSize, "channels.RawKTraceMsg": KTraceMsgSize,
			"channels.FwCtlMsg": FwCtlMsgSize, "channels.RunWorkQueueMsg": PipeMsgSize} {
			if l.Get(name).Size != size {
				t.Fatalf("%v %s is %#x, want %#x", compat, name, l.Get(name).Size, size)
			}
		}
		if l.Get("initdata.ChannelRing").Size != 16 {
			t.Fatal("ChannelRing is two pointers")
		}
	}
	// Spot checks against offsets named in the source and m1n1's notes.
	l, _ := fw.For(13, [3]uint32{12, 3, 0})
	if l.Get("initdata.RuntimePointers").Size != 0x6bc0 { // m1n1: regionB, 0x6bc0
		t.Fatal("RuntimePointers size")
	}
	if a := l.Get("initdata.HwDataA"); a.Off("unk_1cc") != 0x1cc || a.Off("pad_644") != 0x644 {
		t.Fatal("HwDataA offsets")
	}
	// 13.5 inserts fields: the same field moves.
	l13, _ := fw.For(13, [3]uint32{13, 5, 0})
	if l13.Get("initdata.HwDataA").Off("unk_1cc") <= 0x1cc || !l13.Get("initdata.HwDataA").Has("clocks_per_period_2") ||
		l.Get("initdata.HwDataA").Has("clocks_per_period_2") {
		t.Fatal("13.5 fields")
	}
	if _, err := fw.For(13, [3]uint32{14, 0, 0}); err == nil {
		t.Fatal("unknown firmware has layouts")
	}
	// Writes by name; writes to a field this version lacks go nowhere; a
	// field no version has (a typo) panics, as does a float write into an
	// integer field or an index past the array.
	buf := make([]byte, l.Get("initdata.HwDataA").Size)
	w := l.Writer("initdata.HwDataA", buf)
	w.Set("unk_0", 7)
	w.Set("clocks_per_period_2", 9) // 13.x only: dropped for 12.3
	w.F32At("sram_k", 1, 1.5)
	w.Set("unk_10", 2) // an F32 field: written as 2.0
	if buf[0] != 7 || binary.LittleEndian.Uint32(buf[l.Get("initdata.HwDataA").Off("unk_10"):]) != math.Float32bits(2) {
		t.Fatal("writer")
	}
	for _, bad := range []func(){
		func() { w.Set("clocks_per_period_3", 1) },
		func() { w.F32("unk_0", 1) },
		func() { w.SetAt("sram_k", 16, 1) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("a bad write was accepted")
				}
			}()
			bad()
		}()
	}
}

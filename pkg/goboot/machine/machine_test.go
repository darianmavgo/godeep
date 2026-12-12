package machine

import (
	"encoding/binary"
	"strings"
	"testing"

	"godeep/kernel/adt"
)

func cstr(s string) []byte { return append([]byte(s), 0) }

func u32(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

// tree is a small ADT shaped like this Mac's (as GoBoot printed it on the
// 2026-12-11 boot: model "MacBookPro18,1", compatible [J316sAP
// MacBookPro18,1 AppleARM]), round-tripped through the wire format so the
// parser sees bytes, not structs.
func tree(t *testing.T, board, model string, chip uint32) *adt.Node {
	root := &adt.Node{Name: "device-tree", Path: "/", Props: []adt.Prop{
		{Name: "name", Value: cstr("device-tree")},
		{Name: "model", Value: cstr(model)},
		{Name: "compatible", Value: append(append(cstr(board), cstr(model)...), cstr("AppleARM")...)},
		{Name: "target-type", Value: cstr("J316s")},
	}}
	chosen := &adt.Node{Name: "chosen", Props: []adt.Prop{
		{Name: "name", Value: cstr("chosen")},
		{Name: "firmware-version", Value: cstr("iBoot-11881.1.1")},
		{Name: "chip-id", Value: u32(chip)},
	}}
	cpus := &adt.Node{Name: "cpus", Props: []adt.Prop{{Name: "name", Value: cstr("cpus")}}}
	for i := 0; i < 10; i++ {
		cpus.Children = append(cpus.Children, &adt.Node{Name: "cpu", Props: []adt.Prop{{Name: "name", Value: cstr("cpu" + string(rune('0'+i)))}}})
	}
	root.Children = []*adt.Node{chosen, cpus}
	parsed, err := adt.Parse(root.Encode())
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestThisMac(t *testing.T) {
	m, err := From(tree(t, "J316sAP", "MacBookPro18,1", 0x6000))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Supported(); err != nil {
		t.Fatal(err)
	}
	if m.CPUs != 10 || m.Firmware != "iBoot-11881.1.1" || m.Target != "J316s" || len(m.Compatible) != 3 || m.Board() != "J316sAP" || m.Model != "MacBookPro18,1" {
		t.Fatalf("%+v", m)
	}
	if !strings.Contains(m.String(), "t6000") {
		t.Fatal(m.String())
	}
}

func TestOtherMacs(t *testing.T) {
	for _, c := range []struct {
		board, model string
		chip         uint32
	}{{"J293AP", "MacBookPro17,1", 0x8103}, {"J316cAP", "MacBookPro18,2", 0x6001}, {"J314sAP", "MacBookPro18,3", 0x6000}, {"MacBookPro18,1", "J316sAP", 0x6000}} {
		m, err := From(tree(t, c.board, c.model, c.chip))
		if err != nil {
			t.Fatal(err)
		}
		if m.Supported() == nil {
			t.Errorf("%s %s t%x accepted", c.board, c.model, c.chip)
		}
	}
	if _, err := From(nil); err == nil {
		t.Error("nil tree accepted")
	}
}

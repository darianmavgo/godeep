package kboot

import (
	"encoding/binary"
	"reflect"
	"testing"

	"godeep/kernel/adt"
)

func dapfNode(compat, prop string, v []byte) *adt.Node {
	return &adt.Node{Props: []adt.Prop{
		{Name: "compatible", Value: append([]byte(compat), 0)}, {Name: prop, Value: v}}}
}

func TestDAPFWritesT6000(t *testing.T) {
	le := binary.LittleEndian
	v := make([]byte, 2*0x18)
	le.PutUint64(v[0:], 0x10000c4c000)
	le.PutUint64(v[8:], 0x100015cbfff)
	copy(v[16:], []byte{9, 0x2, 0x3, 9})
	le.PutUint32(v[20:], 0x11)
	le.PutUint64(v[24:], 0x200000000)
	le.PutUint64(v[32:], 0x2ffffffff)
	copy(v[40:], []byte{0, 0x1, 0x1, 0})
	le.PutUint32(v[44:], 0x22)
	got, err := DAPFWrites(dapfNode("dart,t6000", "filter-data-instance-0", v))
	if err != nil {
		t.Fatal(err)
	}
	want := []DAPFWrite{
		{0x04, 0x11, false}, {0x08, 0x10000c4c000, true}, {0x10, 0x100015cbfff, true}, {0x00, 0x23, false},
		{0x44, 0x22, false}, {0x48, 0x200000000, true}, {0x50, 0x2ffffffff, true}, {0x40, 0x11, false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestDAPFWritesT8110(t *testing.T) {
	le := binary.LittleEndian
	for _, size := range []int{0x34, 0x38} {
		v := make([]byte, size)
		le.PutUint64(v[0:], 0x1000)
		le.PutUint64(v[8:], 0x1fff)
		le.PutUint32(v[0x10:], 0x20)
		le.PutUint32(v[0x18:], 0x4)
		v[0x31], v[0x32] = 0x5, 0x6
		got, err := DAPFWrites(dapfNode("dart,t8110", "dapf-instance-0", v))
		if err != nil {
			t.Fatal(err)
		}
		want := []DAPFWrite{{0x04, 0x4, false}, {0x08, 0x1000, true}, {0x10, 0x1fff, true}, {0x00, 0x56, false}, {0x20, 0x20, false}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("size %#x: got %+v", size, got)
		}
	}
}

func TestDAPFWritesRefuses(t *testing.T) {
	for _, n := range []*adt.Node{
		dapfNode("dart,t6000", "filter-data-instance-0", nil),
		dapfNode("dart,t6000", "filter-data-instance-0", make([]byte, 0x19)),
		dapfNode("dart,t6000", "other", make([]byte, 0x18)),
		dapfNode("dart,unknown", "filter-data-instance-0", make([]byte, 0x18)),
	} {
		if w, err := DAPFWrites(n); err == nil {
			t.Errorf("accepted: %v", w)
		}
	}
}

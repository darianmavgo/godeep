package chainload

import (
	"bytes"
	"testing"

	"godeep/pkg/goboot/payload"
)

func in() In {
	return In{
		Base:         0x10000100000 + 0x4000*100,
		PhysBase:     0x10000000000,
		MemSize:      32 << 30,
		InheritedTop: 0x10000800000,
		SEPFW:        [2]uint64{0x10000700000, 0x52c000},
		Image:        bytes.Repeat([]byte{0xaa}, 0x31c123),
		Vars:         []string{"chosen.asahi,efi-system-partition=x"},
	}
}

func TestPlanBuild(t *testing.T) {
	i := in()
	l, err := Plan(i, [2]uint64{0x10280000000, 0x10294000000})
	if err != nil {
		t.Fatal(err)
	}
	if l.ImageSize != 0x320000 || l.FWBase != i.Base+0x320000 || l.BootArgs != l.FWBase+0x52c000 {
		t.Fatalf("%+v", l)
	}
	if l.HighWater != l.BootArgs+0x4000 || l.Entry != i.Base+0x800 || l.NewSEPFW != [2]uint64{l.FWBase, 0x52c000} {
		t.Fatalf("%+v", l)
	}
	dst := make([]byte, l.Total)
	sep := bytes.Repeat([]byte{0x5e}, int(i.SEPFW[1]))
	ba := []byte("bootargs")
	if err := l.Build(dst, i, sep, ba); err != nil {
		t.Fatal(err)
	}
	n := len(i.Image)
	if string(dst[n:n+len(i.Vars[0])+1]) != i.Vars[0]+"\n" || !bytes.Equal(dst[n+len(i.Vars[0])+1:][:4], []byte{0, 0, 0, 0}) {
		t.Fatal("vars")
	}
	if dst[l.ImageSize] != 0x5e || string(dst[l.BootArgs-i.Base:][:8]) != "bootargs" {
		t.Fatal("firmware block")
	}
}

func TestPlanRejects(t *testing.T) {
	i := in()
	i.Base = 0x10280000000 - 0x4000
	if _, err := Plan(i, [2]uint64{0x10280000000, 0x10294000000}); err == nil {
		t.Error("overlap with GoBoot accepted")
	}
	i = in()
	i.SEPFW[1] = 0
	if _, err := Plan(i); err == nil {
		t.Error("no SEPFW accepted")
	}
	i = in()
	i.Base++
	if _, err := Plan(i); err == nil {
		t.Error("unaligned base accepted")
	}
	i = in()
	i.Image = make([]byte, EntryOffset)
	if _, err := Plan(i); err == nil {
		t.Error("truncated image accepted")
	}
}

func TestBuildTrimsConfigEndMarker(t *testing.T) {
	const footprint = 0x4000
	bootLine := "boot=dbd76c1b-2935-4bfa-8368-5ae92759252d;godeep/latest/Image.gz;godeep/latest/board.dtb;-\n"
	img := make([]byte, footprint)
	img = append(img, bootLine...)
	img = append(img, 0, 0, 0, 0)

	i := in()
	i.Image = img
	i.Vars = []string{
		"chosen.asahi,m1n1-stage1-version=goboot-abc1234",
		"chosen.asahi,efi-system-partition=71d15008-8bde-4a7f-96c3-f4b0c6b7a772",
	}
	l, err := Plan(i, [2]uint64{0x10280000000, 0x102b4000000})
	if err != nil {
		t.Fatal(err)
	}
	dst := make([]byte, l.Total)
	sep := bytes.Repeat([]byte{0x5e}, int(i.SEPFW[1]))
	if err := l.Build(dst, i, sep, []byte("bootargs")); err != nil {
		t.Fatal(err)
	}
	set, err := payload.Walk(dst[footprint:l.ImageSize])
	if err != nil {
		t.Fatalf("payload.Walk: %v", err)
	}
	if set.Boot != "dbd76c1b-2935-4bfa-8368-5ae92759252d;godeep/latest/Image.gz;godeep/latest/board.dtb;-" {
		t.Fatalf("boot = %q", set.Boot)
	}
	if len(set.Chosen) != 2 || set.Chosen[0].Value != "goboot-abc1234" || set.Chosen[1].Value != "71d15008-8bde-4a7f-96c3-f4b0c6b7a772" {
		t.Fatalf("chosen = %+v", set.Chosen)
	}
	if set.ConfigLost {
		t.Fatal("unexpected ConfigLost")
	}
}

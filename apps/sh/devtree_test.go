package sh

import (
	"bytes"
	"context"
	"encoding/binary"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/adt"
	"godeep/kernel/fdt"
	"godeep/kernel/vfs"
)

func buildTestFDT(t *testing.T) (*fdt.Node, []byte) {
	t.Helper()
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.PropStrings("model", "Apple MacBook Pro (J316sAP)")
	b.PropStrings("compatible", "apple,j316s")
	b.Begin("cpus")
	b.PropU32("#address-cells", 1)
	b.PropU32("#size-cells", 0)
	b.Begin("cpu@0")
	b.PropStrings("device_type", "cpu")
	b.PropStrings("compatible", "apple,icestorm")
	b.PropU32("reg", 0)
	b.End()
	b.End()
	b.Begin("soc")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Prop("ranges", nil)
	b.Begin("uart@235200000")
	b.PropStrings("compatible", "apple,s5l-uart")
	b.PropRegs(2, 2, fdt.Range{Base: 0x235200000, Size: 0x4000})
	b.End()
	b.End()
	b.End()
	blob, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(blob)
	if err != nil {
		t.Fatal(err)
	}
	return root, blob
}

func buildTestADT() []byte {
	cstr := func(s string) []byte { return append([]byte(s), 0) }
	u32 := func(v uint32) []byte {
		b := make([]byte, 4)
		binary.LittleEndian.PutUint32(b, v)
		return b
	}
	root := &adt.Node{
		Props: []adt.Prop{
			{Name: "name", Value: cstr("device-tree")},
			{Name: "model", Value: cstr("J316sAP")},
		},
		Children: []*adt.Node{
			{
				Props: []adt.Prop{
					{Name: "name", Value: cstr("arm-io")},
					{Name: "compatible", Value: cstr("arm-io,t6000")},
				},
				Children: []*adt.Node{
					{
						Props: []adt.Prop{
							{Name: "name", Value: cstr("aic")},
							{Name: "compatible", Value: cstr("aic,2")},
							{Name: "reg", Value: u32(0x3b100000)},
						},
					},
				},
			},
		},
	}
	return root.Encode()
}

func TestDevtreeBuiltinBootTree(t *testing.T) {
	root, _ := buildTestFDT(t)
	var out bytes.Buffer
	env := Env{DeviceTree: root, Out: &out}

	if err := devtreeCmd(context.Background(), env, nil, nil); err != nil {
		t.Fatalf("adt: %v", err)
	}
	got := out.String()
	for _, want := range []string{
		`/  model="Apple MacBook Pro (J316sAP)"`,
		`/cpus/cpu@0  compatible="apple,icestorm"`,
		`/soc/uart@235200000  compatible="apple,s5l-uart"  reg=0x235200000+0x4000`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}

	out.Reset()
	if err := devtreeCmd(context.Background(), env, nil, []string{"-v", "/soc/uart@235200000"}); err != nil {
		t.Fatalf("adt -v /soc/uart@235200000: %v", err)
	}
	if !strings.Contains(out.String(), `compatible = "apple,s5l-uart"`) {
		t.Errorf("verbose output missing compatible:\n%s", out.String())
	}
}

func TestDevtreeBuiltinADTAndDTBFiles(t *testing.T) {
	_, dtb := buildTestFDT(t)
	adtBlob := buildTestADT()

	ram := memfs.New("ram")
	if err := ram.WriteFile("apple.adt", adtBlob); err != nil {
		t.Fatal(err)
	}
	if err := ram.WriteFile("board.dtb", dtb); err != nil {
		t.Fatal(err)
	}
	ns := vfs.New(context.Background(), nil)
	ns.Mount("ram", ram)

	var out bytes.Buffer
	env := Env{FS: ns, Out: &out}

	// Native binary Apple Device Tree file
	if err := devtreeCmd(context.Background(), env, nil, []string{"ram:/apple.adt"}); err != nil {
		t.Fatalf("adt ram:/apple.adt: %v", err)
	}
	for _, want := range []string{`/  model="J316sAP"`, `/arm-io/aic  compatible="aic,2"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("ADT listing missing %q:\n%s", want, out.String())
		}
	}

	// Subtree + verbose on binary ADT file
	out.Reset()
	if err := devtreeCmd(context.Background(), env, nil, []string{"-v", "-f", "ram:/apple.adt", "/arm-io/aic"}); err != nil {
		t.Fatalf("adt -v -f ram:/apple.adt /arm-io/aic: %v", err)
	}
	if !strings.Contains(out.String(), `reg = <0x3b100000>`) {
		t.Errorf("ADT verbose missing reg:\n%s", out.String())
	}

	// Auto-detected FDT file
	out.Reset()
	if err := devtreeCmd(context.Background(), env, nil, []string{"-f", "ram:/board.dtb", "/cpus"}); err != nil {
		t.Fatalf("adt -f ram:/board.dtb /cpus: %v", err)
	}
	if !strings.Contains(out.String(), `/cpus/cpu@0`) {
		t.Errorf("DTB listing missing /cpus/cpu@0:\n%s", out.String())
	}
}

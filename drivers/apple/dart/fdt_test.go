package dart

import (
	"testing"

	"godeep/kernel/fdt"
)

// A DART that names both kinds (the JPEG engines' on the M1 Pro) has the
// registers of the first.
func TestKindFromFDT(t *testing.T) {
	for _, c := range []struct {
		names        []string
		t6000, t8110 bool
	}{
		{[]string{T6000Compatible}, true, false},
		{[]string{T6000Compatible, T8110Compatible}, true, false},
		{[]string{T8110Compatible}, false, true},
	} {
		var b fdt.Builder
		b.Begin("")
		b.Begin("iommu")
		b.PropStrings("compatible", c.names...)
		b.PropU32("phandle", 1)
		b.PropU32("#iommu-cells", 1)
		b.PropU32("apple,tunable", 0x60, 0xff, 0x12)
		b.End()
		b.Begin("engine")
		b.PropU32("iommus", 1, 0)
		b.End()
		b.End()
		dtb, err := b.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		root, err := fdt.Parse(dtb)
		if err != nil {
			t.Fatal(err)
		}
		n := root.Find("/engine")
		if n == nil {
			t.Fatal("no node")
		}
		old, a := T6000FromFDT(n)
		young, b2 := T8110FromFDT(n)
		if a != c.t6000 || b2 != c.t8110 {
			t.Errorf("%v: t6000 %v, t8110 %v", c.names, a, b2)
		}
		if tun := append(old, young...); len(tun) != 1 || tun[0] != (Tunable{0x60, 0xff, 0x12}) {
			t.Errorf("%v: tunables %v", c.names, tun)
		}
	}
}

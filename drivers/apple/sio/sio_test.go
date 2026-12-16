package sio

import (
	"testing"

	"godeep/drivers/apple/dart"
	"godeep/kernel/fdt"
)

// From Linux on this Mac: testdata/linuxref/20261202-215842-boot/rtkit/sio.boot.trace.
func TestMsgLinuxTrace(t *testing.T) {
	for _, c := range []struct {
		v uint64
		m Msg
	}{
		{0x0000000000020100, Msg{Tag: 1, Type: MsgStart}},
		{0x0000000900670100, Msg{Tag: 1, Type: MsgStarted, Data: 9}},
		{0x000000301e030200, Msg{Tag: 2, Type: MsgSetup, Param: 0x1e, Data: 0x30}},
		{0x0000000300650200, Msg{Tag: 2, Type: MsgAck, Data: 3}},
		{0x000000540d030803, Msg{EP: 3, Tag: 8, Type: MsgSetup, Param: 0x0d, Data: 0x54}},
		{0x000fffe401030100, Msg{Tag: 1, Type: MsgSetup, Param: ParamShmemPage, Data: 0xfffe4}},
		{0x0000100002030200, Msg{Tag: 2, Type: MsgSetup, Param: ParamShmemSize, Data: ShmemSize}},
	} {
		if got := Unpack(c.v); got != c.m {
			t.Errorf("Unpack(%#016x) = %+v, want %+v", c.v, got, c.m)
		}
		if got := c.m.Pack(); got != c.v {
			t.Errorf("%+v.Pack() = %#016x, want %#016x", c.m, got, c.v)
		}
	}
	// key 0x30d of apple,sio-firmware-params: high byte in ep
	m := SetupMsg(0x30d, 0x54)
	m.Tag = 8
	if got := m.Pack(); got != 0x000000540d030803 {
		t.Errorf("SetupMsg(0x30d, 0x54) = %#016x", got)
	}
}

func TestConfigFromFDT(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("reserved-memory")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("asc-firmware@10001620000")
	b.PropU32("phandle", 20)
	b.PropRegs(2, 2, fdt.Range{Base: 0x10001620000, Size: 0x1c000})
	b.PropU32("iommu-addresses", 12, 0, 0x200000, 0, 0x1c000)
	b.End()
	b.Begin("sio-firmware-data@103d9e64000")
	b.PropU32("phandle", 21)
	b.PropRegs(2, 2, fdt.Range{Base: 0x103d9e64000, Size: 0x4000})
	b.PropU32("iommu-addresses", 99, 0, 0x1000, 0, 0x4000, 12, 0, 0x30000, 0, 0x4000)
	b.End()
	b.End()
	b.Begin("iommu@39b004000")
	b.PropU32("phandle", 10)
	b.PropU32("#iommu-cells", 1)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39b004000, Size: 0x4000})
	b.End()
	b.Begin("iommu@39b008000")
	b.PropU32("phandle", 13)
	b.PropU32("#iommu-cells", 1)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39b008000, Size: 0x8000})
	b.End()
	b.Begin("mbox@39bc08000")
	b.PropU32("phandle", 11)
	b.PropU32("#mbox-cells", 0)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39bc08000, Size: 0x4000})
	b.End()
	b.Begin("sio@39bc00000")
	b.PropU32("phandle", 12)
	b.PropStrings("compatible", Compatible)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39bc00000, Size: 0x8000})
	b.PropU32("mboxes", 11)
	b.PropU32("iommus", 10, 0, 13, 0)
	b.PropU32("memory-region", 20, 21)
	b.PropU32("apple,sio-firmware-params", 0x1e, 0x30, 0x30d, 0x54)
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
	c, err := ConfigFromFDT(root.Find("/sio@39bc00000"))
	if err != nil {
		t.Fatal(err)
	}
	if c.CPU != 0x39bc00000 || c.Mailbox != 0x39bc08000 {
		t.Fatalf("Config = %+v", c)
	}
	if len(c.DARTs) != 2 || c.DARTs[0] != (dart.Stream{Base: 0x39b004000}) || c.DARTs[1] != (dart.Stream{Base: 0x39b008000}) {
		t.Errorf("DARTs = %+v", c.DARTs)
	}
	want := []dart.Region{{Phys: 0x10001620000, Bus: 0x200000, Size: 0x1c000}, {Phys: 0x103d9e64000, Bus: 0x30000, Size: 0x4000}}
	if len(c.Firmware) != len(want) || c.Firmware[0] != want[0] || c.Firmware[1] != want[1] {
		t.Errorf("Firmware = %+v, want %+v", c.Firmware, want)
	}
	if len(c.Params) != 2 || c.Params[1] != (Param{Key: 0x30d, Value: 0x54}) {
		t.Errorf("Params = %+v", c.Params)
	}
}

// Linux plays to the HDMI port (channel 0x66) on this Mac with these.
func TestPlayMessages(t *testing.T) {
	for v, m := range map[uint64]Msg{
		0x50566:        {EP: 0x66, Tag: 5, Type: MsgConfigure},
		0x400060766:    {EP: 0x66, Tag: 7, Type: MsgIssue, Data: 4},
		0x200080680666: {EP: 0x66, Tag: 6, Type: MsgReport, Param: 0x80, Data: 0x2000},
		0x80666:        {EP: 0x66, Tag: 6, Type: MsgTerminate},
	} {
		if got := Unpack(v); got != m {
			t.Errorf("%#x: %+v, want %+v", v, got, m)
		}
	}
	if descBase+descSlots*descSize > ShmemSize {
		t.Error("descriptors don't fit")
	}
	d := descriptor(0x1234_5678_9000, 4096)
	if len(d) != descSize || d[4] != 1 || d[17] != 0x90 || d[21] != 0x12 || d[25] != 0x10 {
		t.Errorf("% x", d)
	}
}

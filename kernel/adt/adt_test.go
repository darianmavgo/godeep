package adt

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func cstr(s string) []byte { return append([]byte(s), 0) }
func u32le(vals ...uint32) []byte {
	b := make([]byte, 4*len(vals))
	for i, v := range vals {
		binary.LittleEndian.PutUint32(b[4*i:], v)
	}
	return b
}

func sampleTree() *Node {
	return &Node{
		Name: "device-tree",
		Path: "/",
		Props: []Prop{
			{Name: "name", Value: cstr("device-tree")},
			{Name: "model", Value: cstr("J316sAP")},
			{Name: "compatible", Value: append(cstr("J316sAP"), cstr("MacBookPro18,3")...)},
		},
		Children: []*Node{
			{
				Name: "cpus",
				Props: []Prop{
					{Name: "name", Value: cstr("cpus")},
				},
				Children: []*Node{
					{
						Name: "cpu0",
						Props: []Prop{
							{Name: "name", Value: cstr("cpu0")},
							{Name: "device_type", Value: cstr("cpu")},
							{Name: "cluster-type", Value: cstr("E")},
							{Name: "reg", Value: u32le(0)},
						},
					},
					{
						Name: "cpu2",
						Props: []Prop{
							{Name: "name", Value: cstr("cpu2")},
							{Name: "device_type", Value: cstr("cpu")},
							{Name: "cluster-type", Value: cstr("P")},
							{Name: "reg", Value: u32le(0x100)},
						},
					},
				},
			},
			{
				Name: "arm-io",
				Props: []Prop{
					{Name: "name", Value: cstr("arm-io")},
					{Name: "compatible", Value: cstr("arm-io,t6000")},
				},
				Children: []*Node{
					{
						Name: "uart0",
						Props: []Prop{
							{Name: "name", Value: cstr("uart0")},
							{Name: "compatible", Value: cstr("uart-1,samsung")},
							{Name: "reg", Value: u32le(0x35200000, 0x2, 0x4000, 0)},
							{Name: "placeholder", Value: []byte{1, 2, 3}, Template: true},
						},
					},
				},
			},
		},
	}
}

func TestParseAndFind(t *testing.T) {
	blob := sampleTree().Encode()
	root, err := Parse(blob)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if root.Path != "/" || root.Name != "device-tree" {
		t.Fatalf("root = %q (%q)", root.Path, root.Name)
	}
	if got := strings.Join(root.Strings("compatible"), ","); got != "J316sAP,MacBookPro18,3" {
		t.Fatalf("compatible = %q", got)
	}
	uart := root.Find("/arm-io/uart0")
	if uart == nil {
		t.Fatal("missing /arm-io/uart0")
	}
	if got := uart.Strings("compatible"); len(got) != 1 || got[0] != "uart-1,samsung" {
		t.Fatalf("uart compatible = %v", got)
	}
	var foundTmpl bool
	for _, p := range uart.Props {
		if p.Name == "placeholder" {
			foundTmpl = p.Template && bytes.Equal(p.Value, []byte{1, 2, 3})
		}
	}
	if !foundTmpl {
		t.Fatal("template property not preserved across encode/parse")
	}

	var compact, verbose bytes.Buffer
	root.Format(&compact, false)
	for _, want := range []string{`/  model="J316sAP"`, `/cpus/cpu0  cluster=E  type=cpu`, `/arm-io/uart0  compatible="uart-1,samsung"`} {
		if !strings.Contains(compact.String(), want) {
			t.Errorf("compact output missing %q:\n%s", want, compact.String())
		}
	}

	uart.Format(&verbose, true)
	for _, want := range []string{"/arm-io/uart0", `compatible = "uart-1,samsung"`, `reg = <0x35200000 0x2 0x4000 0x0>`, `(template)`} {
		if !strings.Contains(verbose.String(), want) {
			t.Errorf("verbose output missing %q:\n%s", want, verbose.String())
		}
	}
}

func TestParseRejectsMalformed(t *testing.T) {
	cases := [][]byte{
		nil,
		{1, 2, 3},
		u32le(999999, 0),    // bogus property count
		u32le(0, 999999),    // bogus child count
		u32le(1, 0, 0, 0),   // truncated property header
		append(u32le(1, 0), make([]byte, 32)...), // missing size word
	}
	for i, b := range cases {
		if _, err := Parse(b); err == nil {
			t.Errorf("case %d: expected error, got nil", i)
		}
	}
}

package wasmbin

import (
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func inspected(t *testing.T, h string) *Info {
	t.Helper()
	b, err := hex.DecodeString("0061736d01000000" + strings.ReplaceAll(h, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	m, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return m.Inspect()
}

// The module, its hash and its text are those of V8's wasm-scripts-disassembly.
func TestText(t *testing.T) {
	x := inspected(t, "010902 60016f017f 600000 03030200010a12020b02017f017c20011a412a0b040001010b 0027046e616d65000b0a6d6f64756c654e616d65010902000266310102663202080100010103 78797a")
	if x.Name != "moduleName" || x.Hash() != 0x32fa2962 || x.Code != 26 {
		t.Errorf("%s-%08x, code at %d", x.Name, x.Hash(), x.Code)
	}
	got := x.Text()
	want := `(module $moduleName
  (func $f1 (;0;) (param $var0 externref) (result i32)
    (local $xyz i32)
    (local $var2 f64)
    local.get $xyz
    drop
    i32.const 42
  )
  (func $f2 (;1;)
    nop
    nop
  )
)`
	if s := strings.Join(got.Lines, "\n"); s != want {
		t.Errorf("%s", s)
	}
	if !slices.Equal(got.At, []int{0, 28, 28, 28, 33, 35, 36, 38, 40, 41, 42, 43, 85}) || !slices.Equal(got.Bodies, []int{33, 39, 41, 44}) {
		t.Errorf("places %v, functions %v", got.At, got.Bodies)
	}
	if l := x.Breakable(0); !slices.Equal(l, []int{33, 35, 36, 38}) {
		t.Errorf("breakpoints at %v", l)
	}
}

func TestTextOfAll(t *testing.T) {
	sec := func(id, body string) string {
		body = strings.ReplaceAll(body, " ", "")
		return id + fmt.Sprintf("%02x", len(body)/2) + body
	}
	code := "01 01 7d" + // a local
		"02 40 03 7f 0c 01 0b 0e 01 00 00 0b" + // block, loop, br 1, end, br_table, end
		"42 7f 41 00 11 02 00 1a" +
		"41 00 28 00 03 1a 41 00 2f 01 00 1a" +
		"43 cdcccc3d 21 01 43 0000c07f 1a" +
		"fd 0f 1a 41 00 fd 1c 03 1a 08 00 0b"
	x := inspected(t, sec("01", "03 60 00 00 60 01 7f 00 60 01 7e 01 7c")+
		sec("02", "02 03 656e76 01 67 03 7f 00 03 656e76 02 6622 00 00")+
		sec("03", "01 01")+sec("04", "01 70 00 02")+sec("05", "01 01 01 02")+sec("0d", "01 00 01")+
		sec("06", "02 7f 01 41 05 0b 7c 00 44 9a9999999999b93f 0b")+
		sec("07", "03 01 6d 02 00 02 6f6b 00 01 02 6732 03 02")+
		sec("08", "01")+sec("09", "01 00 41 00 0b 01 01")+
		sec("0a", "01"+sec("", code))+
		sec("0b", "01 00 23 00 0b 04 61 22 0a 7f"))
	want := `(module
  (global $env.g (;0;) (import "env" "g") i32)
  (func $env.f_ (;0;) (import "env" "f\22"))
  (table $table0 2 funcref)
  (memory $m (;0;) (export "m") 1 2)
  (tag $tag0 (param i32))
  (global $global1 (mut i32) (i32.const 5))
  (global $g2 (;2;) (export "g2") f64 (f64.const 0.1))
  (start $ok)
  (elem $elem0 (i32.const 0) (ref func) (ref.func $ok))
  (func $ok (;1;) (export "ok") (param $var0 i32)
    (local $var1 f32)
    block $label0
      loop (result i32)
        br $label0
      end
      br_table $label0 $label0
    end $label0
    i64.const -1
    i32.const 0
    call_indirect (param i64) (result f64)
    drop
    i32.const 0
    i32.load offset=3 align=1
    drop
    i32.const 0
    i32.load16_u
    drop
    f32.const 0.100000001
    local.set $var1
    f32.const nan
    drop
    i8x16.splat
    drop
    i32.const 0
    i32x4.replace_lane 3
    drop
    throw $tag0
  )
  (data (global.get $env.g) "a\22\0a\7f")
)`
	if s := strings.Join(x.Text().Lines, "\n"); s != want {
		t.Errorf("%s", s)
	}
}

func TestDebugSections(t *testing.T) {
	x := inspected(t, "0015 10 736f757263654d617070696e6755524c 03 616263 0018 13 65787465726e616c5f64656275675f696e666f 03 616263 000c 0b 2e64656275675f696e666f 000b 08 6275696c645f6964 01 ab")
	if x.Map != "abc" || x.External != "abc" || !x.Dwarf || string(x.BuildID) != "\xab" {
		t.Errorf("%q %q %v %x", x.Map, x.External, x.Dwarf, x.BuildID)
	}
	if s := strings.Join(x.Text().Lines, "\n"); s != "(module\n)" {
		t.Errorf("%q", s)
	}
}

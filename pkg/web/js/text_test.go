package js

import (
	"testing"
	"unicode/utf8"
)

func TestTextCoders(t *testing.T) {
	r := newCryptoRuntime(t)
	for _, c := range []struct{ js, want string }{
		{`[...new TextEncoder().encode("aé€😀")].join()`, "97,195,169,226,130,172,240,159,152,128"},
		{`[...new TextEncoder().encode("a\ud800b\udc00")].join()`, "97,239,191,189,98,239,191,189"},
		{`new TextEncoder().encode().length`, "0"},
		{`(() => { const b = new Uint8Array(5), r = new TextEncoder().encodeInto("a😀é", b); return [r.read, r.written, ...b] })().join()`, "3,5,97,240,159,152,128"},
		{`(() => { const b = new Uint8Array(4), r = new TextEncoder().encodeInto("é€", b); return [r.read, r.written, ...b] })().join()`, "1,2,195,169,0,0"},
		{`(() => { const d = new TextDecoder, o = { stream: true }; return [[0xef], [0xbb, 0xbf, 97, 0xf0, 0x9f], [0x98], [0x80, 0xc3]].map((b) => d.decode(new Uint8Array(b), o)).join("|") + "|" + d.decode() + "|" + d.decode(new Uint8Array([98])) })()`, "|a||😀|\uFFFD|b"},
		{`new TextDecoder().decode(new Uint8Array([97, 0xe2, 0x82, 98, 0xff, 0xf0, 0x9f, 0x98]))`, "a\uFFFDb\uFFFD\uFFFD"},
		{`(() => { try { new TextDecoder("utf8", { fatal: true }).decode(new Uint8Array([0xff])) } catch (e) { return e.name } })()`, "TypeError"},
		{`(() => { try { new TextDecoder("nope") } catch (e) { return e.name } })()`, "RangeError"},
		{`new TextDecoder("utf-8", { ignoreBOM: true }).decode(new Uint8Array([0xef, 0xbb, 0xbf, 97])).length`, "2"},
		{`new TextDecoder("utf-16le").decode(new Uint8Array([0xff, 0xfe, 97, 0, 0x3d, 0xd8, 0, 0xde]))`, "a😀"},
		{`(() => { const d = new TextDecoder("shift_jis"); return d.encoding + d.decode(new Uint8Array([0x82]), { stream: true }) + d.decode(new Uint8Array([0xa0])) })()`, "shift_jisあ"},
		{`new TextDecoder("latin1").encoding + new TextDecoder("latin1").decode(new Uint8Array([0x80, 0xe9]))`, "windows-1252€é"},
		{`new TextDecoder().decode(new Uint8Array([120, 97, 98, 121]).subarray(1, 3)) + new TextDecoder().decode(new Uint8Array([99]).buffer) + new TextDecoder().decode(new DataView(new Uint8Array([100, 101]).buffer, 1))`, "abce"},
		{`Object.keys(new TextDecoder()).length + String(new TextDecoder())`, "0[object TextDecoder]"},
	} {
		if err := r.Eval(`globalThis.res = String(`+c.js+`)`, "test"); err != nil {
			t.Errorf("%s: %v", c.js, err)
			continue
		}
		if v, _ := r.V8().GetGlobal("res"); v.ToString() != c.want {
			t.Errorf("%s: %q, want %q", c.js, v.ToString(), c.want)
		}
	}
}

// However valid text is cut, the pieces decode to the whole.
func FuzzTextDecoderStream(f *testing.F) {
	f.Add([]byte("aé€😀\xff\xe2\x82"), 3)
	f.Add([]byte("\xef\xbb\xbfx"), 1)
	f.Fuzz(func(t *testing.T, b []byte, step int) {
		if step <= 0 {
			step = 1
		}
		whole, _ := newTextDecoder("utf-8", false, false).decode(b, false)
		if !utf8.ValidString(whole) {
			t.Fatalf("%q decodes to %q", b, whole)
		}
		d, got := newTextDecoder("utf-8", false, false), ""
		for rest := b; ; {
			n := min(step, len(rest))
			s, _ := d.decode(rest[:n], n < len(rest))
			got += s
			if rest = rest[n:]; len(rest) == 0 {
				break
			}
		}
		if got != whole {
			t.Errorf("%q in steps of %d: %q, want %q", b, step, got, whole)
		}
	})
}

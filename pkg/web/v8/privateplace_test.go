package v8

import (
	"strings"
	"testing"
)

// The places and words of errors around private members are Chromium 162's.
func TestPrivateErrorPlaces(t *testing.T) {
	for _, c := range [][2]string{
		{"this.#l()", "x @ 8"}, {"this.#a++", "x @ 6"}, {"this.#a += 2", "x @ 6"}, {"this.#a = 1", "x @ 6"},
		{"[this.#a] = [1]", "x @ 7"}, {"({ a: this.#a } = {})", "x @ 12"},
		{"o?.#f", "Cannot read private member #f from an object whose class did not declare it @ 2"},
		{"z.#l()", "Cannot read properties of null (reading 'P') @ 3"}, {"z.#f--", "Cannot read properties of null (reading '#f') @ 2"},
		{"this.#f()", "this[#f] is not a function @ 8"}, {"new this.#f", "this[#f] is not a constructor @ 1"},
	} {
		src := "class P { #f = 1; #l() { throw Error('x') } get #a() { throw Error('x') } set #a(v) { throw Error('x') }\nt(o, z) {\n" +
			c[0] + "\n} }\ntry { new P().t({}, null) } catch (e) { e.message + ' @ ' + e.stack.match(/:3:(\\d+)/)[1] }"
		if strings.HasPrefix(c[0], "this.#a ") || strings.HasPrefix(c[0], "this.#a+") {
			src = strings.Replace(src, "get #a() { throw Error('x') }", "get #a() { if ("+map[bool]string{true: "0", false: "1"}[c[0] == "this.#a = 1"]+") throw Error('x') }", 1)
		}
		if got := evalIn(t, TierConfig{}, src); got != c[1] {
			t.Errorf("%s: %s, not %s", c[0], got, c[1])
		}
	}
}

package mode

import (
	"slices"
	"testing"
)

// Every setting that Gomium doesn't fully use says in gomium162.txt what
// Gomium does, and those that it uses have no other value there.
func TestGomium162(t *testing.T) {
	b := Builtin()
	for _, k := range b.Keys {
		if _, ok := b.Notes[Today][k.Name]; !ok && k.Used != "used" {
			t.Errorf("%s is %q: say in gomium162.txt what Gomium does", k.Name, k.Used)
		} else if ok && k.Used == "used" {
			t.Errorf("%s is used: take it out of gomium162.txt", k.Name)
		}
	}
	for name := range b.Notes[Today] {
		if _, ok := b.Key(name); !ok {
			t.Errorf("gomium162.txt: no setting %s", name)
		}
	}
	for _, p := range platforms {
		want, _ := b.Mode(Default, p)
		have, err := b.Mode(Today, p)
		if err != nil {
			t.Fatal(err)
		}
		if have.UserAgent() != want.UserAgent() {
			t.Errorf("%s: %s", p, have.UserAgent())
		}
	}
	if !slices.ContainsFunc(b.Modes, func(m Info) bool { return m.Name == Today }) {
		t.Error("no mode " + Today)
	}
}

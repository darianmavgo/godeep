package mode

import (
	"slices"
	"strings"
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

// Every setting is of an area that says what it is about, and none is empty.
func TestAreas(t *testing.T) {
	b := Builtin()
	has := map[string]int{}
	for _, k := range b.Keys {
		area, _, _ := strings.Cut(k.Name, ".")
		has[area]++
	}
	for _, a := range b.Areas {
		if has[a.Name] == 0 || a.Meaning == "" {
			t.Errorf("%s: %d settings, %q", a.Name, has[a.Name], a.Meaning)
		}
		delete(has, a.Name)
	}
	for a := range has {
		t.Errorf("no line of the area %s", a)
	}
}

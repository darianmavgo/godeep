package mode

import (
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Every setting that Gomium doesn't fully use says in gomium162.txt what
// Gomium does, and so do those that it uses and that are otherwise there.
func TestGomium162(t *testing.T) {
	b := Builtin()
	for _, k := range b.Keys {
		if _, ok := b.Notes[Today][k.Name]; !ok && k.Used != "used" {
			t.Errorf("%s is %q: say in gomium162.txt what Gomium does", k.Name, k.Used)
		} else if ok && k.Used == "used" && len(b.Values[Today][k.Name]) == 0 {
			t.Errorf("%s is used and the same: take it out of gomium162.txt", k.Name)
		}
	}
	for name := range b.Notes[Today] {
		if _, ok := b.Key(name); !ok {
			t.Errorf("gomium162.txt: no setting %s", name)
		}
	}
	for _, p := range platforms {
		have, err := b.Mode(Today, p)
		if err != nil {
			t.Fatal(err)
		}
		if ua := have.UserAgent(); !strings.HasSuffix(ua, "; "+runtime.GOARCH+") Gomium/0.2") {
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

// TestParityRatchet locks in the current Chromium 162 vs Gomium 162 gap counts
// so closed settings can never regress without an explicit ceiling update.
func TestParityRatchet(t *testing.T) {
	const (
		maxNotUsedYet  = 227
		maxGomiumNotes = 269
	)
	b := Builtin()
	notUsed := 0
	for _, k := range b.Keys {
		if k.Used == "not used yet" {
			notUsed++
		}
	}
	notes := len(b.Notes[Today])
	t.Logf("Chromium 162 parity: %d/%d keys used (%d not used yet, %d gomium162 notes)",
		len(b.Keys)-notUsed, len(b.Keys), notUsed, notes)
	if notUsed > maxNotUsedYet {
		t.Errorf("not-used-yet keys increased to %d (ceiling %d); close the gap or update the ratchet", notUsed, maxNotUsedYet)
	}
	if notes > maxGomiumNotes {
		t.Errorf("gomium162 notes increased to %d (ceiling %d); close the gap or update the ratchet", notes, maxGomiumNotes)
	}
}


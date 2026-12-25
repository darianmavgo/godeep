package forms

import (
	"testing"

	"godeep/pkg/web/dom"
)

func input(t *testing.T, attrs string) *dom.Node {
	t.Helper()
	doc, err := dom.ParseString("<input id=x " + attrs + ">")
	if err != nil {
		t.Fatal(err)
	}
	return doc.ByID("x")
}

func TestMoved(t *testing.T) {
	for _, c := range []struct {
		attrs string
		by    float64
		want  string
	}{
		{`type=date value=2026-02-28`, 1, "2026-03-01"},
		{`type=date`, 1, "1970-01-02"},
		{`type=date value=2026-02-28 step=7 min=2026-02-26`, 1, "2026-03-05"},
		{`type=date value=275760-09-13`, 1, "275760-09-13"},
		{`type=month value=2026-12`, 2, "2027-02"},
		{`type=month value=2026-12 step=foo`, 1, "2027-01"},
		{`type=week value=2026-W53`, 1, "2027-W01"},
		{`type=time value=23:58`, 5, "23:59"},
		{`type=time step=0.5`, 1, "00:00:00.500"},
		{`type=time step=1 value=01:00`, 1, "01:00:01"},
		{`type=datetime-local value=2026-12-31T23:59`, 1, "2027-01-01T00:00"},
		{`type=number value=3`, -5, "-2"},
		{`type=number value=0.1 step=0.1`, 2, "0.3"},
		{`type=number value=3 step=2 min=2`, 1, "4"},
		{`type=number min=5 max=4`, 1, "none"},
		{`type=range value=99`, 7, "100"},
	} {
		v, same := Moved(input(t, c.attrs), c.by)
		if same {
			v = "none"
		}
		if v != c.want {
			t.Errorf("%s by %v: %q, want %q", c.attrs, c.by, v, c.want)
		}
	}
}

func TestClean(t *testing.T) {
	for _, c := range [][2]string{
		{`type=date value=0000-12-10`, ""},
		{`type=date value=10000-02-29`, "10000-02-29"},
		{`type=date value=" 2026-01-01"`, ""},
		{`type=date value=2026-02-29`, ""},
		{`type=date value=275760-09-14`, ""},
		{`type=week value=2026-w01`, ""},
		{`type=week value=2026-W53`, "2026-W53"},
		{`type=week value=2025-W53`, ""},
		{`type=time value=00:00:00.0000`, ""},
		{`type=time value=12:30:10.5`, "12:30:10.5"},
		{`type=datetime-local value="2014-01-01 00:00:00.000"`, "2014-01-01T00:00"},
		{`type=datetime-local value="2014-01-01 11:11:11.110"`, "2014-01-01T11:11:11.11"},
		{`type=number value="+1"`, ""},
		{`type=number value="1e2"`, "1e2"},
		{`type=range`, "50"},
		{`type=range value=1e-7 step=1e-7 max=1e-6`, "1e-7"},
		{`type=range value=34 step=20`, "34"},
		{`type=range min=10 max=5`, "10"},
		{`type=email value=" user@お.com "`, "user@xn--t8j.com"},
	} {
		if got := Value(input(t, c[0])); got != c[1] {
			t.Errorf("%s: %q, want %q", c[0], got, c[1])
		}
	}
}

func TestLimits(t *testing.T) {
	for _, c := range []struct {
		attrs string
		want  Flaw
	}{
		{`type=time min=22:00 max=06:00 value=23:00`, 0},
		{`type=time min=22:00 max=06:00 value=12:00`, RangeUnderflow | RangeOverflow},
		{`type=date max=0000-01-01 value=2026-01-01`, 0},
		{`type=date min=10000-01-01 value=2026-01-01`, RangeUnderflow},
		{`type=week step=2 min=2010-W02 value=2010-W03`, StepMismatch},
		{`type=month step=3 min=2010-01 value=2010-04`, 0},
		{`type=range min=10 max=5`, RangeOverflow},
	} {
		if got := Flaws(input(t, c.attrs)); got != c.want {
			t.Errorf("%s: %b, want %b", c.attrs, got, c.want)
		}
	}
}

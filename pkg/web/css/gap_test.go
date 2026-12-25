package css

import "testing"

func TestGap(t *testing.T) {
	st := &Style{FontSize: 20}
	for _, c := range []struct {
		in   string
		at   float64 // in a box of 200
		text string
	}{
		{"10px", 10, "10px"}, {"1em", 20, "20px"}, {"40%", 80, "40%"}, {"calc(10% + 5px)", 25, "calc(10% + 5px)"}, {"calc(10px - 1em)", 0, "0px"}, {"0", 0, "0px"},
	} {
		g, ok := st.parseGap(c.in)
		if !ok || g.In(200) != c.at || g.text() != c.text {
			t.Errorf("%s: %v %g %s, want %g %s", c.in, ok, g.In(200), g.text(), c.at, c.text)
		}
	}
	for _, in := range []string{"normal", "-1px", "auto", ""} {
		if _, ok := st.parseGap(in); ok {
			t.Errorf("%q is a gap", in)
		}
	}
}

func TestAcross(t *testing.T) {
	for _, c := range []struct {
		how      string
		rtl, own bool
		want     string
	}{
		{"flex-start", true, false, "flex-end"}, {"safe flex-end", true, false, "safe flex-start"}, {"left", true, true, "flex-start"},
		{"right", false, false, "flex-end"}, {"self-start", false, true, "flex-end"}, {"self-end", true, false, "flex-end"}, {"center", true, true, "center"},
	} {
		if got := Across(c.how, c.rtl, c.own); got != c.want {
			t.Errorf("%+v is %s", c, got)
		}
	}
}

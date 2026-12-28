package trace

import (
	"context"
	"testing"
)

func TestCategories(t *testing.T) {
	for _, c := range []struct {
		list, cat string
		want      bool
	}{
		{"-*,devtools.timeline", "blink,devtools.timeline", true},
		{"-*,devtools.timeline", "v8", false},
		{"-*,devtools.timeline", Details, false},
		{"-*," + Details, Details, true},
		{"", "v8", true},
		{"", Details, false},
		{"-v8", "v8", false},
		{"-v8", "blink", true},
		{"*", "v8", true},
		{"*", Details, false},
		{"disabled-by-default-devtools.*", Details, true},
	} {
		if got := NewRecorder("f", c.list).Wants(c.cat); got != c.want {
			t.Errorf("%q wants %q: %v", c.list, c.cat, got)
		}
	}
}

func TestTasks(t *testing.T) {
	var none *Page
	none.Task()()
	var s Slot
	ctx := With(context.Background(), &s)
	p := NewPage(ctx, nil, "", "", false)
	in := NewPage(ctx, p, "1", "", false)
	p.Task()()
	r := NewRecorder("F", Details)
	s.Set(r)
	end := p.Task()
	in.Task()()
	p.Task()() // nothing is done in it
	p.Now(r, "x", Details, nil)
	end()
	if l := r.Take(); len(l) != 2 || l[1].Name != "RunTask" || in.Frame(r) != "F.1" || in.Process != p.Process {
		t.Errorf("%+v, frame %s", l, in.Frame(r))
	}
}

func TestEmptyPages(t *testing.T) {
	var s Slot
	ctx := With(context.Background(), &s)
	var got []int
	for _, empty := range []bool{false, false, true, true, false, false} {
		got = append(got, NewPage(ctx, nil, "", "", empty).Process)
	}
	if got[1] != got[0]+1 || got[2] != got[1] || got[3] != got[1] || got[4] != got[1] || got[5] != got[1]+1 {
		t.Errorf("%v", got)
	}
}

package trace

import (
	"context"
	"sync"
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

// A frame that loads has tasks on a goroutine of its own, beside the page's. A recording
// goes on having tasks afterwards, and no two of them overlap.
func TestTasksOfFrames(t *testing.T) {
	var s Slot
	ctx := With(context.Background(), &s)
	p := NewPage(ctx, nil, "", "", false)
	r := NewRecorder("F", Details)
	s.Set(r)
	var all sync.WaitGroup
	for _, of := range []*Page{p, NewPage(ctx, p, "one", "", false), NewPage(ctx, p, "two", "", false)} {
		all.Go(func() {
			for range 20000 {
				task := of.Task()
				of.Task()()
				task()
			}
		})
	}
	all.Wait()
	r.Take()
	end := p.Task()
	p.Now(r, "inside", Details, nil)
	end()
	n := 0
	for _, e := range r.Take() {
		if e.Name == "RunTask" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d tasks afterwards, want 1", n)
	}
	one, two := p.Task(), NewPage(ctx, p, "three", "", false).Task()
	p.Now(r, "inside", Details, nil)
	one()
	two()
	n = 0
	for _, e := range r.Take() {
		if e.Name == "RunTask" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d tasks that overlap, want one for both", n)
	}
}

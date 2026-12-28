package trace

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestMeter(t *testing.T) {
	var s Slot
	p := NewPage(With(context.Background(), &s), nil, "", "", false)
	p.Work(Script)(true)
	m, stop := s.Measure()
	if got := m.Totals(p); got != (Totals{}) {
		t.Fatalf("counted before anyone asked: %+v", got)
	}
	const step = 5 * time.Millisecond // what a sleep of a little longer takes at least, as Windows measures it
	task := p.Work(Other)
	script := p.Work(Script)
	time.Sleep(step + time.Millisecond)
	style := p.Work(Style)
	time.Sleep(2*step + time.Millisecond)
	style(true)
	p.Work(Layout) // whose end is lost
	time.Sleep(step + time.Millisecond)
	script(false)
	script(false)
	if got := m.Totals(p); got.Took[Script] < step || got.Took[Style] < 2*step || got.Took[Layout] < step || got.Styles != 1 || got.Layouts != 0 || got.Task() < 4*step {
		t.Errorf("%+v", got)
	}
	command := p.Work(Command)
	was := m.Totals(p)
	inner := p.Work(Script)
	time.Sleep(step + time.Millisecond)
	if now := m.Totals(p); now.Took[Command]-was.Took[Command] < step || now.Took[Script] != was.Took[Script] {
		t.Errorf("a command's script: %+v after %+v", now, was)
	}
	inner(false)
	command(false)
	_, other := s.Measure()
	stop()
	stop()
	if !p.Measured() {
		t.Error("the second one's end was taken for another's")
	}
	other()
	task(false)
	if p.Measured() || len(p.working.of) != 0 {
		t.Error("still at work")
	}
	var none *Page
	none.Work(Layout)(true)
}

// A frame loads on a goroutine of its own while its page works.
func TestMeterOfFrames(t *testing.T) {
	s := new(Slot)
	p := NewPage(With(context.Background(), s), nil, "", "", false)
	m, stop := s.Measure()
	defer stop()
	var all sync.WaitGroup
	for i := range 8 {
		f := NewPage(With(context.Background(), s), p, strconv.Itoa(i), "", false)
		all.Go(func() {
			for range 2000 {
				script := f.Work(Script)
				f.Work(Layout)(true)
				script(false)
				m.Totals(f)
			}
		})
	}
	all.Wait()
	if n := len(p.working.of); n != 0 {
		t.Errorf("%d are still at work", n)
	}
}

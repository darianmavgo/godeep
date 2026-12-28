package trace

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestMeter(t *testing.T) {
	var s Slot
	p := NewPage(With(context.Background(), &s), nil, "", false)
	p.Work(Script)(true)
	m, stop := s.Measure()
	if got := m.Totals(p); got != (Totals{}) {
		t.Fatalf("counted before anyone asked: %+v", got)
	}
	const step = 5 * time.Millisecond
	task := p.Work(Other)
	script := p.Work(Script)
	time.Sleep(step)
	style := p.Work(Style)
	time.Sleep(2 * step)
	style(true)
	p.Work(Layout) // whose end is lost
	time.Sleep(step)
	script(false)
	script(false)
	if got := m.Totals(p); got.Took[Script] < step || got.Took[Style] < 2*step || got.Took[Layout] < step || got.Styles != 1 || got.Layouts != 0 || got.Task() < 4*step {
		t.Errorf("%+v", got)
	}
	command := p.Work(Command)
	was := m.Totals(p)
	inner := p.Work(Script)
	time.Sleep(step)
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

// A frame that loads works on a goroutine of its own, beside the page's.
func TestMeterFrameLoads(t *testing.T) {
	var s Slot
	ctx := With(context.Background(), &s)
	p := NewPage(ctx, nil, "", false)
	m, stop := s.Measure()
	defer stop()
	var all sync.WaitGroup
	for _, of := range []*Page{p, NewPage(ctx, p, "one", false), NewPage(ctx, p, "two", false)} {
		all.Go(func() {
			for range 20000 {
				task := of.Work(Other)
				of.Work(Script)(false)
				of.Work(Layout)(true)
				task(false)
			}
		})
	}
	all.Wait()
	if all := m.Totals(p); all.Task() == 0 {
		t.Error("nothing was counted")
	}
}

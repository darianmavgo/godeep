package dev

import (
	"strings"
	"sync"
	"testing"

	"godeep/kernel/klog"
)

// Lines from before the log exists reach it, in order, before later ones.
func TestEarlyLines(t *testing.T) {
	m := NewManager(nil, nil, nil)
	m.logf("one %d", 1)
	m.logf("two")
	l := klog.New(nil, 0)
	var wg sync.WaitGroup
	for range 4 { // drivers logging while the log arrives
		wg.Go(func() {
			for range 50 {
				m.logf("busy")
			}
		})
	}
	m.SetLog(l)
	wg.Wait()
	m.logf("three")
	s := string(l.Bytes())
	one, two, three := strings.Index(s, "s earlier) one 1\n"), strings.Index(s, "s earlier) two\n"), strings.Index(s, "] three\n")
	if one < 0 || two < one || three < two {
		t.Errorf("order %d %d %d in:\n%s", one, two, three, s)
	}
	if n := strings.Count(s, "busy\n"); n != 200 {
		t.Errorf("%d of 200 concurrent lines", n)
	}
}

func TestEarlyLinesBounded(t *testing.T) {
	m := NewManager(nil, nil, nil)
	for range earlyMax/1000 + 10 {
		m.logf("%s", strings.Repeat("x", 1000))
	}
	if m.early.size > earlyMax || m.early.lost == 0 {
		t.Errorf("%d bytes kept, %d lost", m.early.size, m.early.lost)
	}
	l := klog.New(nil, 1<<20)
	m.SetLog(l)
	if !strings.Contains(string(l.Bytes()), "more early lines dropped") {
		t.Error("the loss isn't said")
	}
}

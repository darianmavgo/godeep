package main

import "testing"

func TestMisses(t *testing.T) {
	a := result{Tests: []subtest{{"ok", 0, ""}, {"alike", 1, "x"}, {"twice", 1, "one"}, {"twice", 1, "two"}, {"other", 1, "x"}, {"better", 1, "x"}, {"gone", 3, ""}, {"random", 1, "id 1"}, {"flaky", 1, "x"}}}
	b := result{Tests: append([]subtest(nil), a.Tests...)}
	b.Tests[7].Message, b.Tests[8].Status = "id 2", 0
	g := result{Tests: []subtest{{"ok", 1, ""}, {"alike", 1, "x"}, {"twice", 1, "one"}, {"twice", 1, "2"}, {"other", 2, "x"}, {"better", 0, ""}, {"random", 1, "id 3"}, {"flaky", 1, "x"}}}
	var m misses
	m.add(test{}, a, b, g)
	if want := (misses{tests: 1, checks: 7, passed: 1, silent: 1, same: 2, other: 2, unknown: 1,
		judged: 1, parts: 8, agreed: 5, share: 5. / 8}); m != want {
		t.Errorf("got %+v, want %+v", m, want)
	}
}

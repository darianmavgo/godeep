package sh

import (
	"context"
	"slices"
	"testing"
)

func TestComplete(t *testing.T) {
	s := newShell(t)
	s.must("mkdir ram:/docs")
	s.must("echo x > ram:/docs/notes.txt")
	s.must("echo y > ram:/docs/news.txt")
	s.must("echo z > ram:/readme")
	c := completer{s.env}
	ctx := context.Background()
	for _, tc := range []struct {
		before string
		start  int
		want   []string
	}{
		{"lsd", 0, []string{"lsdev"}},
		{"echo hi | wc", 10, []string{"wc"}},
		{"cat ram:/d", 4, []string{"ram:/docs/"}},
		{"cat ram:/docs/n", 4, []string{"ram:/docs/news.txt", "ram:/docs/notes.txt"}},
		{"cat ram:/docs/no", 4, []string{"ram:/docs/notes.txt"}},
		{"ls /Volumes/ra", 3, []string{"/Volumes/ram/"}},
		{"help ec", 5, []string{"echo"}},
		{"cat ram:/zz", 4, nil},
	} {
		start, got := c.Complete(ctx, tc.before)
		if start != tc.start || !slices.Equal(got, tc.want) {
			t.Errorf("%q: %d %q, want %d %q", tc.before, start, got, tc.start, tc.want)
		}
	}
	// after cd, relative to the new directory
	s.must("cd /Volumes/ram/docs")
	if _, got := c.Complete(ctx, "cat no"); !slices.Equal(got, []string{"notes.txt"}) {
		t.Errorf("after cd: %q", got)
	}
}

func TestClear(t *testing.T) {
	s := newShell(t)
	if got := s.must("clear"); got != "\x1b[H\x1b[2J\x1b[3J" {
		t.Fatalf("clear wrote %q", got)
	}
	if got := s.must("clear -x"); got != "\x1b[H\x1b[2J" {
		t.Fatalf("clear -x wrote %q", got)
	}
}

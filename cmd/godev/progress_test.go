package godev

import (
	"testing"
)

func TestAppendedTo(t *testing.T) {
	for _, c := range []struct {
		old, cur string
		ok       bool
	}{{"a\n", "a\nb\n", true}, {"a\n", "a\n", true}, {"a\n", "A\nb\n", false}, {"ab", "a", false}} {
		if appendedTo([]byte(c.old), []byte(c.cur)) != c.ok {
			t.Errorf("%q -> %q: want %v", c.old, c.cur, c.ok)
		}
	}
}

func TestMergeLines(t *testing.T) {
	if got := mergeLines("a\nb\n", "b\n\nc"); got != "a\nb\nc\n" {
		t.Errorf("%q", got)
	}
	if got := mergeLines("", ""); got != "" {
		t.Errorf("%q", got)
	}
}

func TestLeaseIP(t *testing.T) {
	leases := "10.211.55.3=\"1733000000,1800,001c42aaaaaa,ff\"\n10.211.55.4=\"1733000100,1800,001c42abcdef,ff\"\n10.211.55.9=\"1733000200,1800,001c42abcdef,ff\"\n"
	if ip, err := leaseIP(leases, "001c42abcdef", "GoDeep"); err != nil || ip != "10.211.55.9" {
		t.Errorf("%s %v", ip, err)
	}
	if _, err := leaseIP(leases, "001c42000000", "GoDeep"); err == nil {
		t.Error("no lease: want an error")
	}
}

func TestIsVarName(t *testing.T) {
	for s, want := range map[string]bool{"BOARD": true, "PD_CPUS": true, "X1": true, "board": false, "_X": false, "": false, "A-B": false} {
		if isVarName(s) != want {
			t.Errorf("%q: want %v", s, want)
		}
	}
}

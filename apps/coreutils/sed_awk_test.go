package coreutils

import (
	"testing"
)

func TestSedSubstituteDeletePrint(t *testing.T) {
	ctx, p, out, _ := testCtxAndProc(t, []string{"s/foo/bar/g"}, "foo and foo\nbaz\n")
	if err := sedProg(ctx, p); err != nil {
		t.Fatalf("sed s///g: %v", err)
	}
	if out.String() != "bar and bar\nbaz\n" {
		t.Fatalf("got %q", out.String())
	}

	// -n with line number address and p
	ctx, p, out, _ = testCtxAndProc(t, []string{"-n", "2p"}, "one\ntwo\nthree\n")
	if err := sedProg(ctx, p); err != nil {
		t.Fatalf("sed -n 2p: %v", err)
	}
	if out.String() != "two\n" {
		t.Fatalf("got %q, want %q", out.String(), "two\n")
	}

	// /regex/d and multiple -e
	ctx, p, out, _ = testCtxAndProc(t, []string{"-e", "/skip/d", "-e", "s/ok/OK/"}, "skip me\nok line\n")
	if err := sedProg(ctx, p); err != nil {
		t.Fatalf("sed -e: %v", err)
	}
	if out.String() != "OK line\n" {
		t.Fatalf("got %q, want %q", out.String(), "OK line\n")
	}
}

func TestAwkFieldsBeginEndRegex(t *testing.T) {
	ctx, p, out, _ := testCtxAndProc(t, []string{"-F", ":", "/root/ { print $1, $3 }"}, "root:x:0:0\ndaemon:x:1:1\n")
	if err := awkProg(ctx, p); err != nil {
		t.Fatalf("awk -F: /root/: %v", err)
	}
	if out.String() != "root 0\n" {
		t.Fatalf("got %q, want %q", out.String(), "root 0\n")
	}

	// BEGIN + sum + END + NR/NF
	ctx, p, out, _ = testCtxAndProc(t, []string{`BEGIN { print "start" } { sum += $2 } END { print "total", sum, NR }`}, "a 10\nb 25\nc 5\n")
	if err := awkProg(ctx, p); err != nil {
		t.Fatalf("awk BEGIN/END: %v", err)
	}
	want := "start\ntotal 40 3\n"
	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
}

package gocmd

import (
	"context"
	"testing"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func TestNeedsStdlib(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"build", "."}, true},
		{[]string{"-C", "/tmp/selftest-gobuild", "build", "-trimpath", "-o", "hello", "."}, true},
		{[]string{"-C=/tmp/selftest-gobuild", "test"}, true},
		{[]string{"--C", "/tmp", "vet"}, true},
		{[]string{"run", "."}, true},
		{[]string{"list", "std"}, true},
		{[]string{"fmt", "./..."}, true},
		{[]string{"doc", "fmt"}, true},
		{[]string{"install", "."}, true},
		{[]string{"generate"}, true},
		{[]string{"-C", "/tmp/selftest-gobuild"}, false},
		{[]string{"env"}, false},
		{[]string{"version"}, false},
		{[]string{"help", "build"}, false},
		{nil, false},
	}
	for _, c := range cases {
		if got := needsStdlib(c.args); got != c.want {
			t.Errorf("needsStdlib(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}

func TestGoRegistered(t *testing.T) {
	p, ok := prog.Lookup("go")
	if !ok || p.Main == nil {
		t.Fatal("go is not registered")
	}
	if p.Usage == "" {
		t.Fatal("go has no usage")
	}
	err := p.Main(context.Background(), &proc.Proc{})
	if err == nil {
		t.Fatal("host go command ran")
	}
}

func TestRunsProgram(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{[]string{"-C", "/build", "test", "-v", "./..."}, true},
		{[]string{"run", "."}, true},
		{[]string{"-C", "test", "build"}, false},
		{nil, false},
	} {
		if got := runsProgram(c.args); got != c.want {
			t.Errorf("runsProgram(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}

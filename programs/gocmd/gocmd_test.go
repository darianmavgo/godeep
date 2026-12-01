package gocmd

import (
	"context"
	"testing"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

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

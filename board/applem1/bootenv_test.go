package applem1

import (
	"slices"
	"testing"
)

func TestBootEnv(t *testing.T) {
	got := bootEnv("godeep.smp=2 GODEBUG=gctrace=1,schedtrace=1000 GOTRACEBACK=system quiet 9X=1 lower=1 _A=b =x")
	want := []string{"GODEBUG=gctrace=1,schedtrace=1000", "GOTRACEBACK=system", "_A=b"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if bootEnv("") != nil {
		t.Fatal("empty bootargs gave an environment")
	}
}

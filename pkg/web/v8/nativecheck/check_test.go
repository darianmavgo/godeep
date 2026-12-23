package nativecheck

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// Loops on numbers give the same with machine code as in Ignition.
// NATIVE_SEEDS sets how many scripts to try.
func TestAgree(t *testing.T) {
	n := 200
	if s, err := strconv.Atoi(os.Getenv("NATIVE_SEEDS")); err == nil {
		n = s
	}
	loops, err := Agree(t.Context(), 0, n)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(loops, "loops with machine code")
}

func TestRun(t *testing.T) {
	if testing.Short() {
		t.Skip("takes seconds")
	}
	var b strings.Builder
	err := Run(t.Context(), &b, 20)
	t.Log("\n" + b.String())
	if err != nil {
		t.Fatal(err)
	}
}

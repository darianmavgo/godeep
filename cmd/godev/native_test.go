package godev

import (
	"os"
	"testing"
)

func TestWantGoBoot(t *testing.T) {
	t.Setenv("GOBOOT", "")
	makeRun := func(args map[string]string, goals []string) *Run {
		return &Run{
			vars:  &Vars{args: args, saved: map[string]string{}},
			done:  map[string]bool{},
			goals: goals,
		}
	}

	// Ensure env var doesn't shadow default lookup in this test.
	t.Run("default on linux uses GoBoot", func(t *testing.T) {
		// lookup checks os.LookupEnv, so unset GOBOOT for default path.
		unsetEnv(t, "GOBOOT")
		r := makeRun(nil, []string{"native"})
		got, err := wantGoBoot(r, "linux")
		if err != nil || !got {
			t.Fatalf("got (%v, %v), want (true, nil)", got, err)
		}
	})

	t.Run("GOBOOT=0 returns error (m1n1 removed)", func(t *testing.T) {
		unsetEnv(t, "GOBOOT")
		r := makeRun(map[string]string{"GOBOOT": "0"}, []string{"native"})
		if _, err := wantGoBoot(r, "linux"); err == nil {
			t.Fatal("expected error for GOBOOT=0 now that m1n1 install path is removed")
		}
	})

	t.Run("STABLE=1 uses GoBoot", func(t *testing.T) {
		unsetEnv(t, "GOBOOT")
		r := makeRun(map[string]string{"STABLE": "1"}, []string{"native"})
		got, err := wantGoBoot(r, "linux")
		if err != nil || !got {
			t.Fatalf("got (%v, %v), want (true, nil)", got, err)
		}
	})

	t.Run("STABLE=1 with explicit GOBOOT=1 uses GoBoot", func(t *testing.T) {
		unsetEnv(t, "GOBOOT")
		r := makeRun(map[string]string{"STABLE": "1", "GOBOOT": "1"}, []string{"native"})
		got, err := wantGoBoot(r, "linux")
		if err != nil || !got {
			t.Fatalf("got (%v, %v), want (true, nil)", got, err)
		}
	})

	t.Run("STABLE=1 with goboot goal uses GoBoot", func(t *testing.T) {
		unsetEnv(t, "GOBOOT")
		r := makeRun(map[string]string{"STABLE": "1"}, []string{"install", "goboot"})
		got, err := wantGoBoot(r, "linux")
		if err != nil || !got {
			t.Fatalf("got (%v, %v), want (true, nil)", got, err)
		}
	})

	t.Run("self-hosted godeep with default skips GoBoot without error", func(t *testing.T) {
		unsetEnv(t, "GOBOOT")
		r := makeRun(nil, []string{"native"})
		got, err := wantGoBoot(r, "godeep")
		if err != nil || got {
			t.Fatalf("got (%v, %v), want (false, nil)", got, err)
		}
	})

	t.Run("self-hosted godeep with explicit GOBOOT=1 errors", func(t *testing.T) {
		unsetEnv(t, "GOBOOT")
		r := makeRun(map[string]string{"GOBOOT": "1"}, []string{"native"})
		if _, err := wantGoBoot(r, "godeep"); err == nil {
			t.Fatal("expected error on GOOS=godeep with explicit GOBOOT=1")
		}
	})
}

func TestGobootCommand(t *testing.T) {
	if targets["boot"] != nil {
		t.Fatal("make boot was removed")
	}
	makeRun := func(goals []string) *Run {
		return &Run{goals: goals, vars: &Vars{args: map[string]string{}, saved: map[string]string{}}}
	}
	if !gobootStandalone(makeRun([]string{"goboot"})) || !gobootWantsInstall(makeRun([]string{"goboot", "install"})) {
		t.Fatal("make goboot builds the image; make goboot install also installs")
	}
	if gobootWantsInstall(makeRun([]string{"goboot"})) {
		t.Fatal("make goboot stops after the image")
	}
	for _, goals := range [][]string{{"native"}, {"install"}, {"install", "goboot"}, {"goboot-stage1"}, {"native", "install"}} {
		r := makeRun(goals)
		if gobootStandalone(r) || gobootWantsInstall(r) {
			t.Fatalf("%v is a dependency, not make goboot", goals)
		}
	}
	loader := makeRun([]string{"goboot", "install"})
	loader.vars.args["GOBOOT_LOADER"] = "1"
	if gobootStandalone(loader) || gobootWantsInstall(loader) {
		t.Fatal("GOBOOT_LOADER=1 builds goboot.bin only")
	}
}

func unsetEnv(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "")
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
}

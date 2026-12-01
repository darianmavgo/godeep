package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadSteps(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "suite.steps")
	body := "# comment\n\ncat proc:/version=>GOMAXPROCS=${PD_CPUS}\nload:burn ${PD_CPUS} 10=>${PD_LOAD}\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PD_CPUS", "4")
	t.Setenv("PD_LOAD", "3.5")
	got, err := loadSteps(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"cat proc:/version=>GOMAXPROCS=4", "load:burn 4 10=>3.5"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got %#v", got)
	}

	bad := filepath.Join(dir, "bad.steps")
	if err := os.WriteFile(bad, []byte("no arrow\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSteps(bad); err == nil {
		t.Fatal("expected an error for a step without =>")
	}
}

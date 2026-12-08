package godev

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReplaceFileRetryAndSyncDir(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "godeep.new.exe")
	dst := filepath.Join(tmp, "out", "godeep.exe")

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := replaceFileRetry(src, dst); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "new" {
		t.Fatalf("dst = %q, err = %v", got, err)
	}

	buildDir := filepath.Join(tmp, "build")
	runDir := filepath.Join(tmp, "run")
	if err := os.MkdirAll(filepath.Join(buildDir, "Assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runDir, "stale"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "stale", "old.dll"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(buildDir, "GoDeepUI.exe"), []byte("exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(buildDir, "Assets", "icon.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := syncDir(buildDir, runDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(runDir, "stale", "old.dll")); !os.IsNotExist(err) {
		t.Fatalf("stale file survived syncDir: err=%v", err)
	}
	if b, err := os.ReadFile(filepath.Join(runDir, "Assets", "icon.png")); err != nil || string(b) != "png" {
		t.Fatalf("Assets/icon.png = %q %v", b, err)
	}
}

func TestWinHotUIWatchSnapshot(t *testing.T) {
	tmp := t.TempDir()
	for _, rel := range []string{"src/MainWindow.xaml.cs", "src/bin/Debug/GoDeepUI.dll", "src/obj/tmp.cs"} {
		p := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("v1"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	r := &Run{root: tmp}
	w := watch{
		dirs: []string{"src"},
		exts: []string{".cs", ".xaml", ".csproj", ".ico", ".png"},
		skip: []string{"bin", "obj", ".vs"},
	}
	s1 := snapshot(r, w)

	// Changing ignored bin/ or obj/ files must not trigger a reload.
	now := time.Now().Add(2 * time.Second)
	_ = os.WriteFile(filepath.Join(tmp, "src/obj/tmp.cs"), []byte("changed-obj"), 0o644)
	_ = os.Chtimes(filepath.Join(tmp, "src/obj/tmp.cs"), now, now)
	if s2 := snapshot(r, w); s2 != s1 {
		t.Fatalf("ignored obj/ change modified snapshot")
	}

	// Changing a watched .cs file must change the snapshot.
	cs := filepath.Join(tmp, "src/MainWindow.xaml.cs")
	_ = os.WriteFile(cs, []byte("v2-edited"), 0o644)
	_ = os.Chtimes(cs, now, now)
	if s3 := snapshot(r, w); s3 == s1 {
		t.Fatalf("watched .cs edit did not change snapshot")
	}
}

func TestWithEnvReplacesCaseInsensitively(t *testing.T) {
	in := []string{"PATH=C:\\bin", "godeep_bin=C:\\old\\godeep.exe"}
	got := withEnv(in, "GODEEP_BIN", "C:\\new\\godeep.exe")
	if len(got) != 2 || got[0] != "PATH=C:\\bin" || got[1] != "GODEEP_BIN=C:\\new\\godeep.exe" {
		t.Fatalf("got %v", got)
	}
}

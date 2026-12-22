package sh

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

func filesEnv(t *testing.T) (context.Context, Env, *memfs.FS, *memfs.FS) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ns := vfs.New(ctx, nil)
	a, b := memfs.New("GODEEPDATA"), memfs.New("ram")
	b.Limit = 1 << 20
	ns.Mount("GODEEPDATA", a)
	ns.Mount("ram", b)
	return ctx, Env{FS: ns, Cwd: "/"}, a, b
}

func put(t *testing.T, w vfs.Writable, name, text string) {
	t.Helper()
	if err := makeDirs(w, path.Dir(name)); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteFile(name, []byte(text)); err != nil {
		t.Fatal(err)
	}
}

func has(f fs.FS, name, text string) bool {
	b, err := fs.ReadFile(f, name)
	return err == nil && string(b) == text
}

func TestTrashAndRestore(t *testing.T) {
	ctx, env, _, ram := filesEnv(t)
	put(t, ram, "d/a.txt", "one")
	put(t, ram, "d/sub/b.txt", "two")
	for _, p := range []string{"/ram/d/a.txt", "/ram/d/sub"} {
		if err := trashPath(ctx, env, p); err != nil {
			t.Fatal(err)
		}
	}
	put(t, ram, "d/a.txt", "newer") // the name is taken when a.txt comes back
	put(t, ram, "e/a.txt", "three")
	if err := trashPath(ctx, env, "/ram/e/a.txt"); err != nil {
		t.Fatal(err)
	}
	all, err := trashed(ctx, env)
	if err != nil || len(all) != 3 {
		t.Fatalf("%v %v", all, err)
	}
	if all[0].Stored == all[2].Stored {
		t.Error("two files in one place")
	}
	to, err := restoreTrash(ctx, env, all[2])
	if err != nil || to != "/ram/d/a 2.txt" || !has(ram, "d/a 2.txt", "one") || !has(ram, "d/a.txt", "newer") {
		t.Errorf("restored to %s: %v", to, err)
	}
	if err := ram.Remove("e"); err != nil {
		t.Fatal(err)
	}
	if to, err := restoreTrash(ctx, env, all[0]); err != nil || !has(ram, "e/a.txt", "three") {
		t.Errorf("its directory was gone: %s %v", to, err)
	}
	if n, err := emptyTrash(ctx, env); n != 1 || err != nil {
		t.Errorf("emptied %d %v", n, err)
	}
	if ents, _ := fs.ReadDir(ram, trashDir); len(ents) != 0 {
		t.Errorf("left %v", ents)
	}
	for _, p := range []string{"/ram", "/ram/.Trash", "/", "/ram/none"} {
		if trashPath(ctx, env, p) == nil {
			t.Errorf("%s went to the trash", p)
		}
	}
	// Gone from the volume (a RAM disk after a boot): forgotten.
	put(t, ram, "x", "x")
	if err := trashPath(ctx, env, "/ram/x"); err != nil {
		t.Fatal(err)
	}
	_ = ram.Remove(".Trash/x")
	if all, _ := trashed(ctx, env); len(all) != 0 {
		t.Errorf("still lists %v", all)
	}
}

func TestPlace(t *testing.T) {
	ctx, env, data, ram := filesEnv(t)
	put(t, ram, "a/f", "f")
	put(t, ram, "a/sub/g", "g")
	_ = ram.Mkdir("b")
	if p, err := place(ctx, env, "/ram/a/f", "/ram/b", false); err != nil || p != "/ram/b/f" || has(ram, "a/f", "f") || !has(ram, "b/f", "f") {
		t.Errorf("move: %s %v", p, err)
	}
	if _, err := place(ctx, env, "/ram/b/f", "/ram/b", true); err != nil || !has(ram, "b/f 2", "f") {
		t.Errorf("a copy beside it: %v", err)
	}
	if _, err := place(ctx, env, "/ram/a", "/Volumes/GODEEPDATA", false); err != nil || !has(data, "a/sub/g", "g") || !has(ram, "a/sub/g", "g") {
		t.Errorf("across volumes it copies: %v", err)
	}
	if _, err := place(ctx, env, "/ram/a", "/ram/a/sub", false); err == nil {
		t.Error("a directory moved into itself")
	}
	if p, err := renamePath(ctx, env, "/ram/b/f", "g h"); err != nil || p != "/ram/b/g h" {
		t.Errorf("rename: %s %v", p, err)
	}
	if _, err := renamePath(ctx, env, "/ram/b/g h", "f 2"); err == nil || !has(ram, "b/f 2", "f") {
		t.Error("renamed over another file")
	}
	if _, err := renamePath(ctx, env, "/ram/b/g h", "../x"); err == nil {
		t.Error("a name with a slash")
	}
	put(t, data, "big", string(make([]byte, 2<<20)))
	if _, err := place(ctx, env, "/Volumes/GODEEPDATA/big", "/ram", false); err == nil {
		t.Error("2 MB fit in 1 MB")
	}
	if _, err := fs.Stat(ram, "big"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("half a copy stayed: %v", err)
	}
}

func TestIndexAndSearch(t *testing.T) {
	ctx, env, data, ram := filesEnv(t)
	put(t, ram, "notes/Holiday plan.txt", "x")
	put(t, ram, "notes/other.txt", "x")
	put(t, data, "holiday/plan b", "x")
	st := settings.Open(data)
	for _, v := range indexedVolumes(ctx, env) {
		if _, full, err := indexVolume(ctx, env, st, v, 0); err != nil || !full {
			t.Fatal(v, full, err)
		}
	}
	got, err := st.SearchFiles(ctx, "plan holiday", 10)
	if err != nil || len(got) != 1 || got[0].Path != "notes/Holiday plan.txt" {
		t.Fatalf("%v %v", got, err)
	}
	_ = ram.Remove("notes/other.txt")
	if _, _, err := indexVolume(ctx, env, st, "ram", 0); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.SearchFiles(ctx, "other", 10); len(got) != 0 {
		t.Errorf("a deleted file is still found: %v", got)
	}
}

func TestCalc(t *testing.T) {
	for s, want := range map[string]float64{"1+2*3": 7, "(1+2)*3": 9, "2^3^2": 512, "-2^2": -4, "10/4": 2.5, "1,000 × 3": 3000, "7%4": 3, "2*-3": -6} {
		if got, ok := calc(s); !ok || got != want {
			t.Errorf("%s = %v %v, want %v", s, got, ok, want)
		}
	}
	for _, s := range []string{"", "42", "1+", "1/0", "foo", "2 apples", "(1+2", "1..2+1", "a-b"} {
		if got, ok := calc(s); ok {
			t.Errorf("%q = %v", s, got)
		}
	}
}

func TestNightSchedule(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 16, h, m, 0, 0, time.UTC) }
	n := defNight
	if err := n.set([]string{"auto"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		h, m int
		on   bool
	}{{21, 59, false}, {22, 0, true}, {3, 0, true}, {6, 59, true}, {7, 0, false}, {12, 0, false}} {
		if got := n.warmthAt(at(c.h, c.m)) > 0; got != c.on {
			t.Errorf("%02d:%02d: %v", c.h, c.m, got)
		}
	}
	_ = n.set([]string{"auto", "13:00", "14:00"})
	if n.warmthAt(at(13, 30)) == 0 || n.warmthAt(at(23, 0)) != 0 {
		t.Error("a schedule inside one day")
	}
	for _, bad := range [][]string{{"auto", "25:00", "1:00"}, {"0"}, {"101"}, {"auto", "1:00"}, {"x"}} {
		if n.set(bad) == nil {
			t.Errorf("took %v", bad)
		}
	}
}

func TestZoomSteps(t *testing.T) {
	z := defZoom
	for range 20 {
		_ = z.set("in")
	}
	if z.Percent != 800 {
		t.Errorf("in: %d", z.Percent)
	}
	for range 20 {
		_ = z.set("out")
	}
	if z.Percent != 100 {
		t.Errorf("out: %d", z.Percent)
	}
}

func TestBatteryStep(t *testing.T) {
	last := 0
	var warned []int
	for _, c := range []struct {
		pct int
		ch  bool
	}{{30, false}, {20, false}, {19, false}, {10, false}, {9, false}, {9, true}, {9, false}} {
		var w int
		if w, last = batteryStep(c.pct, c.ch, last); w != 0 {
			warned = append(warned, w)
		}
	}
	if len(warned) != 3 || warned[0] != 20 || warned[1] != 10 || warned[2] != 10 {
		t.Errorf("warned at %v", warned)
	}
}

func TestShQuote(t *testing.T) {
	for in, want := range map[string]string{"/ram/a.txt": "/ram/a.txt", "a b": "'a b'", "it's": `'it'\''s'`, "": "''", "$x": "'$x'"} {
		if got := shQuote(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
}

func TestPrinted(t *testing.T) {
	before := "godeep> ls\na\nb\ngodeep>"
	if got := printed(before, before+"\na\nnew line\n"); got != "a. new line" {
		t.Errorf("%q", got)
	}
	if got := printed(before, before); got != "" {
		t.Errorf("%q", got)
	}
}

// TestUserVolumes: a partition mounted by its label is listed once, and a
// directory shown as a volume isn't indexed twice.
func TestUserVolumes(t *testing.T) {
	ctx, env, data, _ := filesEnv(t)
	env.FS.Mount("nvme0p5", data)
	env.FS.Mount("Papers", vfs.SubVolume(data, "Documents", "Papers"))
	if got := userVolumes(ctx, env); !slices.Equal(got, []string{"GODEEPDATA", "Papers", "ram"}) {
		t.Errorf("listed %v", got)
	}
	if got := indexedVolumes(ctx, env); !slices.Equal(got, []string{"GODEEPDATA", "ram"}) {
		t.Errorf("indexed %v", got)
	}
}

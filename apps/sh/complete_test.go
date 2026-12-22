package sh

import (
	"context"
	"slices"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
)

func TestComplete(t *testing.T) {
	s := newShell(t)
	s.must("mkdir ram:/docs")
	s.must("echo x > ram:/docs/notes.txt")
	s.must("echo y > ram:/docs/news.txt")
	s.must("echo z > ram:/readme")
	c := completer{s.env}
	ctx := context.Background()
	for _, tc := range []struct {
		before string
		start  int
		want   []string
	}{
		{"lsd", 0, []string{"lsdev"}},
		{"echo hi | wc", 10, []string{"wc"}},
		{"cat ram:/d", 4, []string{"ram:/docs/"}},
		{"cat ram:/docs/n", 4, []string{"ram:/docs/news.txt", "ram:/docs/notes.txt"}},
		{"cat ram:/docs/no", 4, []string{"ram:/docs/notes.txt"}},
		{"ls /ra", 3, []string{"/ram/"}},
		{"ls /Volumes/ra", 3, nil},
		{"help ec", 5, []string{"echo"}},
		{"cat ram:/zz", 4, nil},
	} {
		start, got := c.Complete(ctx, tc.before)
		if start != tc.start || !slices.Equal(got, tc.want) {
			t.Errorf("%q: %d %q, want %d %q", tc.before, start, got, tc.start, tc.want)
		}
	}
	// after cd, relative to the new directory
	s.must("cd /ram/docs")
	if _, got := c.Complete(ctx, "cat no"); !slices.Equal(got, []string{"notes.txt"}) {
		t.Errorf("after cd: %q", got)
	}
}

func TestLSVolumesLayout(t *testing.T) {
	s := newShell(t)
	s.env.FS.Mount("Documents", memfs.New("Documents"))
	s.env.FS.Mount("sys", memfs.New("sys"))
	s.env.FS.Mount("GODEEPDATA", memfs.New("GODEEPDATA"))
	s.env.FS.Mount("Macintosh HD", memfs.New("Macintosh HD"))

	rootVols := []string{"Documents", "ram", "proc", "sys"}
	extVols := []string{"GODEEPDATA", "Macintosh HD"}

	// 1. ls /Volumes: external volumes only, never root volumes.
	lsVols := s.must("ls /Volumes")
	for _, v := range extVols {
		if !strings.Contains(lsVols, v+"/") {
			t.Errorf("ls /Volumes missing %q:\n%s", v, lsVols)
		}
	}
	for _, r := range rootVols {
		if strings.Contains(lsVols, r+"/") {
			t.Errorf("ls /Volumes unexpectedly included root volume %q:\n%s", r, lsVols)
		}
	}

	// 2. ls /: Volumes/ and root volumes, not external volumes.
	lsRoot := s.must("ls /")
	if !strings.Contains(lsRoot, "Volumes/") {
		t.Errorf("ls / missing Volumes/:\n%s", lsRoot)
	}
	for _, r := range rootVols {
		if !strings.Contains(lsRoot, r+"/") {
			t.Errorf("ls / missing root volume %q:\n%s", r, lsRoot)
		}
	}
	for _, v := range extVols {
		if strings.Contains(lsRoot, v+"/") {
			t.Errorf("ls / unexpectedly included external volume %q:\n%s", v, lsRoot)
		}
	}

	// 3. Glob /Volumes/*: external volumes only, never root volumes.
	globVols := s.must("echo /Volumes/*")
	for _, v := range extVols {
		if !strings.Contains(globVols, "/Volumes/"+v) {
			t.Errorf("glob /Volumes/* missing %q: %q", v, globVols)
		}
	}
	for _, r := range rootVols {
		if strings.Contains(globVols, "/Volumes/"+r) {
			t.Errorf("glob /Volumes/* unexpectedly included root volume %q: %q", r, globVols)
		}
	}

	// 4. Glob /*: /Volumes and root volumes only.
	globRoot := s.must("echo /*")
	if !strings.Contains(globRoot, "/Volumes") {
		t.Errorf("glob /* missing /Volumes: %q", globRoot)
	}
	for _, r := range rootVols {
		if !strings.Contains(globRoot, "/"+r) {
			t.Errorf("glob /* missing root volume %q: %q", r, globRoot)
		}
	}
	for _, v := range extVols {
		if strings.Contains(globRoot, "/"+v) {
			t.Errorf("glob /* unexpectedly included external volume %q: %q", v, globRoot)
		}
	}

	// 5. Tab completion under /Volumes/ and /.
	c := completer{s.env}
	ctx := context.Background()
	_, volComp := c.Complete(ctx, "ls /Volumes/")
	wantVolComp := []string{"/Volumes/GODEEPDATA/", "/Volumes/Macintosh HD/"}
	if !slices.Equal(volComp, wantVolComp) {
		t.Errorf("complete /Volumes/ = %q, want %q", volComp, wantVolComp)
	}
	for _, r := range rootVols {
		if slices.Contains(volComp, "/Volumes/"+r+"/") {
			t.Errorf("complete /Volumes/ unexpectedly included root volume %q: %q", r, volComp)
		}
	}

	_, rootComp := c.Complete(ctx, "ls /")
	wantRootComp := []string{"/Documents/", "/Volumes/", "/proc/", "/ram/", "/sys/"}
	if !slices.Equal(rootComp, wantRootComp) {
		t.Errorf("complete / = %q, want %q", rootComp, wantRootComp)
	}
}

func TestFilesSidebarSections(t *testing.T) {
	ctx, env, _, _ := filesEnv(t)
	env.FS.Mount("Documents", memfs.New("Documents"))
	env.FS.Mount("BOOTGODEEP1", memfs.New("BOOTGODEEP1"))
	env.FS.Mount("Macintosh HD", vfs.ReadOnly(memfs.New("Macintosh HD")))

	items := buildSidebar(ctx, env)
	want := []struct {
		header bool
		label  string
		path   string
		badge  string
	}{
		{header: true, label: "Favorites"},
		{label: "Documents", path: "/Documents"},
		{label: "GODEEPDATA", path: "/Volumes/GODEEPDATA"},
		{label: "ram", path: "/ram"},
		{label: "Trash", path: inTrash},
		{header: true, label: "Locations"},
		{label: "BOOTGODEEP1", path: "/Volumes/BOOTGODEEP1", badge: "RW"},
		{label: "Macintosh HD", path: "/Volumes/Macintosh HD", badge: "RO"},
	}
	if len(items) != len(want) {
		t.Fatalf("sidebar len=%d (%+v), want %d", len(items), items, len(want))
	}
	for i, w := range want {
		got := items[i]
		if got.header != w.header || got.label != w.label || got.path != w.path || got.badge != w.badge {
			t.Errorf("sidebar[%d] = %+v, want %+v", i, got, w)
		}
	}
}

func TestClear(t *testing.T) {
	s := newShell(t)
	if got := s.must("clear"); got != "\x1b[H\x1b[2J\x1b[3J" {
		t.Fatalf("clear wrote %q", got)
	}
	if got := s.must("clear -x"); got != "\x1b[H\x1b[2J" {
		t.Fatalf("clear -x wrote %q", got)
	}
}

package vfs_test

import (
	"context"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
)

func TestMacOSVolumePaths(t *testing.T) {
	cases := []struct {
		in      string
		wantVol string
		wantRel string
	}{
		{"/Volumes/GODEEPDATA/godeep/godeep.db", "GODEEPDATA", "godeep/godeep.db"},
		{"/Volumes/GODEEPDATA", "GODEEPDATA", "."},
		{"/Volumes/GODEEPDATA/", "GODEEPDATA", "."},
		{"/Volumes/nvme0p2/docs/readme.md", "nvme0p2", "docs/readme.md"},
		{"/ram/notes.txt", "ram", "notes.txt"},
		{"/ram", "ram", "."},
		{"/Documents/a.txt", "Documents", "a.txt"},
		{"/GODEEPDATA/godeep/log.txt", "GODEEPDATA", "godeep/log.txt"},
		// Legacy fallback still parses cleanly
		{"GODEEPDATA:/godeep/log.txt", "GODEEPDATA", "godeep/log.txt"},
		{"ram:notes.txt", "ram", "notes.txt"},
	}
	for _, tc := range cases {
		vol, rel, err := vfs.Split(tc.in)
		if err != nil {
			t.Errorf("Split(%q): unexpected err %v", tc.in, err)
			continue
		}
		if vol != tc.wantVol || rel != tc.wantRel {
			t.Errorf("Split(%q) = (%q, %q), want (%q, %q)", tc.in, vol, rel, tc.wantVol, tc.wantRel)
		}
	}

	if got := vfs.MountPoint("GODEEPDATA"); got != "/Volumes/GODEEPDATA" {
		t.Errorf("MountPoint(GODEEPDATA) = %q, want /Volumes/GODEEPDATA", got)
	}
	if got := vfs.MountPoint("ram"); got != "/ram" {
		t.Errorf("MountPoint(ram) = %q, want /ram", got)
	}
	if got := vfs.FormatPath("GODEEPDATA", "godeep/godeep.db"); got != "/Volumes/GODEEPDATA/godeep/godeep.db" {
		t.Errorf("FormatPath = %q", got)
	}
	if got := vfs.FormatPath("ram", "."); got != "/ram" {
		t.Errorf("FormatPath(ram, .) = %q", got)
	}

	// Verify NS.Resolve opens via macOS /Volumes/<NAME>/...
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	m := memfs.New("GODEEPDATA")
	if err := m.Mkdir("godeep"); err != nil {
		t.Fatal(err)
	}
	if err := m.WriteFile("godeep/hello.txt", []byte("hi")); err != nil {
		t.Fatal(err)
	}
	ns.Mount("GODEEPDATA", m)
	v, rel, err := ns.Resolve(ctx, "/Volumes/GODEEPDATA/godeep/hello.txt")
	if err != nil || v == nil || rel != "godeep/hello.txt" {
		t.Fatalf("Resolve(/Volumes/GODEEPDATA/godeep/hello.txt) = (%v, %q, %v)", v, rel, err)
	}
}

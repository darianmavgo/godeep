package vfs_test

import (
	"context"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/block"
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

func TestFriendlyVolumeNames(t *testing.T) {
	cases := []struct {
		name   string
		part   *block.Partition
		fsType string
		label  string
		want   string
	}{
		{
			name:   "FAT32 GODEEPDATA label",
			part:   &block.Partition{Index: 7, Type: "basic data"},
			fsType: "fat32",
			label:  "GODEEPDATA",
			want:   "GODEEPDATA",
		},
		{
			name:   "FAT32 BOOTGODEEP1 label",
			part:   &block.Partition{Index: 6, Type: "EFI system"},
			fsType: "fat32",
			label:  "BOOTGODEEP1",
			want:   "BOOTGODEEP1",
		},
		{
			name:   "EFI fallback when label is NO NAME",
			part:   &block.Partition{Index: 1, Type: "EFI system"},
			fsType: "fat32",
			label:  "NO NAME",
			want:   "EFI system",
		},
		{
			name:   "APFS Macintosh HD label",
			part:   &block.Partition{Index: 2, Name: "Apple_APFS", Type: "APFS"},
			fsType: "apfs",
			label:  "Macintosh HD",
			want:   "Macintosh HD",
		},
		{
			name:   "APFS fallback type",
			part:   &block.Partition{Index: 3, Type: "APFS"},
			fsType: "apfs",
			label:  "",
			want:   "Apple APFS",
		},
		{
			name:   "APFS GPT name normalized",
			part:   &block.Partition{Index: 3, Name: "Apple_APFS", Type: "APFS"},
			fsType: "apfs",
			label:  "",
			want:   "Apple APFS",
		},
		{
			name:   "Linux GPT name Omarchy",
			part:   &block.Partition{Index: 5, Name: "Omarchy", Type: "Linux data"},
			fsType: "ext4",
			label:  "",
			want:   "Omarchy",
		},
		{
			name:   "Sanitizes slash and colon",
			part:   &block.Partition{Index: 4, Name: "Mac/OS:Data"},
			fsType: "apfs",
			label:  "",
			want:   "Mac-OS-Data",
		},
	}
	for _, tc := range cases {
		if got := vfs.FriendlyName(tc.part, tc.fsType, tc.label); got != tc.want {
			t.Errorf("%s: FriendlyName = %q, want %q", tc.name, got, tc.want)
		}
	}

	// Collision-free naming and root-volume protection.
	used := map[string]bool{"GODEEPDATA": true}
	if got := vfs.UniqueFriendlyName("EFI system", "nvme0p1", used); got != "EFI system" {
		t.Errorf("first EFI = %q, want EFI system", got)
	}
	used["EFI system"] = true
	if got := vfs.UniqueFriendlyName("EFI system", "nvme0p4", used); got != "EFI system 2" {
		t.Errorf("second EFI = %q, want EFI system 2", got)
	}
	if got := vfs.UniqueFriendlyName("Documents", "nvme0p8", used); got != "nvme0p8" {
		t.Errorf("root-volume collision = %q, want nvme0p8", got)
	}
	if got := vfs.UniqueFriendlyName("Volumes", "nvme0p9", used); got != "nvme0p9" {
		t.Errorf("Volumes collision = %q, want nvme0p9", got)
	}
}

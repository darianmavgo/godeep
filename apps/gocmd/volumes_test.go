package gocmd

import (
	"slices"
	"testing"
)

func TestVolumeArgs(t *testing.T) {
	mounted := func(vol string) bool { return vol == "GODEEPDATA" || vol == "ram" }
	in := []string{
		"-C", "GODEEPDATA:/src/hello",
		"/Volumes/GODEEPDATA/hellotest",
		"build", "-o=ram:/bin/hello", "-o", "GODEEPDATA:/bin/",
		"-ldflags=-X main.v=a:b", "nvme9:/x", "example.com/x", "./...", "GODEEPDATA:",
		"-trimpath", "a/b:c",
	}
	want := []string{
		"-C", "/mnt/GODEEPDATA/src/hello",
		"/mnt/GODEEPDATA/hellotest",
		"build", "-o=/mnt/ram/bin/hello", "-o", "/mnt/GODEEPDATA/bin/",
		"-ldflags=-X main.v=a:b", "nvme9:/x", "example.com/x", "./...", "/mnt/GODEEPDATA",
		"-trimpath", "a/b:c",
	}
	if got := volumeArgs(in, mounted); !slices.Equal(got, want) {
		t.Fatalf("volumeArgs:\n got %q\nwant %q", got, want)
	}
}

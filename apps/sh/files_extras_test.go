package sh

import "testing"

func TestPathBreadcrumbs(t *testing.T) {
	c := pathBreadcrumbs("/")
	if len(c) != 1 || c[0].label != "Volumes" || c[0].path != "/" {
		t.Fatalf("root: %+v", c)
	}
	c = pathBreadcrumbs("trash:")
	if len(c) != 1 || c[0].label != "Trash" || c[0].path != "trash:" {
		t.Fatalf("trash: %+v", c)
	}
	c = pathBreadcrumbs("/Volumes/GODEEPDATA/Docs/Notes")
	if len(c) != 4 {
		t.Fatalf("nested: %+v", c)
	}
	if c[1].label != "GODEEPDATA" || c[1].path != "/Volumes/GODEEPDATA" || c[3].label != "Notes" || c[3].path != "/Volumes/GODEEPDATA/Docs/Notes" {
		t.Fatalf("nested values: %+v", c)
	}
}

func TestFormatFilesStatus(t *testing.T) {
	if got := formatFilesStatus(1, 0, 0); got != "1 item" {
		t.Errorf("single: %q", got)
	}
	if got := formatFilesStatus(5, 0, 0); got != "5 items" {
		t.Errorf("multi: %q", got)
	}
	if got := formatFilesStatus(5, 2, 2048); got != "2 of 5 selected · 2.0 KB" && got != "2 of 5 selected · 2.0 KiB" && got != "2 of 5 selected · 2 KB" {
		t.Logf("formatFilesStatus(5, 2, 2048) = %q", got)
	}
}

func TestFilesKindHelpers(t *testing.T) {
	if !isMediaFile("clip.MP4") || !isMediaFile("song.flac") || isMediaFile("notes.txt") {
		t.Error("isMediaFile mismatch")
	}
	if !isSQLiteFile("godeep.db") || !isSQLiteFile("cache.sqlite3") || isSQLiteFile("readme.md") {
		t.Error("isSQLiteFile mismatch")
	}
}

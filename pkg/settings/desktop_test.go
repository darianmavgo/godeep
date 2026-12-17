package settings

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"godeep/fs/memfs"
)

func TestNotifications(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if got, err := s.Notifications(ctx, 10); err != nil || len(got) != 0 {
		t.Fatalf("no database yet: %v %v", got, err)
	}
	if _, err := s.AddNotification(ctx, Notification{Title: " "}); err == nil {
		t.Error("a notice without a title went in")
	}
	var last int64
	for range 3 {
		id, err := s.AddNotification(ctx, Notification{App: "a", Title: "t", Body: "b", Action: "ls"})
		if err != nil || id <= last {
			t.Fatalf("id %d after %d: %v", id, last, err)
		}
		last = id
	}
	got, err := s.Notifications(ctx, 2)
	if err != nil || len(got) != 2 || got[0].ID != last || got[0].Read || got[0].Action != "ls" || got[0].Created.IsZero() {
		t.Fatalf("%+v %v", got, err)
	}
	if err := s.ReadNotifications(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearNotifications(ctx, last); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.Notifications(ctx, 10); len(got) != 2 || !got[0].Read {
		t.Fatalf("after clearing one: %+v", got)
	}
	if err := s.ClearNotifications(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.Notifications(ctx, 10); len(got) != 0 {
		t.Fatalf("after clearing all: %+v", got)
	}
}

func TestTrashRecord(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if _, err := s.AddTrash(ctx, Trashed{Path: "a"}); err == nil {
		t.Error("a record without a volume went in")
	}
	id, err := s.AddTrash(ctx, Trashed{Volume: "ram", Path: "d/a", Stored: ".Trash/1-a", Dir: true, Size: 7})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Trash(ctx)
	if err != nil || len(got) != 1 || got[0].ID != id || !got[0].Dir || got[0].Path != "d/a" || got[0].Size != 7 {
		t.Fatalf("%+v %v", got, err)
	}
	if err := s.ForgetTrash(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.Trash(ctx); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestScreenshots(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if _, err := s.Screenshot(ctx, 0); !errors.Is(err, ErrNoRow) {
		t.Fatalf("the newest of none: %v", err)
	}
	a, err := s.AddScreenshot(ctx, Screenshot{Name: "a", Width: 2, Height: 1, PNG: []byte("one")})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.AddScreenshot(ctx, Screenshot{Name: "b", PNG: []byte("two")})
	if err != nil {
		t.Fatal(err)
	}
	if l, err := s.Screenshots(ctx); err != nil || len(l) != 2 || l[0].ID != b || l[0].PNG != nil || l[1].Size != 3 {
		t.Fatalf("%+v %v", l, err)
	}
	if p, err := s.Screenshot(ctx, 0); err != nil || p.ID != b {
		t.Fatalf("newest: %+v %v", p, err)
	}
	if p, err := s.Screenshot(ctx, a); err != nil || !bytes.Equal(p.PNG, []byte("one")) || p.Width != 2 {
		t.Fatalf("%+v %v", p, err)
	}
	if err := s.DeleteScreenshot(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Screenshot(ctx, a); !errors.Is(err, ErrNoRow) {
		t.Fatalf("deleted: %v", err)
	}
}

func TestFileIndex(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	in := func(scan int64, paths ...string) {
		t.Helper()
		var fs []IndexedFile
		for _, p := range paths {
			fs = append(fs, IndexedFile{Volume: "v", Path: p})
		}
		if err := s.IndexFiles(ctx, scan, fs); err != nil {
			t.Fatal(err)
		}
	}
	find := func(q string) (out []string) {
		t.Helper()
		l, err := s.SearchFiles(ctx, q, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range l {
			out = append(out, f.Path)
		}
		return out
	}
	in(1, "deep/down/my notes.txt", "notes", "a/notes.txt", "100%_x", "other")
	if got := find("notes"); len(got) != 3 || got[0] != "notes" || got[1] != "a/notes.txt" {
		t.Errorf("notes: %q", got)
	}
	if got := find("TXT my"); len(got) != 1 {
		t.Errorf("two words, any case: %q", got)
	}
	if got := find("%_"); len(got) != 1 || got[0] != "100%_x" {
		t.Errorf("wildcards are literal: %q", got)
	}
	if got := find("  "); got != nil {
		t.Errorf("nothing asked: %q", got)
	}
	if n, err := s.IndexScan(ctx, "v"); err != nil || n != 1 {
		t.Fatalf("scan %d %v", n, err)
	}
	in(2, "notes")
	if err := s.IndexDone(ctx, "v", 2); err != nil {
		t.Fatal(err)
	}
	if got := find("notes"); len(got) != 1 {
		t.Errorf("files that went away: %q", got)
	}
}

func TestAudioShots(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if _, err := s.AudioShot(ctx, 0); !errors.Is(err, ErrNoRow) {
		t.Fatalf("the newest of none: %v", err)
	}
	if _, err := s.AddAudioShot(ctx, AudioShot{Name: "empty"}); err == nil {
		t.Fatal("no recording was accepted")
	}
	a, err := s.AddAudioShot(ctx, AudioShot{Name: "a", Length: 1500 * time.Millisecond, Rate: 48000, PeakDB: -3.5, RMSDB: -20, WAV: []byte("one")})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.AddAudioShot(ctx, AudioShot{Name: "b", WAV: []byte("four")})
	if err != nil {
		t.Fatal(err)
	}
	if l, err := s.AudioShots(ctx); err != nil || len(l) != 2 || l[0].ID != b || l[0].WAV != nil || l[0].Size != 4 {
		t.Fatalf("%+v %v", l, err)
	}
	if p, err := s.AudioShot(ctx, 0); err != nil || p.ID != b {
		t.Fatalf("newest: %+v %v", p, err)
	}
	if p, err := s.AudioShot(ctx, a); err != nil || string(p.WAV) != "one" || p.Length != 1500*time.Millisecond || p.Rate != 48000 || p.PeakDB != -3.5 || p.RMSDB != -20 {
		t.Fatalf("%+v %v", p, err)
	}
	if err := s.DeleteAudioShot(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AudioShot(ctx, a); !errors.Is(err, ErrNoRow) {
		t.Fatalf("deleted: %v", err)
	}
}

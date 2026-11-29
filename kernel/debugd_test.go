package kernel

import (
	"context"
	"io"
	"io/fs"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/kernel/klog"
	"godeep/kernel/vfs"
)

func TestDebugRecorderRotation(t *testing.T) {
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ram := memfs.New("GODEEPDATA")
	ns.Mount("GODEEPDATA", ram)

	log := klog.New(io.Discard, 0)
	log.Printf("boot message 1")

	cfg := DebugConfig{
		Enabled:       true,
		Label:         "GODEEPDATA",
		MaxBoots:      2,
		MaxTextBytes:  64,
		MaxPhotos:     3,
		MaxVideoBytes: 32,
	}

	// Create 3 boot dirs and verify MaxBoots=2 prunes boot-0001.
	for i := 0; i < 3; i++ {
		d := newDebugRecorder(cfg, nil, ns, log, nil)
		w := d.openWritable(ctx)
		if w == nil {
			t.Fatal("expected writable GODEEPDATA")
		}
		d.syncLogs(w)
		d.savePhoto(w, []byte("fake-jpeg-1"))
		d.savePhoto(w, []byte("fake-jpeg-2"))
		d.savePhoto(w, []byte("fake-jpeg-3"))
		d.savePhoto(w, []byte("fake-jpeg-4")) // wraps to 0000.jpg
		d.appendVideo(w, []byte("01234567890123456789"))
		d.appendVideo(w, []byte("01234567890123456789")) // rotates to video-1.mjpeg
		d.captureStacks(w)
	}

	ents, err := fs.ReadDir(ram, "debug")
	if err != nil {
		t.Fatalf("readdir debug: %v", err)
	}
	if len(ents) != 2 {
		t.Fatalf("got %d boot dirs, want 2 (MaxBoots)", len(ents))
	}
	photos, err := fs.ReadDir(ram, "debug/boot-0003/photos")
	if err != nil {
		t.Fatalf("readdir photos: %v", err)
	}
	if len(photos) != 3 {
		t.Fatalf("got %d photos, want 3 (MaxPhotos ring)", len(photos))
	}
	if _, err := fs.Stat(ram, "debug/boot-0003/video-1.mjpeg"); err != nil {
		t.Fatalf("expected rotated video-1.mjpeg: %v", err)
	}
	if _, err := fs.Stat(ram, "debug/boot-0003/stacks.log"); err != nil {
		t.Fatalf("expected stacks.log: %v", err)
	}

	// Verify step() runs cleanly without panicking.
	d := newDebugRecorder(cfg, nil, ns, log, nil)
	d.step(ctx, time.Now())
}

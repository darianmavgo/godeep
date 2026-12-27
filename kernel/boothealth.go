package kernel

import (
	"context"
	"io"
	"strings"
	"time"

	"godeep/kernel/klog"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/goboot/boothealth"
)

const bootHealthyDelay = 15 * time.Second

func startBootHealth(ctx context.Context, tab *proc.Table, fs *vfs.NS, label string, log *klog.Log) {
	tab.Spawn(ctx, 0, proc.Spec{
		Name: "boothealthd",
		Main: func(ctx context.Context, _ *proc.Proc) error {
			confirmBootHealth(ctx, fs, label, log, Commit, bootHealthyDelay)
			return nil
		},
	})
}

func confirmBootHealth(ctx context.Context, fs *vfs.NS, label string, log *klog.Log, commit string, delay time.Duration) {
	if fs == nil || label == "" {
		return
	}
	if delay > 0 {
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}

	vol, err := fs.Open(ctx, label)
	if err != nil || vol.Type() == "memfs" {
		return
	}
	w, ok := vol.(vfs.Writable)
	if !ok || !vfs.IsWritable(vol) {
		return
	}

	var prev boothealth.Record
	hasHealthFile := false
	if f, err := vol.Open(boothealth.RelPath); err == nil {
		b, _ := io.ReadAll(io.LimitReader(f, 8192))
		f.Close()
		prev = boothealth.Parse(b)
		hasHealthFile = true
	}

	latestExists := false
	if f, err := vol.Open("godeep/latest/Image.gz"); err == nil {
		f.Close()
		latestExists = true
	}
	if !hasHealthFile && !latestExists {
		return
	}

	if prev.State == boothealth.StateReverted ||
		(prev.State == boothealth.StateBooting && prev.RevertedTo != "" && strings.EqualFold(prev.Target, prev.RevertedTo)) {
		if log != nil {
			log.Printf("boothealth: running after crash revert (%s -> %s: %s)", prev.RevertedFrom, prev.RevertedTo, prev.Reason)
		}
	}

	next := boothealth.MarkHealthy(prev, commit)
	_ = w.Mkdir("godeep")
	if err := w.WriteFile(boothealth.RelPath, boothealth.Format(next)); err != nil {
		if log != nil {
			log.Printf("boothealth: write %s failed: %v", boothealth.RelPath, err)
		}
		return
	}
	if log != nil {
		log.Printf("boothealth: boot confirmed healthy (commit %s, target %s)", commit, next.Target)
	}

	// Record latest/commit and snapshot latest/Image.gz -> lastgood/Image.gz once
	// per newly confirmed commit (only when we booted latest, never overwriting
	// lastgood with a fallback boot).
	latestTarget := boothealth.TargetID(label, "godeep/latest/Image.gz")
	bootedLatest := next.Target == "" || strings.EqualFold(next.Target, latestTarget)
	if !bootedLatest || !latestExists || commit == "" || commit == "dev" {
		return
	}
	_ = w.Mkdir("godeep/latest")
	_ = w.WriteFile(boothealth.LatestCommit, []byte(commit+"\n"))
	if f, err := vol.Open(boothealth.LastGoodCommit); err == nil {
		b, _ := io.ReadAll(io.LimitReader(f, 128))
		f.Close()
		if strings.TrimSpace(string(b)) == commit {
			return
		}
	}
	lf, err := vol.Open("godeep/latest/Image.gz")
	if err != nil {
		return
	}
	imgBytes, rerr := io.ReadAll(lf)
	lf.Close()
	if rerr != nil || len(imgBytes) == 0 {
		return
	}
	_ = w.Mkdir("godeep")
	_ = w.Mkdir("godeep/lastgood")
	if err := w.WriteFile(boothealth.LastGoodImage, imgBytes); err != nil {
		if log != nil {
			log.Printf("boothealth: snapshot %s failed: %v", boothealth.LastGoodImage, err)
		}
		return
	}
	_ = w.WriteFile(boothealth.LastGoodCommit, []byte(commit+"\n"))
	if log != nil {
		log.Printf("boothealth: saved known-good snapshot %s:/%s (commit %s, %d KB)",
			label, boothealth.LastGoodImage, commit, len(imgBytes)/1024)
	}
}

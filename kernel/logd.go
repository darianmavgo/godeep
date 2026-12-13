package kernel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"time"

	"godeep/kernel/block"
	"godeep/kernel/dev"
	"godeep/kernel/klog"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

// logd saves the kernel log to a FAT32 partition with a given label (the
// Mac's GODEEPDATA), so a boot can be read afterwards from macOS instead of
// photographed: godeep/log.txt is this boot (rewritten every LogEvery while
// it grows, and on halt), godeep/log.prev.txt the one before.
const (
	LogEvery = 5 * time.Second
	logDir   = "godeep"
	logFile  = "godeep/log.txt"
	logPrev  = "godeep/log.prev.txt"
	logCrash = "godeep/crash.txt" // the last output of a boot that didn't halt cleanly
	// consoleFile is everything the console printed this boot, as plain
	// UTF-8 (klog.Tape, up to klog.TapeSize): the boot screen hides it
	// from the screen, so this is where it is read. consolePrev: the boot before.
	consoleFile = "godeep/console.txt"
	consolePrev = "godeep/console.prev.txt"
	// logFind is how often logd looks for the disk until it has found it,
	// so the boot's log and godeep.db reach it as soon as the disk is ready.
	logFind    = 100 * time.Millisecond
	logTimeout = 3 * time.Second
)

type logSaver struct {
	label string
	mgr   *dev.Manager
	fs    *vfs.NS
	log   *klog.Log
	tape  *klog.Tape // the console's text, saved as consoleFile (nil: none)
	crash []byte     // written once as logCrash (nil: none)

	mu      sync.Mutex
	vol     string // the partition found ("nvme0p2")
	rotated bool
	saved   int   // log bytes (ever) at the last write
	taped   int64 // tape bytes (ever) at the last write
}

func startLogd(ctx context.Context, tab *proc.Table, s *logSaver) {
	tab.Spawn(ctx, 0, proc.Spec{Name: "logd", Main: func(ctx context.Context, p *proc.Proc) error {
		// Every logFind until the disk is there and the first save made
		// it (the boot's log so far, at once), then every LogEvery.
		every := logFind
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			hadData := false
			if v, err := s.fs.Open(ctx, s.label); err == nil && v.Type() != "memfs" {
				hadData = true
			}
			if mountLabeled(ctx, s.mgr, s.fs, s.label, s.log) && !hadData {
				mountDocumentsAndSeed(ctx, s.fs, s.label, s.log)
			}
			mountLabeled(ctx, s.mgr, s.fs, "BOOTGODEEP1", s.log)
			if s.save(ctx) == nil && every != LogEvery {
				every = LogEvery
				t.Reset(every)
			}
			select {
			case <-ctx.Done():
				return nil
			case <-t.C:
			}
		}
	}})
}

// mountLabeled finds a FAT32 partition with the given volume label (writable or
// read-only) and mounts it into fs under label if a real disk volume isn't
// already mounted there.
func mountLabeled(ctx context.Context, mgr *dev.Manager, fs *vfs.NS, label string, log *klog.Log) bool {
	if label == "" || mgr == nil || fs == nil {
		return false
	}
	if v, err := fs.Open(ctx, label); err == nil && v.Type() != "memfs" {
		return true
	}
	for name, d := range vfs.Disks(mgr) {
		parts, _, err := block.Partitions(ctx, d)
		if err != nil {
			continue
		}
		for _, p := range parts {
			if block.FAT32Label(ctx, p) == label {
				volName := fmt.Sprintf("%sp%d", name, p.Index)
				v, err := fs.Open(ctx, volName)
				if err != nil {
					continue
				}
				fs.Mount(label, v)
				if log != nil {
					log.Printf("vfs: mounted %s on %s:/", volName, label)
				}
				return true
			}
		}
	}
	return false
}

// mountDocumentsAndSeed exposes <dataLabel>:/Documents as the top-level
// /Documents volume and seeds default environment variables and standard paths in
// <dataLabel>:godeep/godeep.db once writable storage is present.
func mountDocumentsAndSeed(ctx context.Context, fs *vfs.NS, dataLabel string, log *klog.Log) {
	if fs == nil || dataLabel == "" {
		return
	}
	vol, err := fs.Open(ctx, dataLabel)
	if err != nil {
		return
	}
	if w, ok := vol.(vfs.Writable); ok && vfs.IsWritable(vol) {
		_ = w.Mkdir("Documents")
	}
	fs.Mount("Documents", vfs.SubVolume(vol, "Documents", "Documents"))
	if w, ok := vol.(vfs.Writable); ok && vfs.IsWritable(vol) {
		_ = w
		st := settings.Open(vol)
		if err := st.SeedDefaults(ctx); err != nil {
			if log != nil {
				log.Printf("settings: seed defaults: %v", err)
			}
			return
		}
		if runtime.GOOS == "godeep" {
			if m, err := st.Env(ctx); err == nil {
				for k, v := range m {
					_ = os.Setenv(k, v)
				}
			}
		}
	}
}

// find returns the volume to write to: a writable FAT32 partition labelled
// s.label ("" if there's none yet).
func (s *logSaver) find(ctx context.Context) string {
	for name, d := range vfs.Disks(s.mgr) {
		parts, _, err := block.Partitions(ctx, d)
		if err != nil {
			continue
		}
		for _, p := range parts {
			if block.Writable(p) && block.FAT32Label(ctx, p) == s.label {
				return fmt.Sprintf("%sp%d", name, p.Index)
			}
		}
	}
	return ""
}

// save writes the log if it changed. Errors are reported once in the log
// itself, which then makes the next save retry.
func (s *logSaver) save(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.log.Bytes()
	total := len(b) + s.log.Dropped() // grows even once the ring is full
	if total == s.saved && s.vol != "" && (s.tape == nil || s.tape.Total() == s.taped) {
		return nil
	}
	if s.vol == "" {
		if s.vol = s.find(ctx); s.vol == "" {
			return errors.New("no writable partition labelled " + s.label)
		}
		s.log.Printf("logd: saving the kernel log to %s:/%s", s.vol, logFile)
		b = s.log.Bytes()
		total = len(b) + s.log.Dropped()
	}
	v, err := s.fs.Open(ctx, s.vol)
	if err != nil {
		s.vol = ""
		return err
	}
	w, ok := v.(vfs.Writable)
	if !ok || !vfs.IsWritable(v) {
		s.vol = ""
		return fmt.Errorf("%s is not writable", s.vol)
	}
	if !s.rotated {
		w.Mkdir(logDir) // exists after the first boot
		w.Remove(logPrev)
		w.Rename(logFile, logPrev)
		if s.tape != nil {
			w.Remove(consolePrev)
			w.Rename(consoleFile, consolePrev)
		}
		s.rotated = true
	}
	if s.crash != nil {
		if err := w.WriteFile(logCrash, s.crash); err == nil {
			s.log.Printf("logd: the crashed boot's output saved as %s:/%s", s.vol, logCrash)
			s.crash = nil
		}
	}
	if err := w.WriteFile(logFile, b); err != nil {
		s.vol = "" // look again next time (the disk may have gone)
		return err
	}
	s.saved = total
	if s.tape != nil {
		if n := s.tape.Total(); n != s.taped {
			if err := w.WriteFile(consoleFile, s.tape.Bytes()); err != nil {
				s.vol = ""
				return err
			}
			s.taped = n
		}
	}
	return nil
}

// flush is the last save before a shutdown stops the disk's driver.
func (s *logSaver) flush() {
	ctx, cancel := context.WithTimeout(context.Background(), logTimeout)
	defer cancel()
	if err := s.save(ctx); err != nil && s.vol != "" {
		s.log.Printf("logd: last save failed: %v", err)
	}
}

package kernel

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/input"
	"godeep/kernel/klog"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/goboot/netslot"
	"godeep/pkg/settings"
)

// SelfRestart is a fault of the start that only a restart clears, which the
// kernel then does by itself, once: on the Mac, the panel's firmware that
// crashed before godeep could talk to it (board/applem1).
type SelfRestart struct {
	// Off says why it isn't wanted ("": it is).
	Off string
	// Fault waits until it is known how the start went: why is the fault
	// that a restart clears, "" after a good start. An error is anything
	// else, for which nothing is done.
	Fault func(ctx context.Context, get func(ctx context.Context, name string) (any, error)) (why string, err error)
	// Code is the running kernel's code, and CodeAt where it is in the
	// Image: how a file is known to hold this same build.
	Code   []byte
	CodeAt int64
}

const (
	// selfRestartWithin: later, whoever uses the machine has seen how it
	// started, and may be at work.
	selfRestartWithin = 25 * time.Second
	selfRestartKey    = "last"
	selfRestartOff    = "godeep.noselfrestart"
)

// selfRestartNote is kept from before a restart until a good start.
type selfRestartNote struct {
	Why    string
	Commit string
	Time   string `json:",omitempty"`
}

// How the restart comes back to the running build.
type wayBack int

const (
	wayNone      wayBack = iota // it wouldn't, or that can't be told
	wayInstalled                // the active boot slot holds it
	wayTry                      // only the image to try once does: it is asked for again
)

// startFacts is all that the decision depends on.
type startFacts struct {
	off      string // why it is turned off
	why      string // the fault, "" after a good start
	err      error  // the start went wrong in another way
	noted    bool   // the start before was already given up for this
	noteErr  error  // the notes can't be read
	used     string // what someone did meanwhile
	age      time.Duration
	back     wayBack
	readonly bool
}

// decide says whether to restart, whether the note is to go, and what to log.
func (f startFacts) decide() (restart, clear bool, say string) {
	switch {
	case f.err != nil:
		return false, false, ""
	case f.why == "":
		return false, f.noted && f.noteErr == nil, ""
	case f.off != "":
		return false, false, "not restarting by itself: " + f.off
	case f.noteErr != nil:
		return false, false, fmt.Sprintf("not restarting by itself: the note about it can't be kept: %v", f.noteErr)
	case f.noted:
		return false, false, "not restarting by itself again: this start is already the second try"
	case f.readonly:
		return false, false, "not restarting by itself: GODEEPDATA can't be written"
	case f.used != "":
		return false, false, "not restarting by itself: " + f.used
	case f.age > selfRestartWithin:
		return false, false, fmt.Sprintf("not restarting by itself: the start was %v ago", f.age.Round(time.Second))
	case f.back == wayNone:
		return false, false, "not restarting by itself: that would start another build"
	}
	return true, false, ""
}

type selfRestarter struct {
	SelfRestart
	fs      *vfs.NS
	label   string
	log     *klog.Log
	tab     *proc.Table
	mgr     *dev.Manager
	boot    time.Time
	clock   func() time.Time
	restart func(ctx context.Context) // doesn't return if it works

	touched atomic.Pointer[string]
}

// HandleInput notes that someone uses the machine (startInput).
func (r *selfRestarter) HandleInput(e input.Event) {
	what := ""
	switch {
	case e.Kind == input.KeyDown:
		what = "someone pressed a key"
	case e.Kind == input.Button && e.Down:
		what = "someone clicked"
	default:
		return
	}
	r.touched.CompareAndSwap(nil, &what)
}

// look notes a remote shell or command.
func (r *selfRestarter) look() {
	if r.tab == nil {
		return
	}
	names := map[int]string{}
	procs := r.tab.List()
	for _, p := range procs {
		names[p.PID] = p.Name
	}
	for _, p := range procs {
		if p.Name == "gooutside-sh" || p.Name == "sh" && strings.HasPrefix(names[p.PPID], "sshd") {
			what := "someone is connected"
			r.touched.CompareAndSwap(nil, &what)
			return
		}
	}
}

func (r *selfRestarter) used() string {
	r.look()
	if s := r.touched.Load(); s != nil {
		return *s
	}
	return ""
}

func (r *selfRestarter) run(ctx context.Context) error {
	var f startFacts
	f.off = r.Off
	f.why, f.err = r.Fault(ctx, r.mgr.Get)
	if ctx.Err() != nil || f.err != nil {
		return nil
	}
	vol := r.disk(ctx)
	if ctx.Err() != nil {
		return nil
	}
	if vol == nil {
		if f.why != "" {
			r.log.Printf("restart: %s; not restarting by itself: no disk to keep the note about it", f.why)
		}
		return nil
	}
	notes := settings.ForPackage[selfRestartNote](settings.Open(vol), "godeep/kernel")
	var note selfRestartNote
	note, f.noted, f.noteErr = notes.Get(ctx, selfRestartKey)
	if f.noted {
		r.log.Printf("restart: the restart before this start was godeep's own, not a crash: %s (%s, %s)", note.Why, note.Commit, note.Time)
	}
	w, ok := vol.(vfs.Writable)
	f.readonly = !ok || !vfs.IsWritable(vol)
	f.used, f.age = r.used(), time.Since(r.boot)
	f.back = wayInstalled
	if ok, _, _ := f.decide(); ok { // the only slow question comes last
		f.back = r.wayBack(ctx)
		f.used, f.age = r.used(), time.Since(r.boot)
	}
	restart, clear, say := f.decide()
	if clear {
		if err := notes.Delete(ctx, selfRestartKey); err != nil {
			r.log.Printf("restart: the note about the last one stays: %v", err)
		}
	}
	if say != "" {
		r.log.Printf("restart: %s; %s", f.why, say)
	}
	if !restart {
		return nil
	}
	note = selfRestartNote{Why: f.why, Commit: Commit}
	if r.clock != nil {
		note.Time = r.clock().UTC().Format(time.RFC3339)
	}
	if err := r.keep(ctx, notes, note); err != nil {
		r.log.Printf("restart: %s; not restarting by itself: the note about it can't be kept: %v", f.why, err)
		return nil
	}
	giveUp := func(why any) {
		r.log.Printf("restart: %s; not restarting by itself: %v", f.why, why)
		if err := notes.Delete(ctx, selfRestartKey); err != nil {
			r.log.Printf("restart: the note about it stays: %v", err)
		}
	}
	if f.back == wayTry {
		if err := w.WriteFile(netslot.TryOnceRel, netslot.FormatTryOnce(netslot.TryOnce{})); err != nil {
			giveUp(fmt.Errorf("this build can't be asked for again: %w", err))
			return nil
		}
	}
	if u := r.used(); u != "" {
		if f.back == wayTry {
			_ = w.Remove(netslot.TryOnceRel)
		}
		giveUp(u)
		return nil
	}
	r.log.Printf("restart: godeep restarts the machine by itself now, once, because of this: %s. This is not a crash of godeep. %s turns it off", f.why, selfRestartOff)
	r.restart(ctx)
	return nil
}

// disk waits for the real GODEEPDATA; nil if it doesn't come in time.
func (r *selfRestarter) disk(ctx context.Context) vfs.Volume {
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for time.Since(r.boot) < selfRestartWithin {
		if v, err := r.fs.Open(ctx, r.label); err == nil && v.Type() != "memfs" {
			return v
		}
		r.look()
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
	return nil
}

// keep writes the note and reads it back.
func (r *selfRestarter) keep(ctx context.Context, notes settings.Table[selfRestartNote], note selfRestartNote) error {
	if err := notes.Put(ctx, selfRestartKey, note); err != nil {
		return err
	}
	got, ok, err := notes.Get(ctx, selfRestartKey)
	if err == nil && (!ok || got != note) {
		err = errors.New("it reads back differently")
	}
	return err
}

// wayBack finds out what GoBoot would start next (cmd/goboot boot.go).
func (r *selfRestarter) wayBack(ctx context.Context) wayBack {
	open := func(label string) vfs.Volume {
		v, err := r.fs.Open(ctx, label)
		if err != nil {
			return nil
		}
		return v
	}
	data := open(r.label)
	if data == nil {
		return wayNone
	}
	for _, v := range []vfs.Volume{data, open(netslot.Label1)} {
		if v != nil {
			if f, err := v.Open(netslot.TryOnceRel); err == nil {
				f.Close()
				return wayNone // another build is to be tried next
			}
		}
	}
	if first := open(netslot.Label1); first != nil {
		if f, err := first.Open(netslot.ActiveRel); err == nil {
			b, _ := io.ReadAll(io.LimitReader(f, 64))
			f.Close()
			if slot, ok := netslot.ParseActive(b); ok && r.holds(open(netslot.Label(slot)), netslot.ImageRel) {
				return wayInstalled
			}
		}
	}
	if r.holds(data, netslot.TryImageRel) {
		return wayTry
	}
	return wayNone
}

// holds reports whether the packed Image at name on v is the running build.
func (r *selfRestarter) holds(v vfs.Volume, name string) bool {
	if v == nil {
		return false
	}
	f, err := v.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	return sameBuild(f, r.Code, r.CodeAt, Commit)
}

// sameBuild reports whether the gzipped Image has code at the offset at, and
// commit somewhere behind it: builds can differ in their data only.
func sameBuild(packed io.Reader, code []byte, at int64, commit string) bool {
	if len(code) == 0 || commit == "" {
		return false
	}
	z, err := gzip.NewReader(bufio.NewReaderSize(packed, 1<<20))
	if err != nil {
		return false
	}
	defer z.Close()
	if _, err := io.CopyN(io.Discard, z, at); err != nil {
		return false
	}
	buf := make([]byte, 1<<20)
	for len(code) > 0 {
		b := buf[:min(len(buf), len(code))]
		if _, err := io.ReadFull(z, b); err != nil || !bytes.Equal(b, code[:len(b)]) {
			return false
		}
		code = code[len(b):]
	}
	found, keep := false, 0
	for { // to the end, where gzip has its checksum
		n, err := z.Read(buf[keep:])
		found = found || bytes.Contains(buf[:keep+n], []byte(commit))
		if err == io.EOF {
			return found
		}
		if err != nil {
			return false
		}
		tail := min(keep+n, len(commit)-1)
		copy(buf, slices.Clone(buf[keep+n-tail:keep+n]))
		keep = tail
	}
}

func startSelfRestart(ctx context.Context, r *selfRestarter) {
	startInputAs(ctx, r.tab, r.mgr, r, "restart-input")
	r.tab.Spawn(ctx, 0, proc.Spec{Name: "restartd", Main: func(ctx context.Context, _ *proc.Proc) error { return r.run(ctx) }})
}

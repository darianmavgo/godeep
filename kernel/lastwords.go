package kernel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"godeep/kernel/lastwords"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
)

// startLastWords waits for a fatal runtime error, writes it to logCrash on
// the log's disk and resets the machine. If it can't, the board's watchdog
// resets it all the same.
func startLastWords(ctx context.Context, tab *proc.Table, s *logSaver, reset func()) {
	tab.Spawn(ctx, 0, proc.Spec{Name: "lastwords", Main: func(ctx context.Context, p *proc.Proc) error {
		// Without a disk the error is better shown on the screen.
		var w vfs.Writable
		for w == nil {
			var err error
			if w, err = s.disk(ctx); err != nil {
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(time.Second):
				}
			}
		}
		text, err := lastwords.Wait(ctx)
		if err != nil {
			return nil
		}
		if err := w.WriteFile(logCrash, s.lastWords(text)); err != nil {
			return err // the watchdog is running out
		}
		reset()
		return nil
	}})
}

// disk returns the volume the log goes to.
func (s *logSaver) disk(ctx context.Context) (vfs.Writable, error) {
	v, err := s.fs.Open(ctx, s.label)
	if err != nil {
		return nil, err
	}
	w, ok := v.(vfs.Writable)
	if !ok || !vfs.IsWritable(v) || v.Type() == "memfs" {
		return nil, errors.New(s.label + " can't be written")
	}
	return w, nil
}

// lastWords is the crash file: when, the error with the stacks, and the end
// of the log, of which the last seconds may not have been saved.
func (s *logSaver) lastWords(text []byte) []byte {
	const tail = 8 << 10
	var b bytes.Buffer
	when := ""
	if s.clock != nil {
		when = " at " + s.clock().Format(time.RFC3339)
	}
	fmt.Fprintf(&b, "godeep %s died of a fatal error%s\n\n%s\n\nThe end of the log:\n", Commit, when, bytes.TrimSpace(text))
	log := s.log.Bytes()
	if len(log) > tail {
		log = log[len(log)-tail:]
		if i := bytes.IndexByte(log, '\n'); i >= 0 {
			log = log[i+1:]
		}
	}
	b.Write(log)
	return b.Bytes()
}

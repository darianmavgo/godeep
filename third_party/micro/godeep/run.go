package micro

// godeep: micro as a library. godeep compiles every program into one image
// and runs it in a goroutine of the shell's process, so micro's main
// becomes Run: its terminal, output and goroutine starter are handed in,
// and quitting ends Run instead of the process.

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"

	"github.com/micro-editor/micro/v2/internal/action"
	"github.com/micro-editor/micro/v2/internal/buffer"
	"github.com/micro-editor/micro/v2/internal/config"
	"github.com/micro-editor/micro/v2/internal/screen"
	"github.com/micro-editor/micro/v2/internal/util"
	"github.com/micro-editor/tcell/v2"
)

// Options describe one run of micro.
type Options struct {
	Args     []string               // micro's command line: flags and files
	TTY      tcell.TTY              // the terminal
	Out      io.Writer              // messages printed outside the editor (-version, errors)
	ReadLine func() (string, error) // a line typed while the editor is not on screen
	Go       func(func())           // starts a goroutine (godeep: the caller's Proc)
}

var (
	stdout  io.Writer = io.Discard
	stopped chan struct{}
	runMu   sync.Mutex
)

type stopSignal struct{}

func (stopSignal) String() string { return "stop" }
func (stopSignal) Signal()        {}

// ErrBusy is returned while another run of micro is open: micro keeps its
// editor state in package variables, so there is one at a time.
var ErrBusy = errors.New("micro is already running (one at a time)")

// Run runs micro until the user quits or ctx ends.
func Run(ctx context.Context, o Options) error {
	if !runMu.TryLock() {
		return ErrBusy
	}
	defer runMu.Unlock()
	if o.TTY == nil || o.Go == nil {
		return errors.New("micro: no terminal")
	}
	stdout = o.Out
	if stdout == nil {
		stdout = io.Discard
	}
	screen.TTY = o.TTY
	screen.TermOut = stdout
	screen.TermReadLine = o.ReadLine
	if screen.TermReadLine == nil {
		screen.TermReadLine = func() (string, error) { return "", io.EOF }
	}
	stopped = make(chan struct{})
	cleanupOnce = new(sync.Once)
	util.Sigterm = make(chan os.Signal, 1)
	sighup = nil
	screen.Screen = nil
	screen.ResetForRun()
	config.ResetForRun()
	action.ResetForRun()
	buffer.OpenBuffers = nil
	newLua()

	done := make(chan struct{})
	o.Go(func() {
		defer close(done)
		main(o.Args)
	})
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		select {
		case util.Sigterm <- stopSignal{}:
		default:
		}
		<-done
		return ctx.Err()
	}
}

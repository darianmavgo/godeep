package sh

import (
	"context"
	"errors"
	"io"

	"godeep/kernel/proc"
)

func init() {
	builtins["clear"] = builtin{"clear [-x]: clear the screen and its scrollback (-x: keep the scrollback); ^L at the prompt too", clearCmd}
}

// clearCmd writes what xterm's `clear` does: cursor home, erase the
// screen, and (unless -x) the scrollback (ESC [ 3 J). Every terminal
// godeep draws (kernel/vt windows, the framebuffer console, ssh clients)
// understands it.
func clearCmd(_ context.Context, env Env, _ *proc.Proc, args []string) error {
	seq := "\x1b[H\x1b[2J\x1b[3J"
	switch {
	case len(args) == 1 && args[0] == "-x":
		seq = "\x1b[H\x1b[2J"
	case len(args) > 0:
		return errors.New("usage: clear [-x]")
	}
	_, err := io.WriteString(env.out(), seq)
	return err
}

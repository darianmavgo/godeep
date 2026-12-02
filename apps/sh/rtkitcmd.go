package sh

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"godeep/kernel/proc"
)

func init() {
	builtins["rtkit"] = builtin{"rtkit [-o VOLUME:PATH] [DEV]: the RTKit mailbox messages in the kernel log (boot with godeep.rtkittrace), all coprocessors or DEV's; -o saves them, for tools/linuxref rtkitdiff against Linux's", rtkitCmd}
}

// rtkitCmd prints the mailbox trace lines ("DEV: mbox +12ms > ep 0x00 ...")
// the RTKit drivers log under godeep.rtkittrace (asc.Mailbox.SetTrace).
// They come from the kernel log, so a driver that failed still has them.
func rtkitCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	out := ""
	if len(args) >= 2 && args[0] == "-o" {
		out, args = args[1], args[2:]
	}
	if len(args) > 1 {
		return errors.New("usage: rtkit [-o VOLUME:PATH] [DEV]")
	}
	if env.Log == nil {
		return errors.New("no kernel log")
	}
	want := ": mbox "
	if len(args) == 1 {
		want = args[0] + want
	}
	var lines []string
	for _, l := range strings.Split(string(env.Log.Bytes()), "\n") {
		if strings.Contains(l, want) {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return errors.New("no mailbox trace in the kernel log: boot with godeep.rtkittrace (make native BOOTARGS=godeep.rtkittrace)")
	}
	text := strings.Join(lines, "\n") + "\n"
	if out == "" {
		_, err := fmt.Fprint(env.out(), text)
		return err
	}
	w, err := openOut(ctx, env, out, false)
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(text)); err != nil {
		w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	fmt.Fprintf(env.out(), "%d messages in %s\n", len(lines), out)
	return nil
}

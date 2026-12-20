package sh

import (
	"context"
	"strings"
	"testing"

	"godeep/kernel/proc"
	"godeep/kernel/tty"
)

func TestSlashQuitBuiltins(t *testing.T) {
	for _, cmd := range []string{"/quit", "quit", "/exit"} {
		t.Run(cmd, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			halted := false
			env := Env{
				Table: proc.NewTable(),
				Halt: func() {
					halted = true
					cancel()
				},
			}
			p := env.Table.Spawn(ctx, 0, proc.Spec{
				Name: "sh",
				Args: []string{"-c", cmd},
				Main: Main(env),
			})
			_ = p.Wait(context.Background())
			if !halted {
				t.Fatalf("%q did not trigger Halt", cmd)
			}
		})
	}
}

func TestSlashQuitRespectsNoPower(t *testing.T) {
	ctx := context.Background()
	var out syncBuf
	halted := false
	env := Env{
		Table:   proc.NewTable(),
		Out:     &out,
		NoPower: true,
		Halt:    func() { halted = true },
	}
	p := env.Table.Spawn(ctx, 0, proc.Spec{
		Name: "sh",
		Args: []string{"-c", "/quit"},
		Main: Main(env),
	})
	if err := p.Wait(ctx); err == nil {
		t.Fatal("expected /quit with NoPower to fail")
	}
	if halted {
		t.Fatal("/quit triggered Halt despite NoPower")
	}
}

func TestDoubleCtrlCShutsDown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	in := make(chan byte, 16)
	var out syncBuf
	tt := tty.New(in, &out, true)
	defer close(in)

	halted := false
	env := Env{
		Table: proc.NewTable(),
		TTY:   tt,
		Halt: func() {
			halted = true
			cancel()
		},
	}

	p := env.Table.Spawn(ctx, 0, proc.Spec{
		Name:   "sh",
		Stdout: tt,
		Main:   Main(env),
	})

	in <- tty.CtrlC
	in <- tty.CtrlC
	_ = p.Wait(context.Background())

	if !halted {
		t.Fatalf("double ^C did not trigger Halt; output:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "/quit") {
		t.Fatalf("expected /quit hint in output:\n%s", out.String())
	}
}

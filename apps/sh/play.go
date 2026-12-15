package sh

import (
	"context"
	"errors"
	"fmt"
	"time"

	"godeep/drivers/apple/macaudio"
	"godeep/kernel/proc"
)

func init() {
	builtins["play"] = builtin{"play [FILE]: play Ode to Joy on the speakers, or a 48 kHz stereo WAV or MP3", playCmd}
}

// audioPlayer is the speaker card (drivers/apple/macaudio.Card).
type audioPlayer interface {
	Play(ctx context.Context, next func() (left, right float64, ok bool)) error
}

func playCmd(ctx context.Context, env Env, proc *proc.Proc, args []string) error {
	if len(args) > 1 {
		return errors.New("usage: play [FILE]")
	}
	if env.Dev == nil {
		return errors.New("no devices")
	}
	// Fail before decoding when this machine has no speaker card.
	gctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	svc, err := env.Dev.Get(gctx, macaudio.ServiceName)
	cancel()
	if err != nil {
		return fmt.Errorf("sound: %w", err)
	}
	if _, ok := svc.(audioPlayer); !ok {
		return fmt.Errorf("sound is a %T", svc)
	}

	// play shares the function-row player. A direct Play ignored mute and
	// volume, so those keys did nothing while this command had the speakers.
	what, dur, err := playTitle(ctx, env, args)
	if err != nil {
		return err
	}
	if dur > 0 {
		fmt.Fprintf(env.out(), "playing %s (%s)\n", what, dur.Round(time.Millisecond))
	} else {
		fmt.Fprintf(env.out(), "playing %s\n", what)
	}
	session.bind(proc, env)
	if len(args) == 0 {
		session.useOde()
	} else {
		session.load(args)
	}
	err = session.waitIdle(ctx)
	if ctx.Err() != nil {
		session.apply("stop")
		return ctx.Err()
	}
	return err
}

// playTitle checks that args is playable and returns what to print.
// The file is closed again; the player opens it for the speakers.
func playTitle(ctx context.Context, env Env, args []string) (what string, dur time.Duration, err error) {
	if len(args) == 0 {
		return "Ode to Joy", macaudio.OdeDuration(), nil
	}
	vol, rel, err := openPath(ctx, env, args[0])
	if err != nil {
		return "", 0, err
	}
	f, err := vol.Open(rel)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	st, err := macaudio.Open(f)
	if err != nil {
		return "", 0, fmt.Errorf("%s: %w", args[0], err)
	}
	return args[0], st.Duration(), nil
}

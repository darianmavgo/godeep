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

func playCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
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
	p, ok := svc.(audioPlayer)
	if !ok {
		return fmt.Errorf("sound is a %T", svc)
	}

	var (
		next func() (float64, float64, bool)
		what string
		dur  time.Duration
	)
	if len(args) == 0 {
		next = macaudio.OdeToJoy()
		what = "Ode to Joy"
		dur = macaudio.OdeDuration()
	} else {
		vol, rel, err := openPath(ctx, env, args[0])
		if err != nil {
			return err
		}
		f, err := vol.Open(rel)
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := macaudio.Open(f)
		if err != nil {
			return fmt.Errorf("%s: %w", args[0], err)
		}
		next = st.Next
		what = args[0]
		dur = st.Duration()
	}
	if dur > 0 {
		fmt.Fprintf(env.out(), "playing %s (%s)\n", what, dur.Round(time.Millisecond))
	} else {
		fmt.Fprintf(env.out(), "playing %s\n", what)
	}
	return p.Play(ctx, next)
}

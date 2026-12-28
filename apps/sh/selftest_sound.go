package sh

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"godeep/drivers/apple/macaudio"
	"godeep/kernel/proc"
	"github.com/darianmavgo/puremedia/speech"
)

// testSound plays through the Mac's speakers and listens with its
// microphones. Each thing played is kept as an audio shot ("selftest
// sound NAME.wav"): the numbers say that it was heard, the recording how it
// sounds. The level of what is played here doesn't follow the volume keys.
func testSound(ctx context.Context, env Env) error {
	if env.Table == nil || env.Dev == nil {
		return skipf("no process table or devices")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	_, _ = waitGodeepData(ctx, env, 10*time.Second)
	if !pollUntil(ctx, func() bool { _, ok := find[builtinMics](env); return ok && hasSpeakers(env) }) {
		return errors.New("no microphone or no speakers came up")
	}
	var notes []string
	child := env.Table.Spawn(ctx, 0, proc.Spec{Name: "soundTest", Main: func(ctx context.Context, p *proc.Proc) error {
		shot := func(name string, play func(context.Context) error) (heardSound, error) {
			h, err := hear(ctx, env, p.Go, play)
			notes = append(notes, h.keep(ctx, env, "sound "+name))
			if err != nil {
				err = fmt.Errorf("%s: %w", name, err)
			} else if h.err != nil {
				err = fmt.Errorf("%s: the microphone: %w", name, h.err)
			}
			return h, err
		}
		room, err := shot("room", func(ctx context.Context) error {
			select {
			case <-time.After(1500 * time.Millisecond):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		if err != nil {
			return err
		}
		var all error
		over := func(h heardSound, hz int) float64 {
			return decibels(loudest(h.samples, hz, h.rate)) - decibels(loudest(room.samples, hz, room.rate))
		}

		// A tone on each side, not the same one, so that a dead side shows.
		h, err := shot("sides", func(ctx context.Context) error {
			if err := onSpeakers(ctx, env, sine(1000, 700*time.Millisecond, 0.3, 0)); err != nil {
				return err
			}
			return onSpeakers(ctx, env, sine(1500, 700*time.Millisecond, 0, 0.3))
		})
		if err != nil {
			return err
		}
		left, right := over(h, 1000), over(h, 1500)
		notes = append(notes, fmt.Sprintf("over the room: left %.0f dB, right %.0f dB", left, right))
		if left < 12 || right < 12 {
			all = errors.Join(all, errors.New("a side isn't heard"))
		}

		scale := []int{250, 500, 1000, 2000, 4000, 8000}
		h, err = shot("tones", func(ctx context.Context) error {
			for _, hz := range scale {
				if err := onSpeakers(ctx, env, sine(hz, 400*time.Millisecond, 0.3, 0.3)); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return errors.Join(all, err)
		}
		var said []string
		found := 0
		for _, hz := range scale {
			db := over(h, hz)
			said = append(said, fmt.Sprintf("%d Hz %.0f dB", hz, db))
			if db >= 12 {
				found++
			}
		}
		notes = append(notes, "over the room: "+strings.Join(said, ", "))
		if found < 4 {
			all = errors.Join(all, errors.New("too few of the tones are heard"))
		}

		_, quiet := levels(room.samples)
		for _, s := range []struct {
			name string
			next func() (float64, float64, bool)
		}{
			{"voice", quieter(0.7, twice(speech.Speak("Hello from godeep. This is an audio shot.", macaudio.SampleRate, 170)))},
			{"music", firstOf(4*time.Second, macaudio.OdeToJoy())},
		} {
			h, err := shot(s.name, func(ctx context.Context) error { return onSpeakers(ctx, env, s.next) })
			if err != nil {
				all = errors.Join(all, err)
				continue
			}
			if _, rms := levels(h.samples); rms < quiet+6 {
				all = errors.Join(all, fmt.Errorf("%s is only %.0f dB over the room", s.name, rms-quiet))
			}
		}
		return all
	}})
	if err := child.Wait(ctx); err != nil {
		return fmt.Errorf("%w\n(%s)", err, strings.Join(notes, "; "))
	}
	return passed{strings.Join(notes, "; ")}
}

// heardSound is what the microphone heard while something played; err is
// why it heard nothing.
type heardSound struct {
	samples []float32
	rate    int
	err     error
}

// hear records with the built-in microphones while play runs, and a little
// longer; its error is play's. The stored choice of microphone, level and
// mute is replaced meanwhile: the desktop hands what is stored to the
// driver whenever the database changes.
func hear(ctx context.Context, env Env, run func(func(context.Context)) bool, play func(context.Context) error) (h heardSound, err error) {
	was, err := changePref(ctx, env, "mic", defMic, nil)
	if err == nil && was != defMic {
		_, err = changePref(ctx, env, "mic", defMic, func(p *micPref) error { *p = defMic; return nil })
		defer func() {
			_, _ = changePref(context.WithoutCancel(ctx), env, "mic", defMic, func(p *micPref) error { *p = was; return nil })
			tuneMic(env, was)
		}()
	}
	if err != nil {
		h.err = err
		return h, play(ctx)
	}
	mctx, stop := context.WithCancel(ctx)
	defer stop()
	on, done := make(chan struct{}), make(chan error, 1)
	settling := -1
	if !run(func(context.Context) {
		done <- recordMic(mctx, env, defMic, func(r int) { h.rate, settling = r, r/2 }, func(s []float32) bool {
			if settling > 0 {
				if settling -= len(s); settling <= 0 {
					close(on)
				}
				return true
			}
			h.samples = append(h.samples, s...)
			return true
		})
	}) {
		return h, errors.New("the process is ending")
	}
	select {
	case <-on:
	case err := <-done:
		if err == nil {
			err = errors.New("it ended early")
		}
		h.err = err
		return h, play(ctx)
	case <-time.After(8 * time.Second):
		stop()
		<-done
		h.err = errors.New("nothing came from it in 8 s")
		return h, play(ctx)
	}
	err = play(ctx)
	select {
	case <-time.After(300 * time.Millisecond): // what is still in the air
	case <-ctx.Done():
	}
	stop()
	if merr := <-done; merr != nil && !errors.Is(merr, context.Canceled) {
		h.err = merr
	}
	return h, err
}

// keep stores what was heard and says how loud it was.
func (h heardSound) keep(ctx context.Context, env Env, name string) string {
	if h.err != nil {
		return name + ": no audio shot: " + h.err.Error()
	}
	note, err := keepSound(ctx, env, name, h.samples, h.rate)
	if err != nil {
		return name + ": the audio shot isn't kept: " + err.Error()
	}
	return note
}

// keepSound stores a self-test's audio shot in place of the last run's.
func keepSound(ctx context.Context, env Env, name string, s []float32, rate int) (string, error) {
	if len(s) == 0 || rate <= 0 {
		return "", errors.New("no samples")
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return "", err
	}
	old, err := st.AudioShots(ctx)
	if err != nil {
		return "", err
	}
	a := newAudioShot("selftest "+name+".wav", s, rate)
	a.Created = wallNow(env)()
	if _, err := st.AddAudioShot(ctx, a); err != nil {
		return "", err
	}
	for _, o := range old {
		if o.Name == a.Name {
			_ = st.DeleteAudioShot(ctx, o.ID)
		}
	}
	return fmt.Sprintf("audio shot %s: %.1f s, peak %.0f dB, level %.0f dB", name, a.Length.Seconds(), a.PeakDB, a.RMSDB), nil
}

// heardPlaying is hear for a step of the desktop's test: the recording has
// to be louder than its own beginning, when nothing played yet.
func (t *deskTest) heardPlaying(name string, play func(context.Context) error) error {
	h, err := hear(t.ctx, t.env, t.dk.parent.Go, play)
	t.note("%s", h.keep(t.ctx, t.env, name))
	return err
}

// onSpeakers plays on the Mac's own speakers. find[audioPlayer] won't do:
// the HDMI port plays too.
func onSpeakers(ctx context.Context, env Env, next func() (float64, float64, bool)) error {
	if env.Dev == nil {
		return errors.New("no devices")
	}
	gctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	svc, err := env.Dev.Get(gctx, macaudio.ServiceName)
	cancel()
	if err != nil {
		return fmt.Errorf("the speakers: %w", err)
	}
	p, ok := svc.(audioPlayer)
	if !ok {
		return fmt.Errorf("the speakers are a %T", svc)
	}
	return p.Play(ctx, next)
}

// sine is a tone with soft ends, left and right as loud as said.
func sine(hz int, d time.Duration, left, right float64) func() (float64, float64, bool) {
	n, all := 0, int(d.Seconds()*macaudio.SampleRate)
	const ramp = macaudio.SampleRate / 100
	return func() (float64, float64, bool) {
		if n >= all {
			return 0, 0, false
		}
		v := math.Sin(2*math.Pi*float64(hz)*float64(n)/macaudio.SampleRate) * min(1, float64(min(n, all-n))/ramp)
		n++
		return v * left, v * right, true
	}
}

func twice(next func() (float64, bool)) func() (float64, float64, bool) {
	return func() (float64, float64, bool) {
		v, ok := next()
		return v, v, ok
	}
}

func quieter(g float64, next func() (float64, float64, bool)) func() (float64, float64, bool) {
	return func() (float64, float64, bool) {
		l, r, ok := next()
		return l * g, r * g, ok
	}
}

func firstOf(d time.Duration, next func() (float64, float64, bool)) func() (float64, float64, bool) {
	left := int(d.Seconds() * macaudio.SampleRate)
	return func() (float64, float64, bool) {
		if left--; left < 0 {
			return 0, 0, false
		}
		return next()
	}
}

// loudest is one frequency's highest level in any 50 ms.
func loudest(s []float32, hz, rate int) float64 {
	n, top := rate/20, 0.0
	for at := 0; n > 0 && at+n <= len(s); at += n {
		top = max(top, toneLevel(s[at:at+n], hz, rate))
	}
	return top
}

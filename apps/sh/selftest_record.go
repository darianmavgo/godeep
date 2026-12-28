package sh

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/darianmavgo/puremedia/aac"
)

// testRecord does what `camera record` does: five seconds of the camera and
// the microphone into an MP4, while the speakers play a soft tone that the
// microphone must hear, then plays the film in its window. The camera must
// have been off before, so that its firmware boots again, and be off after.
// The film is deleted and no picture of it is kept; its sound is, as the
// audio shot "selftest film". A muted microphone is turned on meanwhile.
func testRecord(ctx context.Context, env Env) error {
	return onDesktop(ctx, env, 90*time.Second, (*deskTest).record)
}

const (
	toneHz    = 1000
	toneAt    = 2 * time.Second
	toneLasts = time.Second
)

func (t *deskTest) record() (err error) {
	file := moviesDir + "/selftest.mp4"
	w, dir, err := writable(t.ctx, t.env, moviesDir)
	if err != nil {
		return err
	}
	_ = w.Mkdir(dir)
	defer func() { err = errors.Join(err, w.Remove(dir+"/selftest.mp4")) }()
	back, err := choose(t, "mic", defMic, func(m *micPref) { *m = defMic })
	if err != nil {
		return err
	}
	defer back()
	if err := t.cameraOff("before"); err != nil {
		return err
	}

	tk := &take{env: t.env, run: t.dk.parent.Go, auto: true, length: 5 * time.Second}
	toned := make(chan error, 1)
	t.dk.parent.Go(func(ctx context.Context) { toned <- t.tone(ctx, tk) })
	t0 := time.Now()
	if _, err := tk.film(t.ctx, file); err != nil {
		return fmt.Errorf("recording: %w", err)
	}
	st := tk.stats
	t.notes = append(t.notes, fmt.Sprintf("recorded %s in %v; noise %.2f, %v a picture to clean and %v to encode, at most %v between two", tk.said(), time.Since(t0).Round(time.Millisecond),
		st.noise, (st.cleaning/time.Duration(max(st.pictures, 1))).Round(10*time.Microsecond), (st.encoding/time.Duration(max(st.pictures, 1))).Round(10*time.Microsecond), st.longest.Round(time.Millisecond)))
	if terr := <-toned; terr != nil {
		return fmt.Errorf("the tone: %w", terr)
	}
	if st.silent != "" {
		return errors.New("no sound: " + st.silent)
	}
	if st.pictures < 70 || (st.length-5*time.Second).Abs() > 150*time.Millisecond {
		return errors.New("too few pictures, or the wrong length")
	}
	if err := t.cameraOff("after"); err != nil {
		return err
	}
	if err := t.heard(file); err != nil {
		return err
	}

	// Back on the screen and the built-in speakers (macaudio, never HDMI or a disconnected sink).
	if prevOut := session.snap().Output; prevOut != "" && prevOut != "Speakers" {
		session.setOutput("Speakers")
		defer session.setOutput(prevOut)
	}
	session.load([]string{file})
	defer session.apply("stop")
	pctx, cancel := context.WithTimeout(t.ctx, 20*time.Second)
	defer cancel()
	if err := session.waitIdle(pctx); err != nil {
		return fmt.Errorf("playing: %w", err)
	}
	session.mu.Lock()
	m, ended := session.film, session.deck.ended
	session.mu.Unlock()
	if m == nil || !ended {
		return errors.New("the film didn't stay in its window at its end")
	}
	ps := m.stats
	t.notes = append(t.notes, fmt.Sprintf("played: %d pictures shown, %d left out, late by %v at most, paced by sound: %v", ps.shown, ps.dropped, ps.worst.Round(time.Microsecond), ps.bySound))
	if ps.soundErr != nil {
		return fmt.Errorf("playing the sound: %w", ps.soundErr)
	}
	if ps.shown+ps.dropped != st.pictures || ps.dropped > st.pictures/10 {
		return fmt.Errorf("%d pictures were recorded", st.pictures)
	}

	// Seeking a paused film shows the picture there.
	session.apply("to:0")
	session.apply("pause")
	session.apply("to:3000000000")
	for end := time.Now().Add(3 * time.Second); ; t.wait(20 * time.Millisecond) {
		at := time.Duration(m.view.at.Load())
		if (at - 3*time.Second).Abs() < 100*time.Millisecond {
			break
		}
		if time.Now().After(end) {
			return fmt.Errorf("a seek to 3 s shows the picture of %v", at)
		}
	}
	t.notes = append(t.notes, "seek ok")
	return nil
}

// cameraOff waits until the camera has no power.
func (t *deskTest) cameraOff(when string) error {
	cam, ok := find[interface {
		filmCamera
		Status() string
	}](t.env)
	if !ok {
		return errors.New("no camera")
	}
	for end := time.Now().Add(8 * time.Second); ; t.wait(50 * time.Millisecond) {
		s := cam.Status()
		if s == "off" || when == "before" && s == "firmware booted, capture idle" {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("the camera isn't off %s the recording: %s", when, s)
		}
	}
}

// tone plays the tone once the recording is at toneAt.
func (t *deskTest) tone(ctx context.Context, tk *take) error {
	for {
		tk.mu.Lock()
		phase, at := tk.phase, tk.at
		tk.mu.Unlock()
		if phase == takeRecords && at >= toneAt {
			break
		}
		if phase == takeDone {
			return errors.New("the recording ended before it")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.ctx.Done():
			return t.ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	return onSpeakers(t.ctx, t.env, sine(toneHz, toneLasts, 0.3, 0.3))
}

// heard looks for the tone in the film's sound.
func (t *deskTest) heard(file string) error {
	r, index, err := openIndex(t.ctx, t.env, file)
	if err != nil {
		return err
	}
	defer r.Close()
	tr, why := soundTrack(index)
	if tr == nil {
		return errors.New("the film has no sound: " + why)
	}
	d, err := aac.NewDecoder(tr.Config)
	if err != nil {
		return err
	}
	var all []float32
	for i := range tr.Samples {
		b, err := tr.Read(r, i, nil)
		if err != nil {
			return err
		}
		out, err := d.Decode(b)
		if err != nil {
			return fmt.Errorf("sound frame %d: %w", i, err)
		}
		all = append(all, out[0]...)
	}
	if note, err := keepSound(t.ctx, t.env, "film", all, d.Rate); err != nil {
		t.note("its sound isn't kept: %v", err)
	} else {
		t.note("%s", note)
	}
	const step = 0.05 // seconds
	n := int(step * float64(d.Rate))
	var levels []float64
	for at := 0; at+n <= len(all); at += n {
		levels = append(levels, toneLevel(all[at:at+n], toneHz, d.Rate))
	}
	db, begins := toneOver(levels, step)
	t.notes = append(t.notes, fmt.Sprintf("the tone is %.0f dB over the room and begins at %.2f s", db, begins))
	if db < 12 || begins < 0 {
		return errors.New("the film's sound doesn't have the tone")
	}
	return nil
}

// toneOver finds the tone in the levels of its frequency, one each step
// seconds: how far its typical level is over the typical one without it, in
// dB, and when it begins (-1: never). People talk while the test runs, so the
// loudest moment says nothing.
func toneOver(levels []float64, step float64) (db, begins float64) {
	median := func(from, to float64) float64 {
		a := min(int(from/step), len(levels))
		x := slices.Clone(levels[a:max(a, min(int(to/step), len(levels)))])
		if len(x) == 0 {
			return 0
		}
		slices.Sort(x)
		return x[len(x)/2]
	}
	at, lasts := toneAt.Seconds(), toneLasts.Seconds()
	tone := median(at+0.2, at+lasts)
	for i := int(at / step); i < len(levels); i++ {
		if levels[i] > tone/2 {
			begins = float64(i) * step
			return 20 * math.Log10(max(tone, 1e-9)/max(median(0.3, at-step), 1e-9)), begins
		}
	}
	return 0, -1
}

// toneLevel is how loud one frequency is (Goertzel's algorithm).
func toneLevel(x []float32, hz, rate int) float64 {
	k := 2 * math.Cos(2*math.Pi*float64(hz)/float64(rate))
	var a, b float64
	for _, v := range x {
		a, b = float64(v)+k*a-b, a
	}
	return 2 * math.Sqrt(max(0, a*a+b*b-k*a*b)) / float64(max(len(x), 1))
}

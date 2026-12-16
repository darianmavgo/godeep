package sh

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"image"
	"time"

	"godeep/kernel/proc"
	"godeep/pkg/mp4"
)

// film is 4 s of ffmpeg's test picture, 1080p at 60 pictures/s, and a
// quiet chord.
//
//go:embed testdata/film.mp4
var film []byte

type filmBytes struct{ *bytes.Reader }

func (filmBytes) Close() error { return nil }

// testVideo plays the film as the player does: decoded by the engine, in a
// window or on the bare screen, paced by the speakers. Then it plays from
// the middle. It fails if pictures were left out or the picture is black.
func testVideo(ctx context.Context, env Env) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if env.Dev == nil {
		return skipf("no device manager")
	}
	for ready := false; !ready; { // the decoder starts with the others
		for _, s := range env.Dev.List() {
			if _, ok := s.Service.(videoEngine); ok {
				ready = true
			}
		}
		select {
		case <-ctx.Done():
			return errors.New("no video decoder came up")
		case <-time.After(100 * time.Millisecond):
		}
	}
	index, err := mp4.Open(bytes.NewReader(film), int64(len(film)))
	if err != nil {
		return err
	}
	var note string
	child := env.Table.Spawn(ctx, 0, proc.Spec{Name: "video", Main: func(ctx context.Context, p *proc.Proc) error {
		m, err := newMovie(env, "film.mp4", filmBytes{bytes.NewReader(film)}, index)
		if err != nil {
			return err
		}
		defer m.Close()
		m.run = p.Go
		session.mu.Lock()
		open := session.window
		session.mu.Unlock()
		vctx, cancel := context.WithCancel(ctx)
		s, err := openSurface(vctx, env, open, "film.mp4", image.Pt(m.video.Width, m.video.Height))
		if err != nil {
			cancel()
			return err
		}
		if err := m.openView(vctx, cancel, s, func(string) {}); err != nil {
			return err
		}
		where := "on the bare screen"
		if open != nil {
			where = "in a window"
		}
		var speakers func(context.Context, func() (float64, float64, bool)) error
		if hasSpeakers(env) {
			speakers = func(ctx context.Context, next func() (float64, float64, bool)) error {
				return playSamples(ctx, env, session, func() (float64, float64, bool) {
					l, r, ok := next()
					return l / 4, r / 4, ok
				})
			}
		}
		play := func(from time.Duration, want int) error {
			m.pos.Store(int64(from))
			t0 := time.Now()
			err := m.play(ctx, env, speakers)
			st := m.stats
			n := max(st.shown, 1)
			note += fmt.Sprintf("from %v: %d pictures shown, %d left out, in %v; late by %v on average, %v at most; drawing %v each; paced by sound: %v; sound: %v\n",
				from, st.shown, st.dropped, time.Since(t0).Round(time.Millisecond), (st.late / time.Duration(n)).Round(time.Microsecond),
				st.worst.Round(time.Microsecond), (st.drawing / time.Duration(n)).Round(time.Microsecond), st.bySound, st.soundErr)
			if err != nil {
				return err
			}
			if st.shown+st.dropped != want {
				return fmt.Errorf("%d pictures came, %d are in the film", st.shown+st.dropped, want)
			}
			if st.dropped > want/20 {
				return errors.New("too many pictures were left out")
			}
			return st.soundErr
		}
		b := s.Bounds()
		note = fmt.Sprintf("%dx%d at 60/s %s of %dx%d\n", m.video.Width, m.video.Height, where, b.Dx(), b.Dy())
		if err := play(0, len(m.video.Samples)); err != nil {
			return err
		}
		if err := play(2500*time.Millisecond, 90); err != nil {
			return err
		}
		// The test picture has every colour in it.
		pix, lit := s.Pix(), 0
		for y := b.Dy() / 4; y < b.Dy()*3/4; y += 7 {
			for x := b.Dx() / 4; x < b.Dx()*3/4; x += 7 {
				if p := pix[y*s.Stride()+4*x:]; max(p[0], p[1], p[2]) > 40 {
					lit++
				}
			}
		}
		if all := (b.Dx()/2/7 + 1) * (b.Dy()/2/7 + 1); lit < all/2 {
			return fmt.Errorf("the picture is dark: %d of %d points are lit", lit, all)
		}
		return nil
	}})
	if err := child.Wait(ctx); err != nil {
		return fmt.Errorf("%w\n%s", err, note)
	}
	return passed{note}
}

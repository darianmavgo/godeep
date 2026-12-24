package sh

import (
	"context"
	"fmt"
	"time"

	"godeep/apps/gomium"
	"godeep/drivers/apple/macaudio"
	"godeep/pkg/mp4"
	"godeep/pkg/settings"
	"godeep/pkg/web/content"
	"godeep/pkg/yuv"
)

// Sound and hardware pictures for the <video> and <audio> of Gomium's pages.

// pageSound plays a page's sound on the player's output, at its volume. It
// is nil on a machine without speakers.
func pageSound(env Env) content.SoundFunc {
	if !hasSpeakers(env) {
		return nil
	}
	return func(ctx context.Context, next func() (left, right float64, ok bool)) error {
		return playSamples(ctx, env, session, next)
	}
}

// pageVideoDecoder decodes a page's H.264 in hardware. It is nil on a
// machine without a decoder.
func pageVideoDecoder(env Env) content.VideoDecoderFunc {
	if findVideoEngine(env) == nil {
		return nil
	}
	return func(t *mp4.Track, show func(*yuv.Image) error) (content.VideoDecoder, error) {
		m := &movie{video: t}
		d, prepare, err := m.decoder(env, show)
		if err != nil {
			return nil, err
		}
		return &pageDecoder{pictureDecoder: d, prepare: prepare, first: true}, nil
	}
}

type pageDecoder struct {
	pictureDecoder
	prepare func(b []byte, first bool) ([]byte, error)
	first   bool // the parameter sets go before the next picture
}

func (d *pageDecoder) DecodeAt(ctx context.Context, b []byte, at time.Duration) error {
	b, err := d.prepare(b, d.first)
	if err != nil {
		return err
	}
	d.first = false
	return d.pictureDecoder.DecodeAt(ctx, b, at)
}

// pageVP9 reports whether pages may play VP9 on the hardware decoder. They may
// not since 2026-12-24: the M1 Pro reset itself twice that night while Gomium
// played VP9 on it (drivers/apple/avd), which H.264 has never done. Software
// decodes it instead, and pages are told not to stream it, so that YouTube
// sends H.264. Until the cause is found this turns it on, for windows opened
// afterwards:
//
//	settings set pkg.godeep/apps/gomium vp9 true
func pageVP9(ctx context.Context, env Env) bool {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return false
	}
	on, _, err := settings.ForPackage[bool](st, gomium.ConfigPackage).Get(ctx, "vp9")
	return err == nil && on
}

// pageMedia is what a page needs to play video and sound.
func pageMedia(ctx context.Context, env Env) content.Options {
	return content.Options{Sound: pageSound(env), SoundDelay: macaudio.Delay, VideoDecoder: pageVideoDecoder(env), NoVP9: !pageVP9(ctx, env)}
}

// mediaLog writes the steps of a page's playback in the kernel's log.
func mediaLog(env Env) func(string) {
	if env.Log == nil {
		return nil
	}
	return func(s string) { fmt.Fprintf(recorder{env.Log}, "gomium: %s\n", s) }
}

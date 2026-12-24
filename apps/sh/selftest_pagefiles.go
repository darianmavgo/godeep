package sh

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"godeep/kernel/proc"
	"godeep/pkg/web/content"
	webfetch "godeep/pkg/web/fetch"
)

//go:embed testdata/beep.mp3
var beepMP3 []byte

var (
	// beepWebM is VP9 with Opus sound, beepOgg Vorbis.
	//go:embed testdata/beep.webm
	beepWebM []byte
	//go:embed testdata/beep.ogg
	beepOgg []byte
	//go:embed testdata/beep.wav
	beepWAV []byte
)

// testPageFiles plays a film, a WebM, and an MP3, an MP4, an Ogg and a WAV
// with sound only that lie beside a web page, in the page: each shows its
// length and first picture, then plays from its beginning, then from the
// middle. The WebM is
// streamed too. A file that isn't there has to end in an error.
func testPageFiles(ctx context.Context, env Env) error {
	if env.Table == nil || env.Dev == nil {
		return skipf("no process table or devices")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if !pollUntil(ctx, func() bool { return hasSpeakers(env) && findVideoEngine(env) != nil }) {
		return errors.New("no speakers or video decoder came up")
	}
	const dir = "ram:/pagefiles-"
	// The frames of the MP3, without what comes before them about its length.
	beepFrames := beepMP3[bytes.Index(beepMP3, []byte("LAME")):]
	beepFrames = beepFrames[bytes.Index(beepFrames, []byte{0xff, 0xfb}):]
	for name, b := range map[string][]byte{"film.mp4": film, "beep.mp3": beepMP3, "beep.mp4": beepAudio, "beep.webm": beepWebM, "beep.ogg": beepOgg, "beep.wav": beepWAV,
		// too long to be read whole before it plays
		"long.mp3": bytes.Repeat(beepFrames, 5<<20/len(beepFrames))} {
		if err := writeShellFile(ctx, env, dir+name, b); err != nil {
			return err
		}
	}
	var notes []string
	child := env.Table.Spawn(ctx, 0, proc.Spec{Name: "pageFiles", Main: func(ctx context.Context, p *proc.Proc) error {
		opts := pageMedia(ctx, env)
		opts.WallClock = true
		opts.Spawn = func(fn func(context.Context)) { p.Go(fn) }
		opts.Fetcher = &webfetch.Fetcher{OpenLocal: openLocal(env)}
		if err := playsAll(&opts); err != nil {
			return err
		}
		opts.Sound = func(ctx context.Context, next func() (float64, float64, bool)) error {
			return onSpeakers(ctx, env, quieter(0.2, next))
		}
		page, err := content.LoadHTMLWithOptions(ctx, "file:///ram/pagefiles.html", `<video id=v controls width=960 height=540></video>
			<script>const v = document.getElementById("v"); let why = ""; v.addEventListener("error", () => { why = v.error.message; });</script>`, opts)
		if err != nil {
			return err
		}
		defer page.Close()
		run := func(script string) (string, error) { return page.EvalV8(ctx, script) }
		// until runs the page until the script gives "true" or "false: why".
		until := func(what, script string) error {
			end := time.Now().Add(8 * time.Second)
			for {
				page.Tick()
				got, err := run(script)
				if err != nil {
					return err
				}
				if got == "true" {
					return nil
				}
				if time.Now().After(end) {
					state, _ := run(`why + " at " + v.currentTime + " of " + v.duration + ", readyState " + v.readyState`)
					return fmt.Errorf("%s: %s", what, state)
				}
				select {
				case <-time.After(4 * time.Millisecond):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		for _, name := range []string{"film.mp4", "beep.webm", "beep.mp3", "beep.mp4", "beep.ogg", "beep.wav", "long.mp3"} {
			if name == "beep.webm" && opts.NoVP9 {
				if _, err := run(`v.src = "pagefiles-beep.webm"; ""`); err != nil {
					return err
				}
				if err := until("VP9, which is off, ends in an error", `String(why !== "" && v.error.code === 4)`); err != nil {
					return err
				}
				if _, err := run(`why = ""`); err != nil {
					return err
				}
				notes = append(notes, "beep.webm: refused, as VP9 is off (pageVP9)")
				continue
			}
			start := time.Now()
			if _, err := run(`v.src = "pagefiles-` + name + `"; ""`); err != nil {
				return err
			}
			if err := until(name+" shows its length and first picture", `String(v.paused && v.duration > 3 && v.readyState > 1 && (v.videoWidth === 0 || v.getVideoPlaybackQuality().totalVideoFrames === 1))`); err != nil {
				return err
			}
			shown := time.Since(start)
			start = time.Now()
			if _, err := run(`v.play().catch(() => {}); ""`); err != nil {
				return err
			}
			if err := until(name+" plays", `String(v.currentTime > 1)`); err != nil {
				return err
			}
			began := time.Since(start) - time.Second
			if _, err := run(`v.currentTime = 2.5; ""`); err != nil {
				return err
			}
			if err := until(name+" goes on from 2.5 s", `String(v.currentTime > 3 && !v.seeking)`); err != nil {
				return err
			}
			said, err := run(`v.duration.toFixed(1) + " s, " + v.getVideoPlaybackQuality().totalVideoFrames + " pictures, " + v.getVideoPlaybackQuality().droppedVideoFrames + " left out"`)
			if err != nil {
				return err
			}
			notes = append(notes, fmt.Sprintf("%s: shown after %v, began after %v, %s", name, shown.Round(time.Millisecond), began.Round(time.Millisecond), said))
			if name == "film.mp4" {
				if err := until("the film has pictures", `String(v.videoWidth === 1920 && v.getVideoPlaybackQuality().totalVideoFrames > 30)`); err != nil {
					return err
				}
			}
		}
		// The WebM again, as a site streams it.
		if !opts.NoVP9 {
			if _, err := run(`(() => {
			const file = Uint8Array.from(atob("` + base64.StdEncoding.EncodeToString(beepWebM) + `"), (c) => c.charCodeAt(0)), ms = new MediaSource();
			ms.addEventListener("sourceopen", () => {
				const b = ms.addSourceBuffer('video/webm; codecs="vp9, opus"');
				let at = 0;
				b.addEventListener("updateend", () => {
					if (at < file.length) b.appendBuffer(file.subarray(at, at += 50000));
					else if (ms.readyState === "open") ms.endOfStream();
				});
				b.appendBuffer(file.subarray(0, at = 50000));
			});
			v.src = URL.createObjectURL(ms);
			v.play().catch(() => {});
		})(); ""`); err != nil {
				return err
			}
			if err := until("streamed WebM plays", `String(v.currentTime > 1 && v.videoWidth === 1280 && v.getVideoPlaybackQuality().totalVideoFrames > 15)`); err != nil {
				return err
			}
			if _, err := run(`v.currentTime = 2.5; ""`); err != nil {
				return err
			}
			if err := until("streamed WebM goes on from 2.5 s", `String(v.currentTime > 3 && !v.seeking)`); err != nil {
				return err
			}
			notes = append(notes, "streamed WebM plays and seeks")
		}
		if _, err := run(`v.src = "pagefiles-gone.mp4"; v.play().catch(() => {}); ""`); err != nil {
			return err
		}
		if err := until("a missing file ends in an error", `String(why !== "" && v.paused)`); err != nil {
			return err
		}
		for _, c := range page.Console {
			if strings.HasPrefix(c.Text, "sound:") {
				return errors.New(c.Text)
			}
		}
		return nil
	}})
	if err := child.Wait(ctx); err != nil {
		return fmt.Errorf("%w\n(%s)", err, strings.Join(notes, "; "))
	}
	return passed{strings.Join(notes, "; ")}
}

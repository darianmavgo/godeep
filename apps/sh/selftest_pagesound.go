package sh

import (
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"godeep/kernel/proc"
	"github.com/darianmavgo/gomium/web/content"
)

// A picture that turns white and a 1 kHz tone, both at 0.5 s, 1.5 s... for
// 0.1 s, as YouTube sends them: H.264 and AAC in two fragmented files.
var (
	//go:embed testdata/beep-video.mp4
	beepVideo []byte
	//go:embed testdata/beep-audio.mp4
	beepAudio []byte
)

const beepPage = `<video id=quiet width=320 height=180></video><video id=v width=320 height=180></video><script>
	const bytes = (s) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0));
	const video = bytes("VIDEO"), audio = bytes("AUDIO");
	function play(id, muted) {
		const v = document.getElementById(id), ms = new MediaSource();
		v.muted = muted;
		ms.addEventListener("sourceopen", () => {
			for (const [type, data] of [['video/mp4; codecs="avc1.4D401E"', video], ['audio/mp4; codecs="mp4a.40.2"', audio]]) {
				ms.addSourceBuffer(type).appendBuffer(data);
			}
		});
		v.src = URL.createObjectURL(ms);
		v.play();
	}
</script>`

// testPageSound plays a video in a web page through the Mac's speakers while
// a muted video and a silent sound that never ends play too, and listens
// with the microphones. It fails if the tones aren't heard with the pictures.
func testPageSound(ctx context.Context, env Env) error {
	if env.Table == nil || env.Dev == nil {
		return skipf("no process table or devices")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	_, _ = waitGodeepData(ctx, env, 10*time.Second)
	if !pollUntil(ctx, func() bool {
		_, ok := find[builtinMics](env)
		return ok && hasSpeakers(env) && findVideoEngine(env) != nil
	}) {
		return errors.New("no microphone, speakers or video decoder came up")
	}
	var notes []string
	child := env.Table.Spawn(ctx, 0, proc.Spec{Name: "pageSound", Main: func(ctx context.Context, p *proc.Proc) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		html := strings.NewReplacer("VIDEO", base64.StdEncoding.EncodeToString(beepVideo), "AUDIO", base64.StdEncoding.EncodeToString(beepAudio)).Replace(beepPage)
		opts := pageMedia(ctx, env)
		if err := playsAll(&opts); err != nil {
			return err
		}
		opts.WallClock = true
		opts.Spawn = func(fn func(context.Context)) { p.Go(fn) }
		opts.Sound = func(ctx context.Context, next func() (float64, float64, bool)) error {
			return onSpeakers(ctx, env, quieter(0.4, next)) // not at the volume keys' level
		}
		page, err := content.LoadHTMLWithOptions(ctx, "https://example.com/", html, opts)
		if err != nil {
			return err
		}
		defer page.Close()
		silent := make(chan error, 1)
		if !p.Go(func(context.Context) {
			silent <- onSpeakers(ctx, env, func() (float64, float64, bool) { return 0, 0, true })
		}) {
			return errors.New("the process is ending")
		}
		if _, err := page.EvalV8(ctx, `play("quiet", true); ""`); err != nil {
			return err
		}
		var flashes []time.Duration
		h, err := hear(ctx, env, p.Go, func(ctx context.Context) error {
			start := time.Now()
			if _, err := page.EvalV8(ctx, `play("v", false); ""`); err != nil {
				return err
			}
			for white := false; time.Since(start) < 4*time.Second; {
				page.Tick()
				was := white
				for n, im := range page.Replaced {
					if n.Attr["id"] == "v" {
						r, _, _, _ := im.At(0, 0).RGBA()
						white = r > 0x8000
					}
				}
				if white && !was {
					flashes = append(flashes, time.Since(start))
				}
				select {
				case <-time.After(2 * time.Millisecond):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		})
		notes = append(notes, h.keep(ctx, env, "page"))
		for _, c := range page.Console {
			notes = append(notes, "the page: "+c.Text)
		}
		if err != nil {
			return err
		}
		if h.err != nil {
			return fmt.Errorf("the microphone: %w", h.err)
		}
		select {
		case err := <-silent:
			return fmt.Errorf("the silent sound ended: %v", err)
		default:
		}
		tones := tonesBegin(h.samples, 1000, h.rate)
		notes = append(notes, fmt.Sprintf("pictures at %v, tones at %v", rounded(flashes), rounded(tones)))
		if len(flashes) < 3 || len(tones) != len(flashes) {
			return fmt.Errorf("%d pictures and %d tones, want 3 or more of each", len(flashes), len(tones))
		}
		for i := range tones {
			// Sound may come later than its picture more than before it.
			if d := tones[i] - flashes[i]; d < -60*time.Millisecond || d > 120*time.Millisecond {
				return fmt.Errorf("tone %d is %v after its picture", i+1, d.Round(time.Millisecond))
			}
		}
		return nil
	}})
	if err := child.Wait(ctx); err != nil {
		return fmt.Errorf("%w\n(%s)", err, strings.Join(notes, "; "))
	}
	return passed{strings.Join(notes, "; ")}
}

func rounded(ds []time.Duration) []time.Duration {
	out := make([]time.Duration, len(ds))
	for i, d := range ds {
		out[i] = d.Round(time.Millisecond)
	}
	return out
}

// tonesBegin is when a frequency begins, each time it does: when it gets a
// quarter as loud as it ever is, after 0.2 s without.
func tonesBegin(s []float32, hz, rate int) (at []time.Duration) {
	n := rate / 100 // 10 ms
	if n == 0 || len(s) < n {
		return nil
	}
	var levels []float64
	top, sum := 0.0, 0.0
	for i := 0; i+n <= len(s); i += n {
		l := toneLevel(s[i:i+n], hz, rate)
		levels = append(levels, l)
		top, sum = max(top, l), sum+l
	}
	if top == 0 || top < 4*sum/float64(len(levels)) {
		return nil // nothing stands out
	}
	quiet := math.MaxInt32
	for i, l := range levels {
		if l < top/4 {
			if quiet < math.MaxInt32 {
				quiet++
			}
			continue
		}
		if quiet >= 20 {
			at = append(at, time.Duration(i)*10*time.Millisecond)
		}
		quiet = 0
	}
	return at
}

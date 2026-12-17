package ave

import (
	"context"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"time"
)

// word is a 32-bit word of Start or, with inProcess, of every Process.
type word struct {
	at int
	v  uint32
}

const inProcess = 1 << 20

func (w word) String() string {
	if w.at >= inProcess {
		return fmt.Sprintf("process %x=%x", w.at-inProcess, w.v)
	}
	return fmt.Sprintf("start %x=%x", w.at, w.v)
}

// experiments are tried first, at 1080p and QP 36.
var experiments = [][]word{
	nil,           // as it is
	{{0xfce0, 1}}, // 7% less (2026-12-17); 2 stops the firmware
	{{0xfcf4, 1}}, {{0xfcf4, 2}}, {{0xfcf4, 3}},
	{{0xfcf0, 0}}, {{0xfcf0, 1}}, {{0xfcf0, 7}}, // "skip mode", 3 otherwise
	{{0xffac, 2}}, {{0xffac, 0x10}}, {{0xffac, 0x100}}, {{0xffac, 0x3f800000}},
	{{0xff70, 0x10}}, {{0xff70, 0x100}}, {{0xff70, 0x3f800000}}, {{0xff74, 0x3ff00000}},
	{{0xff74, 0x3ff00000}, {0xff7c, 0x3ff00000}, {0xff84, 0x3fe00000}},
	{{0xfd30, 2}}, {{0xfcd8, 0x8202}},
	// The firmware's own rate control at 8 Mbit/s: modes 4, 1 and 0.
	{{0xff50, 4}, {0xff30, 8e6}, {0xfcd8, 0x8202}, {0xff7c, 0x3ff00000}, {0xff84, 0x3fe00000}},
	{{0xff50, 1}, {0xff30, 8e6}, {0xfcd8, 0x8202}, {0xff7c, 0x3ff00000}, {0xff84, 0x3fe00000}},
	{{0xff50, 0}, {0xff30, 8e6}, {0xfcd8, 0x8202}, {0xff7c, 0x3ff00000}, {0xff84, 0x3fe00000}},
}

// unset are the parts of the commands whose zero words are set to 1 one by
// one, at 640x480. Buffer addresses lie elsewhere.
var unset = [][2]int{
	{0x68, 0x88}, {0xfcd8, 0xfed0}, {0xfef0, 0x10600}, {0x109c0, 0x10cf0}, {0x10dd0, 0x10e10},
	{inProcess + 0x9c4, inProcess + 0x10c0}, {inProcess + 0x12c0, inProcess + 0x1348}, {inProcess + 0x13c8, inProcess + 0x15d0},
	{inProcess + 0x1608, inProcess + 0x1940}, {inProcess + 0x40, inProcess + 0x9c4},
}

// TestWords (selftest TestEncoderWords) looks for the word that keeps P pictures
// from costing 130 KB each at 1080p, even of a still film
// (docs/mac/NativeMac.md): it encodes a still film with one word changed
// after the other and lists those that change the pictures' sizes. A word
// that stops the firmware costs a second and a restart.
func (e *Encoder) TestWords(ctx context.Context) (string, error) {
	err := e.ask(ctx, func() error { e.patience = time.Second; return nil })
	if err != nil {
		return "", err
	}
	defer e.ask(context.Background(), func() error { e.patience = 0; return nil })
	var note strings.Builder
	try := func(w, h int, pic *Picture, words []word) (sizes []int, skip bool, err error) {
		in := Params{Width: w, Height: h, FPSNum: 30, FPSDen: 1, GOP: 15, Quality: 42, Profile: High}
		for range 2 { // the first may only find out that the last one left the firmware stuck
			if sizes, skip, err = e.tryWords(ctx, in, words, pic); err == nil || words != nil {
				break
			}
		}
		return sizes, skip, err
	}

	fmt.Fprintf(&note, "1920x1080:\n")
	pic := grainy(1920, 1080)
	for _, words := range experiments {
		sizes, _, err := try(1920, 1080, pic, words)
		fmt.Fprintf(&note, " %v %v", words, sizes)
		if err != nil {
			fmt.Fprintf(&note, " %.60s", err)
			if _, _, err := try(1920, 1080, pic, nil); err != nil {
				return note.String(), fmt.Errorf("after %v: %w", words, err)
			}
		}
		note.WriteByte('\n')
	}

	pic = grainy(640, 480)
	plain, _, err := try(640, 480, pic, nil)
	if err != nil {
		return note.String(), err
	}
	fmt.Fprintf(&note, "640x480: %v\n", plain)
	tried, stuck := 0, []string{}
	for _, part := range unset {
		for at := part[0]; at < part[1]; at += 4 {
			w := word{at, 1}
			sizes, skip, err := try(640, 480, pic, []word{w})
			if skip && err == nil {
				continue
			}
			tried++
			if err != nil {
				if stuck = append(stuck, w.String()); ctx.Err() != nil {
					return note.String(), fmt.Errorf("out of time at %v after %d words", w, tried)
				}
				if _, _, err := try(640, 480, pic, nil); err != nil {
					return note.String(), fmt.Errorf("after %v: %w", w, err)
				}
			} else if !slices.Equal(sizes, plain) {
				fmt.Fprintf(&note, " %v %v\n", w, sizes)
			}
		}
	}
	fmt.Fprintf(&note, "%d words tried; refused or stuck: %s\n%s", tried, strings.Join(stuck, ", "), e.Devices()[0])
	return note.String(), nil
}

// tryWords encodes a still film of four pictures with words changed. skip: a
// single word that wasn't zero in any command, and was left alone.
func (e *Encoder) tryWords(ctx context.Context, in Params, words []word, pic *Picture) (sizes []int, skip bool, err error) {
	skip = len(words) == 1 && words[0].v == 1
	only := skip
	change := func(c command, start bool) {
		for _, w := range words {
			at := w.at &^ inProcess
			if start != (w.at < inProcess) || only && binary.LittleEndian.Uint32(c[at:]) != 0 {
				continue
			}
			c.p32(at, w.v)
			skip = false
		}
	}
	v, err := e.open(ctx, in, change)
	if err != nil {
		return nil, skip, err
	}
	for range 4 {
		b, err := v.Encode(ctx, pic)
		if err != nil {
			return sizes, skip, err
		}
		sizes = append(sizes, len(b))
	}
	return sizes, skip, v.Close()
}

// grainy is the test video's first picture with grain, which the key picture
// loses at QP 36: what a camera's still film is to the encoder.
func grainy(w, h int) *Picture {
	p, r := testPicture(w, h, 0), uint32(1)
	for i, v := range p.Y {
		r ^= r << 13
		r ^= r >> 17
		r ^= r << 5
		p.Y[i] = byte(min(max(int(v)+int(r>>8%13)-6, 16), 235))
	}
	return p
}

package ave

import (
	"cmp"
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

// What one boot found (2026-12-17 16:55), P pictures of a still film at
// 1080p, 153146 bytes as they are: start fce0=1 141977, fce0=2 stops the
// firmware; fcf4 a smaller key picture; ffac=2, 10, 100 hex a little more each;
// process 9c=1 4% less, 12c4=1 3%. Set to 1, no other word of Start
// or Process saves anything.

// rates are videos with the firmware's own rate control, mode 1, in bits a
// second.
var rates = []uint32{8e6, 40e6}

// values are tried in words that are zero.
var values = []uint32{0xffffffff, 0xfffffff3, 0x10, 0x100, 0x10000, 0x3f800000}

// parts are the parts of the commands whose words are changed one by one, at
// 640x480. Buffer addresses lie elsewhere.
var parts = [][2]int{
	{0x68, 0x88}, {0xfcd8, 0xfed0}, {0xfef0, 0x10600}, {0x109c0, 0x10cf0}, {0x10dd0, 0x10e10},
	{inProcess + 0x9c4, inProcess + 0x10c0}, {inProcess + 0x12c0, inProcess + 0x1348}, {inProcess + 0x13c8, inProcess + 0x15d0},
	{inProcess + 0x1608, inProcess + 0x1940}, {inProcess + 0x40, inProcess + 0x9c4},
}

// TestWords (selftest TestEncoderWords) looks for the word that keeps P
// pictures from costing 130 KB each at 1080p, even of a still film
// (docs/mac/NativeMac.md): it encodes a still film with one word changed
// after the other and lists those that make the P pictures smaller. A word
// that stops the firmware costs a second and a restart.
func (e *Encoder) TestWords(ctx context.Context) (string, error) {
	err := e.ask(ctx, func() error { e.patience = time.Second; return nil })
	if err != nil {
		return "", err
	}
	defer e.ask(context.Background(), func() error { e.patience = 0; return nil })
	var note strings.Builder

	for _, rate := range rates {
		sizes, err := e.rateFilm(ctx, rate)
		fmt.Fprintf(&note, "rate control at %d Mbit/s, every 6th picture: %v", rate/1e6, sizes)
		if err != nil {
			fmt.Fprintf(&note, " %.60s", err)
		}
		note.WriteByte('\n')
	}

	const w, h = 640, 480
	in := Params{Width: w, Height: h, FPSNum: 30, FPSDen: 1, GOP: 15, Quality: 42, Profile: High}
	pic := grainy(w, h)
	plain, _, err := e.tryWord(ctx, in, word{}, pic)
	if err != nil {
		return note.String(), err
	}
	fmt.Fprintf(&note, "still 640x480: %v\n", plain)
	type hit struct {
		w     word
		sizes []int
	}
	var hits []hit
	tried, stuck := 0, 0
sweep:
	for _, part := range parts {
		for at := part[0]; at < part[1]; at += 4 {
			bad := 0
			for i := 0; i < len(values) && bad < 2; i++ {
				if ctx.Err() != nil {
					fmt.Fprintf(&note, "out of time at %v\n", word{at, 0})
					break sweep
				}
				w := word{at, values[i]}
				sizes, was, err := e.tryWord(ctx, in, w, pic)
				tried++
				if err != nil {
					stuck, bad = stuck+1, bad+1
					if _, _, err := e.tryWord(ctx, in, word{}, pic); err != nil {
						fmt.Fprintf(&note, "stopped after %v: %v\n", w, err)
						break sweep
					}
				} else if len(sizes) == len(plain) && sizes[1] < plain[1]*95/100 {
					hits = append(hits, hit{w, sizes})
				}
				if was != 0 && i < 4 { // a word that is set: 0, half, twice, one more
					for _, v := range []uint32{0, was / 2, was * 2, was + 1} {
						w := word{at, v}
						sizes, _, err := e.tryWord(ctx, in, w, pic)
						tried++
						if err != nil {
							stuck++
							if _, _, err := e.tryWord(ctx, in, word{}, pic); err != nil {
								fmt.Fprintf(&note, "stopped after %v: %v\n", w, err)
								break sweep
							}
						} else if sizes[1] < plain[1]*95/100 {
							hits = append(hits, hit{w, sizes})
						}
					}
					break
				}
			}
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return cmp.Compare(a.sizes[1], b.sizes[1]) })
	for _, h := range hits[:min(len(hits), 80)] {
		fmt.Fprintf(&note, " %v %v\n", h.w, h.sizes)
	}
	fmt.Fprintf(&note, "%d tries, %d smaller, %d refused or stuck\n%s", tried, len(hits), stuck, e.Devices()[0])
	return note.String(), nil
}

// tryWord encodes a still film of three pictures with one word changed (none
// if w.at is 0). was is what the last command had there.
func (e *Encoder) tryWord(ctx context.Context, in Params, w word, pic *Picture) (sizes []int, was uint32, err error) {
	v, err := e.open(ctx, in, func(c command, start bool) {
		if w.at != 0 && start == (w.at < inProcess) {
			at := w.at &^ inProcess
			was = binary.LittleEndian.Uint32(c[at:])
			c.p32(at, w.v)
		}
	})
	if err != nil {
		return nil, was, err
	}
	for range 3 {
		b, err := v.Encode(ctx, pic)
		if err != nil {
			return sizes, was, err
		}
		sizes = append(sizes, len(b))
	}
	return sizes, was, v.Close()
}

// rateFilm encodes two seconds of the moving test video at 1080p with the
// firmware's own rate control.
func (e *Encoder) rateFilm(ctx context.Context, rate uint32) (sizes []int, err error) {
	in := Params{Width: 1920, Height: 1080, FPSNum: 30, FPSDen: 1, GOP: 15, Quality: 42, Profile: High}
	v, err := e.open(ctx, in, func(c command, start bool) {
		if start {
			for _, w := range []word{{0xff50, 1}, {0xff30, rate}, {0xfcd8, 0x8202}, {0xff7c, 0x3ff00000}, {0xff84, 0x3fe00000}} {
				c.p32(w.at, w.v)
			}
		}
	})
	if err != nil {
		return nil, err
	}
	for n := range 60 {
		b, err := v.Encode(ctx, testPicture(1920, 1080, n))
		if err != nil {
			return sizes, err
		}
		if n%6 == 5 {
			sizes = append(sizes, len(b))
		}
	}
	return sizes, v.Close()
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

// tunes are what TestEncoderTune tries on a film: words of Start, or a
// different quality.
var tunes = []struct {
	name    string
	quality int // 0: 42, QP 36
	words   []word
}{
	{"plain", 0, nil},
	{"ffa4-10", 0, []word{{0xffa4, 0x10}}}, {"ffa4-20", 0, []word{{0xffa4, 0x20}}}, {"ffa4-40", 0, []word{{0xffa4, 0x40}}},
	{"ffa4-80", 0, []word{{0xffa4, 0x80}}}, {"ffa4-100", 0, []word{{0xffa4, 0x100}}}, {"ffa4-200", 0, []word{{0xffa4, 0x200}}},
	{"ffa4-1000", 0, []word{{0xffa4, 0x1000}}}, {"ffa4-10000", 0, []word{{0xffa4, 0x10000}}},
	{"ff9c-40", 0, []word{{0xff9c, 0x40}}}, {"ff9c-100", 0, []word{{0xff9c, 0x100}}}, {"ff9c-1000", 0, []word{{0xff9c, 0x1000}}},
	{"ff98-100", 0, []word{{0xff98, 0x100}}}, {"ffa0-100", 0, []word{{0xffa0, 0x100}}},
	{"ffa4-100-ff9c-100", 0, []word{{0xffa4, 0x100}, {0xff9c, 0x100}}},
	{"q60", 60, nil}, {"q60-ffa4-100", 60, []word{{0xffa4, 0x100}}}, {"q60-ffa4-1000", 60, []word{{0xffa4, 0x1000}}},
	{"q70-ffa4-100", 70, []word{{0xffa4, 0x100}}},
	{"rate-8M", 0, rateWords(8e6)}, {"rate-8M-ffa4-100", 0, append(rateWords(8e6), word{0xffa4, 0x100})},
	{"rate-8M-ffa4-1000", 0, append(rateWords(8e6), word{0xffa4, 0x1000})},
}

func rateWords(bits uint32) []word {
	return []word{{0xff50, 1}, {0xff30, bits}, {0xfcd8, 0x8202}, {0xff7c, 0x3ff00000}, {0xff84, 0x3fe00000}}
}

// Tune (selftest TestEncoderTune) encodes a film at 1080p30 with each of
// tunes and hands each stream to save, to be measured elsewhere.
func (e *Encoder) Tune(ctx context.Context, pics []*Picture, save func(name string, b []byte) error) (string, error) {
	err := e.ask(ctx, func() error { e.patience = time.Second; return nil })
	if err != nil {
		return "", err
	}
	defer e.ask(context.Background(), func() error { e.patience = 0; return nil })
	var note strings.Builder
	for _, t := range tunes {
		in := Params{Width: 1920, Height: 1080, FPSNum: 30, FPSDen: 1, GOP: 15, Quality: cmp.Or(t.quality, 42), Profile: High}
		v, err := e.open(ctx, in, func(c command, start bool) {
			if start {
				for _, w := range t.words {
					c.p32(w.at, w.v)
				}
			}
		})
		var film []byte
		for _, pic := range pics {
			if err != nil {
				break
			}
			var b []byte
			if b, err = v.Encode(ctx, pic); err == nil {
				film = append(film, b...)
			}
		}
		if err == nil {
			err = v.Close()
		}
		if err == nil {
			err = save(t.name, film)
		}
		fmt.Fprintf(&note, "%s: %d bytes", t.name, len(film))
		if err != nil {
			fmt.Fprintf(&note, " %.60s", err)
		}
		note.WriteByte('\n')
	}
	return note.String(), nil
}

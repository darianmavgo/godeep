package content

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"time"

	mp3 "github.com/hajimehoshi/go-mp3"

	"godeep/pkg/mp4"
)

// mp3Warm is how many frames before the wanted one a decoder needs first: a
// frame's data can begin in frames before it.
const mp3Warm = 9

// mp3Header is what the four bytes before each frame of an MP3 say.
type mp3Header struct {
	size, rate, samples int
	mono, mpeg1         bool
}

func readMP3Header(b []byte) (h mp3Header, ok bool) {
	if len(b) < 4 || b[0] != 0xff || b[1]&0xe6 != 0xe2 { // sync, layer 3
		return h, false
	}
	version, rate, bits := b[1]>>3&3, b[2]>>2&3, b[2]>>4
	if version < 2 || rate == 3 || bits == 0 || bits == 15 { // 2.5 can't be decoded
		return h, false
	}
	h.mpeg1, h.mono = version == 3, b[3]>>6 == 3
	h.rate = [3]int{44100, 48000, 32000}[rate]
	kbits, slot := [15]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}[bits], 144
	h.samples = 1152
	if !h.mpeg1 {
		h.rate /= 2
		kbits, slot = [15]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}[bits], 72
		h.samples = 576
	}
	h.size = slot*kbits*1000/h.rate + int(b[2]>>1&1)
	return h, true
}

// skipID3 is where the tags at the beginning end.
func skipID3(b []byte) int {
	at := 0
	for len(b)-at >= 10 && string(b[at:at+3]) == "ID3" {
		n := 10 + int(b[at+6]&127)<<21 + int(b[at+7]&127)<<14 + int(b[at+8]&127)<<7 + int(b[at+9]&127)
		if b[at+5]&0x10 != 0 {
			n += 10 // a footer
		}
		at = min(at+n, len(b))
	}
	return at
}

// isMP3 reports whether a file that begins with b is an MP3.
func isMP3(b []byte) bool {
	if bytes.HasPrefix(b, []byte("ID3")) {
		return true
	}
	h, ok := readMP3Header(b)
	if !ok {
		return false
	}
	if len(b) < h.size+4 {
		return true
	}
	_, ok = readMP3Header(b[h.size:])
	return ok
}

// openMP3 lists the frames of an MP3, and checks that they can be decoded.
func openMP3(b []byte) (*mp4.Track, []mediaSample, error) {
	t := &mp4.Track{Kind: "soun", Codec: "mp3"}
	var out []mediaSample
	samples := 0 // of sound, before the frame
	first := true
	for at := skipID3(b); at+4 <= len(b); {
		h, ok := readMP3Header(b[at:])
		if ok && at+h.size > len(b) {
			break // cut short
		}
		if ok && at+h.size+4 <= len(b) && (first || h.rate != t.Rate) {
			// It may look like a header by chance.
			_, ok = readMP3Header(b[at+h.size:])
		}
		if !ok || t.Rate != 0 && h.rate != t.Rate {
			at++
			continue
		}
		frame := b[at : at+h.size]
		at += h.size
		if first {
			first = false
			t.Rate, t.Channels = h.rate, 2
			if h.mono {
				t.Channels = 1
			}
			if isMP3Info(h, frame) {
				continue // it has the file's length, and no sound
			}
		}
		when := func(n int) time.Duration { return time.Duration(int64(n) * int64(time.Second) / int64(t.Rate)) }
		out = append(out, mediaSample{track: t, decode: when(samples), show: when(samples), end: when(samples + h.samples), key: true, data: frame})
		samples += h.samples
	}
	if len(out) == 0 {
		return nil, nil, errors.New("this MP3 has no sound that can be decoded")
	}
	var d mp3Decoder
	if _, err := d.Decode(out[0].data); err != nil {
		return nil, nil, err
	}
	return t, out, nil
}

// isMP3Info reports whether a file's first frame is the encoder's note.
func isMP3Info(h mp3Header, frame []byte) bool {
	at := 4 + 32
	switch {
	case h.mpeg1 && h.mono, !h.mpeg1 && !h.mono:
		at = 4 + 17
	case !h.mpeg1:
		at = 4 + 9
	}
	for _, p := range []struct {
		at   int
		name string
	}{{at, "Xing"}, {at, "Info"}, {4 + 32, "VBRI"}} {
		if len(frame) >= p.at+4 && string(frame[p.at:p.at+4]) == p.name {
			return true
		}
	}
	return false
}

// mp3Decoder decodes one frame after the other.
type mp3Decoder struct {
	in  bytes.Reader
	d   *mp3.Decoder
	pcm []byte
}

// onlyReader hides that a reader can seek: the decoder would read it to its end.
type onlyReader struct{ io.Reader }

// Decode returns the frame's sound, left and right.
func (d *mp3Decoder) Decode(frame []byte) (out [][]float32, err error) {
	defer func() {
		if p := recover(); p != nil { // on damaged data
			d.d, out, err = nil, nil, fmt.Errorf("mp3: %v", p)
		}
	}()
	h, ok := readMP3Header(frame)
	if !ok {
		return nil, errors.New("mp3: not a frame")
	}
	d.in.Reset(frame)
	if d.d == nil {
		if d.d, err = mp3.NewDecoder(onlyReader{&d.in}); err != nil {
			d.d = nil
			return nil, err
		}
	}
	if d.pcm == nil {
		d.pcm = make([]byte, 1152*4)
	}
	b := d.pcm[:h.samples*4]
	if _, err := io.ReadFull(d.d, b); err != nil {
		d.d = nil
		return nil, err
	}
	left, right := make([]float32, h.samples), make([]float32, h.samples)
	for i := range left {
		left[i] = float32(int16(uint16(b[4*i])|uint16(b[4*i+1])<<8)) / 32768
		right[i] = float32(int16(uint16(b[4*i+2])|uint16(b[4*i+3])<<8)) / 32768
	}
	return [][]float32{left, right}, nil
}

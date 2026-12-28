package content

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
)

func isWAV(b []byte) bool {
	return len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE"
}

// openWAV lists the sound of a WAV file in pieces of 20 ms.
func openWAV(r io.ReaderAt, size int64) (*mp4.File, error) {
	t := &mp4.Track{Kind: "soun", Codec: "pcm"}
	var head [8]byte
	for at := int64(12); at+8 <= size; {
		if _, err := r.ReadAt(head[:], at); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		at += 8
		n := int64(binary.LittleEndian.Uint32(head[4:]))
		switch string(head[:4]) {
		case "fmt ":
			t.Config = make([]byte, min(n, 40, size-at))
			if _, err := r.ReadAt(t.Config, at); err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
		case "data":
			d, err := newPCM(t.Config)
			if err != nil {
				return nil, err
			}
			if n == 0 || n > size-at { // written as it was recorded, or cut short
				n = size - at
			}
			t.Rate, t.Channels = d.rate, d.channels
			frame := int64(d.channels * d.size)
			frames, piece := n/frame, int64(max(1, d.rate/50))
			when := func(n int64) time.Duration {
				rate := int64(d.rate)
				return time.Duration(n/rate)*time.Second + time.Duration(n%rate*int64(time.Second)/rate)
			}
			if frames == 0 || frames/piece > 10_000_000 {
				return nil, errors.New("this WAV file has no sound, or too much")
			}
			t.Samples = make([]mp4.Sample, 0, frames/piece+1)
			for i := int64(0); i < frames; i += piece {
				t.Samples = append(t.Samples, mp4.Sample{Offset: at + i*frame, Size: int(min(piece, frames-i) * frame), Decode: when(i), Show: when(i), Key: true})
			}
			return &mp4.File{Duration: when(frames), Tracks: []*mp4.Track{t}}, nil
		}
		at += n + n&1
	}
	return nil, errors.New("this WAV file has no sound")
}

// pcmDecoder turns numbers into sound.
type pcmDecoder struct {
	rate, channels, size int // size is a number's bytes
	value                func([]byte) float32
	order                []int
}

// newPCM reads a WAV file's "fmt " chunk.
func newPCM(b []byte) (*pcmDecoder, error) {
	if len(b) < 16 {
		return nil, errors.New("a WAV file without a format")
	}
	le := binary.LittleEndian
	kind, bits := le.Uint16(b), int(le.Uint16(b[14:]))
	d := &pcmDecoder{channels: int(le.Uint16(b[2:])), rate: int(le.Uint32(b[4:])), size: bits / 8}
	if kind == 0xfffe && len(b) >= 26 {
		kind = le.Uint16(b[24:])
	}
	if d.channels < 1 || d.channels > 32 || d.rate < 1000 || d.rate > 384000 {
		return nil, fmt.Errorf("a WAV file with %d channels at %d Hz isn't supported", d.channels, d.rate)
	}
	switch [2]int{int(kind), bits} {
	case [2]int{1, 8}:
		d.value = func(b []byte) float32 { return (float32(b[0]) - 128) / 128 }
	case [2]int{1, 16}:
		d.value = func(b []byte) float32 { return float32(int16(le.Uint16(b))) / 32768 }
	case [2]int{1, 24}:
		d.value = func(b []byte) float32 {
			return float32(int32(uint32(b[0])<<8|uint32(b[1])<<16|uint32(b[2])<<24)) / (1 << 31)
		}
	case [2]int{1, 32}:
		d.value = func(b []byte) float32 { return float32(int32(le.Uint32(b))) / (1 << 31) }
	case [2]int{3, 32}:
		d.value = func(b []byte) float32 { return sane(math.Float32frombits(le.Uint32(b))) }
	case [2]int{3, 64}:
		d.value = func(b []byte) float32 { return sane(float32(math.Float64frombits(le.Uint64(b)))) }
	case [2]int{6, 8}:
		d.value = func(b []byte) float32 { return aLaw(b[0]) }
	case [2]int{7, 8}:
		d.value = func(b []byte) float32 { return muLaw(b[0]) }
	default:
		return nil, fmt.Errorf("a WAV file of format %d with %d bits isn't supported", kind, bits)
	}
	d.order = waveOrder(d.channels)
	return d, nil
}

// waveOrder is where the channels of a WAV or FLAC file are, in the order
// centre, left, right, the others, subwoofer. One or two stay as they are.
func waveOrder(channels int) []int {
	switch channels {
	case 3:
		return []int{2, 0, 1}
	case 4:
		return []int{-1, 0, 1, 2, 3}
	case 5:
		return []int{2, 0, 1, 3, 4}
	case 6:
		return []int{2, 0, 1, 4, 5, 3}
	case 7:
		return []int{2, 0, 1, 4, 5, 6, 3}
	case 8:
		return []int{2, 0, 1, 4, 5, 6, 7, 3}
	}
	return nil
}

// sane keeps what isn't a number, or is far too loud, from the speakers.
func sane(v float32) float32 {
	if v != v {
		return 0
	}
	return max(-1, min(1, v))
}

func aLaw(b byte) float32 {
	b ^= 0x55
	v, e := int(b&15)<<4+8, b>>4&7
	if e > 0 {
		v = (v + 256) << (e - 1)
	}
	if b&128 == 0 {
		v = -v
	}
	return float32(v) / 32768
}

func muLaw(b byte) float32 {
	b = ^b
	v := (int(b&15)<<3+132)<<(b>>4&7) - 132
	if b&128 != 0 {
		v = -v
	}
	return float32(v) / 32768
}

func (d *pcmDecoder) Decode(b []byte) ([][]float32, error) {
	out := make([][]float32, d.channels)
	n := len(b) / d.size / d.channels
	for c := range out {
		out[c] = make([]float32, n)
		for i := range out[c] {
			out[c][i] = d.value(b[(i*d.channels+c)*d.size:])
		}
	}
	return reorder(out, d.order), nil
}

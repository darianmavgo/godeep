// Package speakers plays sound on the default output device of the computer
// that a hosted program runs on: so far Windows' (WASAPI). Where there is no
// driver, New returns nil.
package speakers

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"
)

// Rate is how many samples a second Play asks for. They are converted to the
// device's own rate.
const Rate = 48000

// Format is how a device wants its samples.
type Format struct {
	Rate, Channels, Bits int
	Float                bool
	Mask                 uint32 // which loudspeaker each channel is; 0: not said
}

func (f Format) String() string {
	kind := "integer"
	if f.Float {
		kind = "float"
	}
	return fmt.Sprintf("%d Hz, %d channels, %d bit %s", f.Rate, f.Channels, f.Bits, kind)
}

// frame is how many bytes one sample of all channels has.
func (f Format) frame() int { return f.Channels * f.Bits / 8 }

const (
	waveHeader     = 18 // WAVEFORMATEX
	waveExtensible = 40 // WAVEFORMATEXTENSIBLE
	tagPCM         = 1
	tagFloat       = 3
	tagExtensible  = 0xfffe
)

// parseFormat reads a WAVEFORMATEX or WAVEFORMATEXTENSIBLE.
func parseFormat(b []byte) (f Format, err error) {
	if len(b) < waveHeader {
		return f, errors.New("sound: the device's format is too short")
	}
	le := binary.LittleEndian
	tag := uint32(le.Uint16(b))
	f = Format{Channels: int(le.Uint16(b[2:])), Rate: int(le.Uint32(b[4:])), Bits: int(le.Uint16(b[14:]))}
	if tag == tagExtensible {
		if len(b) < waveExtensible {
			return f, errors.New("sound: the device's format is too short")
		}
		f.Mask, tag = le.Uint32(b[20:]), le.Uint32(b[24:])
	}
	f.Float = tag == tagFloat
	switch {
	case tag != tagPCM && tag != tagFloat,
		f.Float && f.Bits != 32,
		!f.Float && f.Bits != 16 && f.Bits != 24 && f.Bits != 32,
		f.Channels < 1 || f.Channels > 32,
		f.Rate < 8000 || f.Rate > 768000,
		int(le.Uint16(b[12:])) != f.frame():
		return f, fmt.Errorf("sound: the device wants a format that isn't known here (%d): %v", tag, f)
	}
	return f, nil
}

// sides are the channels for left and right. Both are 0 for a single
// loudspeaker, which gets the mean.
func (f Format) sides() (left, right int) {
	const frontLeft, frontRight = 1, 2
	if f.Channels == 1 {
		return 0, 0
	}
	if f.Mask&(frontLeft|frontRight) == frontLeft|frontRight {
		return 0, bits.OnesCount32(f.Mask & (frontRight - 1))
	}
	return 0, 1
}

// limit keeps a sample from being louder than the loudest there is, whatever
// went wrong before.
func limit(v float64) float64 {
	if v != v {
		return 0
	}
	return max(-1, min(v, 1))
}

// write puts one sample for left and right into b, which has a frame's bytes.
// All other loudspeakers are silent, as in Chromium.
func (f Format) write(b []byte, l, r float64) {
	clear(b)
	left, right := f.sides()
	l, r = limit(l), limit(r)
	if left == right {
		l = (l + r) / 2
	} else {
		f.put(b[right*f.Bits/8:], r)
	}
	f.put(b[left*f.Bits/8:], l)
}

func (f Format) put(b []byte, v float64) {
	switch {
	case f.Float:
		binary.LittleEndian.PutUint32(b, math.Float32bits(float32(v)))
	case f.Bits == 16:
		binary.LittleEndian.PutUint16(b, uint16(int16(math.Round(v*math.MaxInt16))))
	case f.Bits == 24:
		n := int32(math.Round(v * (1<<23 - 1)))
		b[0], b[1], b[2] = byte(n), byte(n>>8), byte(n>>16)
	default:
		binary.LittleEndian.PutUint32(b, uint32(int32(math.Round(v*math.MaxInt32))))
	}
}

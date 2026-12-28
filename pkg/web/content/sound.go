package content

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/pion/opus"

	"github.com/darianmavgo/puremedia/aac"
	"github.com/darianmavgo/puremedia/flac"
	"github.com/darianmavgo/puremedia/mp4"
)

// soundDecoder decodes one sample of a track after the other, to its
// channels.
type soundDecoder interface {
	Decode(sample []byte) ([][]float32, error)
}

// decodedRate is the rate of what d gave last, if it was opened for rate:
// only HE-AAC's frames show that they have twice as many samples.
func decodedRate(d soundDecoder, rate float64) float64 {
	if d, ok := d.(*aac.Decoder); ok {
		return float64(d.Rate)
	}
	return rate
}

// openSound returns the decoder for a track, the rate of what it gives, and
// how many samples before the wanted one it needs first.
func openSound(t *mp4.Track) (d soundDecoder, rate float64, warm int, err error) {
	switch t.Codec {
	case "mp3":
		return &mp3Decoder{}, float64(t.Rate), mp3Warm, nil
	case "Opus":
		d, err := newOpus(t)
		return d, soundRate, 8, err // 80 ms of the usual ones, and more
	case "vorb":
		d, rate, err := newVorbis(t)
		return d, float64(rate), 1, err // each overlaps the one before
	case "pcm":
		d, err := newPCM(t.Config)
		if err != nil {
			return nil, 0, 0, err
		}
		return d, float64(d.rate), 0, nil
	case "fLaC":
		info, err := flac.ParseInfo(t.Config)
		return &flacDecoder{d: flac.Decoder{Info: info}}, float64(info.Rate), 0, err
	case "mp4a":
		d, err := aac.NewDecoder(t.Config)
		if err != nil {
			return nil, 0, 0, err
		}
		return d, float64(d.Rate), 0, nil
	}
	return nil, 0, 0, fmt.Errorf("%s sound isn't supported", t.Codec)
}

type opusDecoder struct {
	d    opus.Decoder
	gain float32
	pcm  []float32
}

func newOpus(t *mp4.Track) (*opusDecoder, error) {
	o := &opusDecoder{gain: 1, pcm: make([]float32, 2*soundRate*120/1000)}
	if h := t.Config; len(h) >= 19 && string(h[:8]) == "OpusHead" {
		if h[9] > 2 {
			return nil, fmt.Errorf("Opus with %d channels isn't supported", h[9])
		}
		o.gain = float32(math.Pow(10, float64(int16(binary.LittleEndian.Uint16(h[16:])))/256/20))
	} else if t.Channels > 2 {
		return nil, fmt.Errorf("Opus with %d channels isn't supported", t.Channels)
	}
	var err error
	o.d, err = opus.NewDecoderWithOutput(soundRate, 2)
	return o, err
}

func (o *opusDecoder) Decode(b []byte) (out [][]float32, err error) {
	defer func() {
		if p := recover(); p != nil { // on damaged data
			out, err = nil, errors.Join(fmt.Errorf("opus: %v", p), o.d.Init(soundRate, 2))
		}
	}()
	n, err := o.d.DecodeToFloat32(b, o.pcm)
	if err != nil {
		return nil, err
	}
	return split(o.pcm[:2*n], 2, o.gain), nil
}

// split is the channels of samples that take turns.
func split(pcm []float32, channels int, gain float32) [][]float32 {
	out := make([][]float32, channels)
	for c := range out {
		out[c] = make([]float32, len(pcm)/channels)
		for i := range out[c] {
			out[c][i] = pcm[i*channels+c] * gain
		}
	}
	return out
}

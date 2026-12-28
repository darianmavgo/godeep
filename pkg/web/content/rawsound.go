package content

import (
	"bytes"
	"errors"
	"strings"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
)

// Sound frames that come one after another without a container: MP3, and AAC
// with ADTS headers (ISO/IEC 14496-3 1.A.3), as .aac files have it.

// soundHeader is what the bytes before each frame say.
type soundHeader struct {
	size, rate, samples int
	mono, mpeg1         bool   // of an MP3
	config              []byte // of AAC: its AudioSpecificConfig
	channels            int
	head                int // how much of the frame is not for the decoder
}

func (h soundHeader) track() *mp4.Track {
	if h.config != nil {
		return &mp4.Track{Kind: "soun", Codec: "mp4a", Rate: h.rate, Channels: h.channels, Config: h.config}
	}
	return &mp4.Track{Kind: "soun", Codec: "mp3", Rate: h.rate, Channels: h.channels}
}

// headerNeed is how many bytes a header is read from.
const headerNeed = 7

func readADTSHeader(b []byte) (h soundHeader, ok bool) {
	if len(b) < headerNeed || b[0] != 0xff || b[1]&0xf6 != 0xf0 {
		return h, false
	}
	profile, rate, channels := b[2]>>6, b[2]>>2&15, b[2]&1<<2|b[3]>>6
	if h.head = 7; b[1]&1 == 0 {
		h.head = 9 // a checksum
	}
	h.size = int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5]>>5)
	if h.size < h.head || rate > 12 {
		return h, false
	}
	h.rate = [13]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}[rate]
	h.samples = 1024 * (int(b[6]&3) + 1)
	h.channels = [8]int{0, 1, 2, 3, 4, 5, 6, 8}[channels]
	h.config = []byte{(profile+1)<<3 | rate>>1, rate<<7 | channels<<3}
	return h, true
}

// readSoundHeader reads either.
func readSoundHeader(b []byte) (soundHeader, bool) {
	if h, ok := readMP3Header(b); ok {
		return h, true
	}
	return readADTSHeader(b)
}

// rawKind is what a SourceBuffer of the type gets without a container: mp3,
// aac or nothing.
func rawKind(mime string) string {
	mime, _, _ = strings.Cut(strings.ToLower(mime), ";")
	switch strings.TrimSpace(mime) {
	case "audio/mpeg":
		return "mp3"
	case "audio/aac":
		return "aac"
	}
	return ""
}

var errNoFrame = errors.New("there is no frame of sound where one should begin")

// appendRaw takes the next bytes of such a stream, cut anywhere. The frames
// have no times: they go after the ones before.
func (b *mediaBuffer) appendRaw(data []byte) error {
	if len(b.pending)+len(data) > 2*maxAudioBuffer {
		return errors.New("QuotaExceededError: the segment is too large")
	}
	// A new slice: the samples are parts of it.
	all := append(append(make([]byte, 0, len(b.pending)+len(data)), b.pending...), data...)
	header := readMP3Header
	if b.raw == "aac" {
		header = readADTSHeader
	}
	b.inside, b.pending = false, nil
	var got []mediaSample
	var pos time.Duration
	at := 0
	fail := func(err error) error {
		b.inside = false
		return errors.Join(err, b.insertRaw(got, pos))
	}
	for len(all)-at >= 4 {
		rest := all[at:]
		n, partial, err := rawTag(rest)
		if err != nil {
			return fail(err)
		}
		if partial {
			break
		}
		if at += n; n > 0 {
			continue
		}
		if len(rest) < headerNeed {
			b.inside = rest[0] == 0xff
			break
		}
		h, ok := header(rest)
		if !ok && rest[0] == 0xff && rest[1]&0xe0 == 0xe0 && (b.raw == "mp3" || rest[1]&0xf0 == 0xf0) {
			return fail(errNoFrame)
		}
		if !ok { // look for the next one
			if n = nextFrame(rest, header); n == 0 {
				break
			}
			at += n
			continue
		}
		if h.size > len(rest) {
			b.inside = true
			break
		}
		frame := rest[:h.size:h.size]
		b.pl.mu.Lock()
		old := b.track
		b.pl.mu.Unlock()
		if t := h.track(); !b.started || old == nil || old.Codec != t.Codec || old.Rate != t.Rate || !bytes.Equal(old.Config, t.Config) {
			if err := b.insertRaw(got, pos); err != nil {
				return err
			}
			got, pos = nil, 0
			if err := b.fits([]*mp4.Track{t}); err != nil {
				return fail(err)
			}
			b.start([]*mp4.Track{t}, 0)
			old = t
		}
		at += h.size
		if b.raw == "mp3" && isMP3Info(h, frame) {
			continue // the encoder's note, and no sound
		}
		end := pos + time.Duration(h.samples)*time.Second/time.Duration(h.rate)
		got = append(got, mediaSample{track: old, decode: pos, show: pos, end: end, key: true, data: frame[h.head:]})
		pos = end
	}
	b.pending = append(b.pending, all[at:]...)
	return b.insertRaw(got, pos)
}

// insertRaw puts frames, which are length long together, after the ones that
// came before.
func (b *mediaBuffer) insertRaw(add []mediaSample, length time.Duration) error {
	if len(add) == 0 {
		return nil
	}
	b.place(0)
	for i := range add {
		s := &add[i]
		s.decode, s.show, s.end = s.decode+b.offset, s.show+b.offset, s.end+b.offset
	}
	err := b.insert(add, length+b.offset)
	// The page sees at once where the next ones will go.
	g := b.group
	g.start, g.begin = g.end, true
	b.moveTo(g.end)
	return err
}

// rawTag is how long what b begins with is, if that is a tag and no sound.
// The end may be missing yet.
func rawTag(b []byte) (n int, partial bool, err error) {
	switch {
	case string(b[:4]) == "ICY ": // the answer of a radio station's server
		head := b[:min(len(b), 4096)]
		for i := 4; i < len(head); i++ {
			if head[i] == '\n' && (head[i-1] == '\n' || head[i-1] == '\r' && head[i-2] == '\n') {
				return i + 1, false, nil
			}
		}
		if len(head) == 4096 {
			return 0, false, errors.New("the header of the station has no end")
		}
		return 0, true, nil
	case string(b[:3]) == "TAG":
		if n = 128; b[3] == '+' {
			n = 227
		}
	case string(b[:3]) == "ID3":
		if len(b) < 10 {
			return 0, true, nil
		}
		if (b[6]|b[7]|b[8]|b[9])&0x80 != 0 {
			return 0, false, errors.New("the ID3 tag is damaged")
		}
		n = id3Length(b)
	}
	if n > len(b) {
		return 0, true, nil
	}
	return n, false, nil
}

// nextFrame is where three frames follow one another, 0 if that isn't there.
func nextFrame(b []byte, header func([]byte) (soundHeader, bool)) int {
	for i := 1; i+headerNeed <= len(b); i++ {
		at := i
		for n := 0; ; n++ {
			if n == 3 {
				return i
			}
			if at+headerNeed > len(b) {
				return 0 // not known yet
			}
			h, ok := header(b[at:])
			if !ok {
				break
			}
			at += h.size
		}
	}
	return 0
}

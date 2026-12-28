package content

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	mp3 "github.com/hajimehoshi/go-mp3"

	"github.com/darianmavgo/puremedia/mp4"
)

// mp3Warm is how many frames before the wanted one a decoder needs first: a
// frame's data can begin in frames before it.
const mp3Warm = 9

func readMP3Header(b []byte) (h soundHeader, ok bool) {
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
	if h.channels = 2; h.mono {
		h.channels = 1
	}
	return h, true
}

// skipID3 is where the tags at the beginning end.
func skipID3(b []byte) int {
	at := 0
	for {
		n := id3Length(b[at:])
		if n == 0 {
			return at
		}
		at = min(at+n, len(b))
	}
}

// id3Length is how long the tag at the beginning of b is, 0 without one.
func id3Length(b []byte) int {
	if len(b) < 10 || string(b[:3]) != "ID3" {
		return 0
	}
	n := 10 + int(b[6]&127)<<21 + int(b[7]&127)<<14 + int(b[8]&127)<<7 + int(b[9]&127)
	if b[5]&0x10 != 0 {
		n += 10 // a footer
	}
	return n
}

// isFrames reports whether a file that begins with b is frames of MP3 or AAC
// without a container.
func isFrames(b []byte) bool {
	if bytes.HasPrefix(b, []byte("ID3")) {
		return true
	}
	h, ok := readSoundHeader(b)
	if !ok {
		return false
	}
	if len(b) < h.size+headerNeed {
		return true
	}
	_, ok = readSoundHeader(b[h.size:])
	return ok
}

// openFrames lists the frames of an MP3 or an .aac file, and checks that they
// can be decoded.
func openFrames(b []byte) (*mp4.Track, []mediaSample, error) {
	m, err := newFrames(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, nil, err
	}
	out, err := readAll(m)
	return m.track, out, err
}

// frameStream reads an MP3 or an .aac file some frames at a time.
type frameStream struct {
	header    func([]byte) (soundHeader, bool)
	r         io.ReaderAt
	size      int64
	track     *mp4.Track
	perFrame  int     // samples
	begin     int64   // the first frame with sound
	frame     float64 // the usual length of one, in bytes
	frames    int64   // how many there are, if the file says
	bytes     int64   // and how long they are together
	skip, pad int     // how many samples of the decoded sound aren't the recording's, before and after it
	info0     int64   // where the encoder's notes are, if something else comes before them
	toc       []byte  // for each hundredth of the time, the 256th of the bytes
	at        int64
	pos       int64 // samples before at
	synced    bool  // a frame begins at at
	estimated bool  // pos isn't counted from the beginning
	end       int64 // samples, once counted to the end
}

var errNoFrames = errors.New("this file has no sound that can be decoded")

func newFrames(r io.ReaderAt, size int64) (*frameStream, error) {
	m := &frameStream{header: readSoundHeader, r: r, size: size, track: &mp4.Track{}}
	for { // tags, which can have pictures
		b, err := m.read(m.at, 10)
		if err != nil {
			return nil, err
		}
		n := id3Length(b)
		if n == 0 {
			break
		}
		m.at = min(m.at+int64(n), size)
	}
	head := m.at
	h, frame, err := m.find()
	if err == io.EOF {
		return nil, errNoFrames
	}
	if err != nil {
		return nil, err
	}
	m.track, m.perFrame, m.header = h.track(), h.samples, readMP3Header
	if h.config != nil {
		m.header = readADTSHeader
	} else if isMP3Info(h, frame) { // it has the file's length, and no sound
		m.info(h, frame)
		if m.at > head {
			m.info0 = m.at
		}
		m.at += int64(h.size)
	}
	m.begin = m.at
	out, err := m.next()
	if err == io.EOF {
		return nil, errNoFrames
	}
	if err != nil {
		return nil, err
	}
	m.frame = float64(m.at-m.begin) / float64(len(out))
	d, _, _, err := openSound(m.track)
	if err != nil {
		return nil, err
	}
	if _, err := d.Decode(out[0].data); err != nil {
		return nil, err
	}
	m.at, m.pos = m.begin, 0
	return m, nil
}

// read returns n bytes, or what there is before the file's end.
func (m *frameStream) read(at int64, n int) ([]byte, error) {
	if at >= m.size {
		return nil, nil
	}
	b := make([]byte, min(int64(n), m.size-at))
	n, err := m.r.ReadAt(b, at)
	if err == io.EOF {
		err = nil
	}
	return b[:n], err
}

// info reads what the encoder says about the file.
func (m *frameStream) info(h soundHeader, frame []byte) {
	at := bytes.Index(frame, []byte("Xing"))
	if at < 0 {
		at = bytes.Index(frame, []byte("Info"))
	}
	if at < 0 || len(frame) < at+8 {
		return
	}
	flags, b := frame[at+7], frame[at+8:]
	number := func(bit byte) (n int64) {
		if flags&bit != 0 && len(b) >= 4 {
			n, b = int64(binary.BigEndian.Uint32(b)), b[4:]
		}
		return n
	}
	m.frames, m.bytes = number(1), number(2)
	if flags&4 != 0 && len(b) >= 100 {
		m.toc = append([]byte(nil), b[:100]...)
	}
	if flags&4 != 0 && len(b) >= 100 {
		b = b[100:]
	}
	if flags&8 != 0 && len(b) >= 4 { // the quality
		b = b[4:]
	}
	if len(b) >= 24 {
		switch string(b[:4]) {
		case "LAME", "Lavf", "Lavc": // the decoder adds 529
			m.skip = int(b[21])<<4 + int(b[22])>>4 + 529
			m.pad = max(0, int(b[22]&15)<<8+int(b[23])-529)
		}
	}
	if m.bytes <= 0 || m.bytes > m.size-m.at {
		m.bytes = m.size - m.at
	}
	if m.frames > m.bytes/20 { // not true
		m.frames, m.toc = 0, nil
	}
}

func (m *frameStream) tracks() []*mp4.Track { return []*mp4.Track{m.track} }
func (m *frameStream) play([]*mp4.Track)    {}

func (m *frameStream) when(n int64) time.Duration {
	rate := int64(m.track.Rate)
	return time.Duration(n/rate)*time.Second + time.Duration(n%rate*int64(time.Second)/rate)
}

func (m *frameStream) length() time.Duration {
	switch {
	case m.end > 0:
		return m.when(m.end)
	case m.frames > 0:
		return m.when(m.frames * int64(m.perFrame))
	}
	return m.when(int64(float64(m.size-m.begin)/m.frame) * int64(m.perFrame))
}

// seek goes about where the moment t is: the file has no exact index.
func (m *frameStream) seek(t time.Duration) error {
	m.at, m.pos, m.synced, m.estimated = m.begin, 0, false, false
	n := int64(t.Seconds()*float64(m.track.Rate))/int64(m.perFrame) - mp3Warm - 1
	if n < 50 {
		return nil // counted from the beginning
	}
	from := float64(n) * m.frame
	if m.toc != nil && m.frames > 0 {
		x := min(100*float64(n)/float64(m.frames), 99.99)
		i := int(x)
		a, b := float64(m.toc[i]), 256.0
		if i < 99 {
			b = float64(m.toc[i+1])
		}
		from = (a + (b-a)*(x-float64(i))) / 256 * float64(m.bytes)
	} else if m.frames > 0 {
		from = float64(n) / float64(m.frames) * float64(m.bytes)
	}
	// The guess may be past the end: some frames are to be left there.
	m.at = max(m.begin, min(m.begin+int64(from), m.size-int64(20*m.frame)))
	m.pos, m.estimated = n*int64(m.perFrame), true
	return nil
}

// find goes to the next frame, which follows unless something is between.
func (m *frameStream) find() (soundHeader, []byte, error) {
	for from := m.at; m.at < m.size && m.at < from+4<<20; {
		b, err := m.read(m.at, 64<<10)
		if err != nil {
			return soundHeader{}, nil, err
		}
		for i := 0; i+headerNeed <= len(b); i++ {
			h, ok := m.header(b[i:])
			if !ok || m.track.Rate != 0 && h.rate != m.track.Rate {
				m.synced = false
				continue
			}
			if i+h.size+headerNeed > len(b) && m.at+int64(len(b)) < m.size {
				if i == 0 {
					break
				}
				m.at += int64(i) // with more behind it
				i = -1
				if b, err = m.read(m.at, 64<<10); err != nil {
					return h, nil, err
				}
				continue
			}
			if i+h.size > len(b) {
				return h, nil, io.EOF // cut short
			}
			if !m.synced && i+h.size+headerNeed <= len(b) {
				// It may look like a header by chance.
				if _, ok := m.header(b[i+h.size:]); !ok {
					continue
				}
			}
			m.at, m.synced = m.at+int64(i), true
			return h, b[i : i+h.size : i+h.size], nil
		}
		m.at += int64(max(1, len(b)-headerNeed+1))
	}
	return soundHeader{}, nil, io.EOF
}

func (m *frameStream) next() ([]mediaSample, error) {
	h, frame, err := m.find()
	if err != nil {
		if err == io.EOF && !m.estimated {
			m.end = m.pos
		}
		return nil, err
	}
	// It, and those right behind it.
	b, err := m.read(m.at, 32<<10)
	if err != nil {
		return nil, err
	}
	var out []mediaSample
	for {
		out = append(out, mediaSample{track: m.track, decode: m.when(m.pos), show: m.when(m.pos), end: m.when(m.pos + int64(h.samples)), key: true, data: frame[h.head:]})
		m.pos += int64(h.samples)
		m.at += int64(h.size)
		b = b[min(h.size, len(b)):]
		var ok bool
		if h, ok = m.header(b); !ok || h.size > len(b) || h.rate != m.track.Rate {
			return out, nil
		}
		frame = b[:h.size:h.size]
	}
}

// isMP3Info reports whether a file's first frame is the encoder's note.
func isMP3Info(h soundHeader, frame []byte) bool {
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

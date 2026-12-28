package content

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"time"

	"github.com/darianmavgo/puremedia/flac"
	"github.com/darianmavgo/puremedia/mp4"
)

// openOgg lists the packets of the first Vorbis, Opus or FLAC stream of
// an Ogg file.
func openOgg(b []byte) (*mp4.Track, []mediaSample, error) {
	o, err := newOgg(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, nil, err
	}
	out, err := readAll(o)
	if err == nil && len(out) == 0 {
		err = errNoOgg
	}
	return o.track, out, err
}

var errNoOgg = errors.New("this Ogg file has no Vorbis, Opus or FLAC sound")

// oggStream reads the sound of an Ogg file a page at a time.
type oggStream struct {
	r         io.ReaderAt
	size      int64
	track     *mp4.Track
	serial    uint32
	setup     vorbisSetup
	flac      flac.Info
	begin     int64 // the first page with sound
	skip      int64 // samples before the beginning
	end       int64 // samples
	at        int64 // the next page
	packet    []byte
	going     bool // packet goes on in the next page
	last      int  // the block of the last Vorbis packet
	pos       int64
	known     bool // pos is where the next packet begins
	beginning bool // nothing with sound was read yet
}

// oggPage is a page. A granule is the samples until its last packet's end.
type oggPage struct {
	flags       byte
	granule     int64
	serial      uint32
	sizes, body []byte
	at, next    int64
}

const maxGranule = 1 << 40 // a month

// timed reports whether a packet with a sensible time ends in the page.
func (p *oggPage) timed() bool { return p.granule >= 0 && p.granule < maxGranule }

// page finds the first page that begins in [from, to). It is nil if there is
// none.
func (o *oggStream) page(from, to int64) (*oggPage, error) {
	buf := make([]byte, 64<<10)
	limit := from + 4<<20
	for from < to && from < limit {
		n, err := o.r.ReadAt(buf[:min(int64(len(buf)), o.size-from)], from)
		if err != nil && err != io.EOF {
			return nil, err
		}
		b := buf[:n]
		i := bytes.Index(b, []byte("OggS"))
		if i < 0 {
			if n <= 3 {
				return nil, nil
			}
			from += int64(n - 3)
			continue
		}
		from += int64(i)
		if from >= to || from+27 > o.size {
			return nil, nil
		}
		head := make([]byte, min(27+255, o.size-from))
		if _, err := o.r.ReadAt(head, from); err != nil && err != io.EOF {
			return nil, err
		}
		lacing := int(head[26])
		if head[4] != 0 || 27+lacing > len(head) {
			from++
			continue
		}
		p := &oggPage{flags: head[5], granule: int64(binary.LittleEndian.Uint64(head[6:])), serial: binary.LittleEndian.Uint32(head[14:]), sizes: head[27 : 27+lacing], at: from}
		body := 0
		for _, n := range p.sizes {
			body += int(n)
		}
		start := from + int64(27+lacing)
		p.next = min(start+int64(body), o.size)
		p.body = make([]byte, p.next-start) // shorter if the file is cut short
		if _, err := o.r.ReadAt(p.body, start); err != nil && err != io.EOF {
			return nil, err
		}
		return p, nil
	}
	return nil, nil
}

// packets cuts a page. One that began in a page which wasn't read is left out.
func (o *oggStream) packets(p *oggPage) (out [][]byte) {
	lost := p.flags&1 != 0 && !o.going
	if p.flags&1 == 0 {
		o.packet = nil
	}
	body := p.body
	for _, n := range p.sizes {
		if int(n) > len(body) {
			break // cut short
		}
		if len(o.packet) < maxVideoBuffer {
			o.packet = append(o.packet, body[:n]...)
		}
		body = body[n:]
		if n == 255 {
			continue
		}
		if !lost {
			out = append(out, o.packet)
		}
		lost, o.packet = false, nil
	}
	o.going = !lost && len(p.sizes) > 0 && p.sizes[len(p.sizes)-1] == 255
	if !o.going {
		o.packet = nil
	}
	return out
}

func newOgg(r io.ReaderAt, size int64) (*oggStream, error) {
	o := &oggStream{r: r, size: size}
	var headers [][]byte
	need := 0
	for need == 0 || len(headers) < need {
		p, err := o.page(o.at, size)
		if err != nil {
			return nil, err
		}
		if p == nil {
			return nil, errNoOgg
		}
		o.at = p.next
		if o.track != nil && p.serial != o.serial {
			continue
		}
		for _, b := range o.packets(p) {
			switch {
			case need > 0:
			case bytes.HasPrefix(b, []byte("OpusHead")) && len(b) >= 19:
				o.track = &mp4.Track{Kind: "soun", Codec: "Opus", Rate: soundRate, Channels: int(b[9]), Config: b}
				o.skip = int64(binary.LittleEndian.Uint16(b[10:]))
				need = 2
			case bytes.HasPrefix(b, []byte("\x01vorbis")):
				o.track = &mp4.Track{Kind: "soun", Codec: "vorb"}
				need = 3
			case bytes.HasPrefix(b, []byte("\x7fFLAC")) && len(b) >= 13+38: // then its version, and how many headers follow
				var err error
				if o.flac, err = flac.ParseInfo(b[9:]); err != nil {
					return nil, err
				}
				o.track = &mp4.Track{Kind: "soun", Codec: "fLaC", Rate: o.flac.Rate, Channels: o.flac.Channels, Config: b[9:]}
				need = 1 // the others are left out later
			default:
				continue // another kind of stream
			}
			o.serial = p.serial
			headers = append(headers, b)
		}
		if need == 0 {
			o.packet, o.going = nil, false
		}
	}
	if o.track.Codec == "vorb" {
		var err error
		if o.setup, err = readVorbisSetup(headers[0], headers[2]); err != nil {
			return nil, err
		}
		o.track.Rate, o.track.Channels = o.setup.rate, o.setup.channels
		o.track.Config = vorbisConfig([3][]byte(headers))
	}
	o.begin = o.at // sound begins on a page of its own
	o.beginning = true

	// The last page has the length.
	for from := size; from > o.begin && size-from < 1<<20 && o.end == 0; {
		to := from
		from = max(o.begin, from-128<<10)
		for at := from; at < to; {
			p, err := o.page(at, to)
			if err != nil {
				return nil, err
			}
			if p == nil {
				break
			}
			if at = p.next; p.serial == o.serial && p.timed() {
				o.end = p.granule
			}
		}
	}
	return o, nil
}

func (o *oggStream) tracks() []*mp4.Track  { return []*mp4.Track{o.track} }
func (o *oggStream) play([]*mp4.Track)     {}
func (o *oggStream) length() time.Duration { return o.when(o.end) }

func (o *oggStream) when(n int64) time.Duration {
	n = max(0, n-o.skip)
	rate := int64(o.track.Rate)
	return time.Duration(n/rate)*time.Second + time.Duration(n%rate*int64(time.Second)/rate)
}

// seek goes to the last page that ends 0.1 s before t or earlier.
func (o *oggStream) seek(t time.Duration) error {
	o.packet, o.going, o.last, o.pos, o.known = nil, false, 0, 0, false
	target := int64((t-100*time.Millisecond).Seconds()*float64(o.track.Rate)) + o.skip
	lo, hi := o.begin, o.size
	for hi-lo > 1 {
		mid := lo + (hi-lo)/2
		var p *oggPage
		for at := mid; at < hi; at = p.next {
			var err error
			if p, err = o.page(at, hi); err != nil {
				return err
			}
			if p == nil || p.serial == o.serial && p.timed() {
				break
			}
		}
		if p == nil || p.at >= hi || p.serial != o.serial || !p.timed() || p.granule > target {
			hi = mid
		} else {
			lo = p.at
		}
	}
	o.at, o.beginning = lo, lo == o.begin
	return nil
}

func (o *oggStream) next() ([]mediaSample, error) {
	for {
		p, err := o.page(o.at, o.size)
		if err != nil {
			return nil, err
		}
		if p == nil {
			o.at = o.size
			return nil, io.EOF
		}
		o.at = p.next
		if p.serial != o.serial {
			continue
		}
		var out []mediaSample
		var lengths []int64
		sum := int64(0)
		for _, b := range o.packets(p) {
			var n int64
			if o.track.Codec == "Opus" {
				n = opusLength(b)
			} else if o.track.Codec == "fLaC" {
				h, ok := flac.ParseHeader(b, &o.flac)
				if !ok {
					continue // more about the stream
				}
				n = int64(h.Block)
			} else if size := o.setup.block(b); size > 0 {
				if o.last > 0 {
					n = int64(o.last+size) / 4
				}
				first := o.last == 0
				o.last = size
				if n == 0 && !first {
					continue
				}
			} else {
				continue
			}
			out, lengths = append(out, mediaSample{track: o.track, key: true, data: b}), append(lengths, n)
			sum += n
		}
		if len(out) == 0 {
			continue
		}
		end := p.flags&4 != 0
		if !o.known {
			o.pos = 0
			if p.timed() && p.granule > sum && !(o.beginning && end) {
				o.pos = p.granule - sum
			}
			if o.beginning {
				o.skip += o.pos // it was cut from something longer
			}
		}
		o.known, o.beginning = true, false
		for i := range out {
			s := &out[i]
			s.decode = o.when(o.pos)
			s.show = s.decode
			o.pos += lengths[i]
			s.end = o.when(o.pos)
		}
		if p.timed() {
			if s := &out[len(out)-1]; end && p.granule < o.pos {
				s.end = max(s.decode, o.when(p.granule))
			}
			o.pos = max(o.pos, p.granule)
		}
		return out, nil
	}
}

// opusLength is how many samples at 48 kHz are in a packet.
func opusLength(p []byte) int64 {
	if len(p) == 0 {
		return 0
	}
	var frame int64
	switch c := p[0] >> 3; {
	case c < 12:
		frame = []int64{480, 960, 1920, 2880}[c&3]
	case c < 16:
		frame = []int64{480, 960}[c&1]
	default:
		frame = 120 << (c & 3)
	}
	switch p[0] & 3 {
	case 0:
		return frame
	case 1, 2:
		return 2 * frame
	}
	if len(p) < 2 {
		return 0
	}
	return min(frame*int64(p[1]&63), 5760)
}

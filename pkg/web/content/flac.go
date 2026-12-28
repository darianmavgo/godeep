package content

import (
	"bytes"
	"errors"
	"io"
	"sort"
	"time"

	"github.com/darianmavgo/puremedia/flac"
	"github.com/darianmavgo/puremedia/mp4"
)

type flacDecoder struct {
	d     flac.Decoder
	plain bool // the channels stay in the file's order
}

func (f *flacDecoder) Decode(b []byte) ([][]float32, error) {
	in, h, err := f.d.Decode(b)
	if err != nil {
		return nil, err
	}
	scale := 1 / float32(int64(1)<<(h.Bits-1))
	out := make([][]float32, len(in))
	for c, s := range in {
		out[c] = make([]float32, len(s))
		for i, v := range s {
			out[c][i] = float32(v) * scale
		}
	}
	if f.plain {
		return out, nil
	}
	return reorder(out, waveOrder(len(out))), nil
}

// isFLAC reports whether a file that begins with b is FLAC, maybe after a tag.
func isFLAC(b []byte) bool {
	return bytes.HasPrefix(b[min(id3Length(b), len(b)):], []byte(flac.Marker))
}

// flacStream reads a .flac file some frames at a time.
type flacStream struct {
	r     io.ReaderAt
	size  int64
	info  flac.Info
	track *mp4.Track
	begin int64 // the first frame
	at    int64 // the next one, or before it
	end   int64 // samples, once known
	seeks []flacSeek
}

// flacSeek is a place that the file tells.
type flacSeek struct{ sample, at int64 }

var errNoFLAC = errors.New("this FLAC file has no sound")

func openFLAC(b []byte) (*mp4.Track, []mediaSample, error) {
	f, err := newFLAC(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, nil, err
	}
	out, err := readAll(f)
	if err == nil && len(out) == 0 {
		err = errNoFLAC
	}
	return f.track, out, err
}

func newFLAC(r io.ReaderAt, size int64) (*flacStream, error) {
	f := &flacStream{r: r, size: size}
	head, err := f.read(0, 10)
	if err != nil {
		return nil, err
	}
	at := int64(id3Length(head))
	if head, err = f.read(at, 4); err != nil || string(head) != flac.Marker {
		return nil, errors.Join(errNoFLAC, err)
	}
	at += 4
	for last := false; !last; {
		if head, err = f.read(at, 4); err != nil || len(head) < 4 {
			return nil, errors.Join(errNoFLAC, err)
		}
		last = head[0]&0x80 != 0
		n := int(head[1])<<16 | int(head[2])<<8 | int(head[3])
		switch head[0] & 0x7f {
		case 0, 3:
			b, err := f.read(at+4, n)
			if err != nil {
				return nil, err
			}
			if head[0]&0x7f == 3 { // places, 18 bytes each
				for ; len(b) >= 18; b = b[18:] {
					s := flacSeek{int64(beUint(b[:8])), int64(beUint(b[8:16]))}
					if s.sample >= 0 && s.at >= 0 { // else it is left free
						f.seeks = append(f.seeks, s)
					}
				}
				break
			}
			if f.info, err = flac.ParseInfo(b); err != nil {
				return nil, err
			}
			f.track = &mp4.Track{Kind: "soun", Codec: "fLaC", Rate: f.info.Rate, Channels: f.info.Channels, Config: b}
		}
		at += 4 + int64(n)
	}
	if f.track == nil {
		return nil, errNoFLAC
	}
	f.begin, f.at, f.end = at, at, f.info.Samples
	if f.end == 0 { // the last frame tells
		for back := int64(64 << 10); ; back *= 4 {
			from := max(f.begin, size-back)
			b, err := f.read(from, int(size-from))
			if err != nil {
				return nil, err
			}
			for i := range b {
				if h, ok := flac.ParseHeader(b[i:], &f.info); ok && f.fits(h) {
					f.end = max(f.end, h.At+int64(h.Block))
				}
			}
			if f.end > 0 || from == f.begin || back > 16<<20 {
				break
			}
		}
	}
	return f, nil
}

func beUint(b []byte) (v uint64) {
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v
}

func (f *flacStream) fits(h flac.Header) bool {
	return h.Rate == f.info.Rate && h.Channels == f.info.Channels && h.Bits == f.info.Bits
}

// read returns n bytes, or what there is before the file's end.
func (f *flacStream) read(at int64, n int) ([]byte, error) {
	if at >= f.size {
		return nil, nil
	}
	b := make([]byte, min(int64(n), f.size-at))
	n, err := f.r.ReadAt(b, at)
	if err == io.EOF {
		err = nil
	}
	return b[:n], err
}

func (f *flacStream) tracks() []*mp4.Track  { return []*mp4.Track{f.track} }
func (f *flacStream) play([]*mp4.Track)     {}
func (f *flacStream) length() time.Duration { return f.when(f.end) }

func (f *flacStream) when(n int64) time.Duration {
	rate := int64(f.info.Rate)
	return time.Duration(n/rate)*time.Second + time.Duration(n%rate*int64(time.Second)/rate)
}

// seek goes to a frame at or before t: between the places that the file
// tells, by halves.
func (f *flacStream) seek(t time.Duration) error {
	want := int64(t.Seconds() * float64(f.info.Rate))
	lo, hi := f.begin, f.size
	i := sort.Search(len(f.seeks), func(i int) bool { return f.seeks[i].sample > want })
	if i > 0 && f.begin+f.seeks[i-1].at < f.size {
		lo = f.begin + f.seeks[i-1].at
	}
	if i < len(f.seeks) && f.begin+f.seeks[i].at > lo {
		hi = min(hi, f.begin+f.seeks[i].at)
	}
	for hi-lo > 32<<10 {
		mid := lo + (hi-lo)/2
		h, at, err := f.find(mid, hi)
		if err != nil {
			return err
		}
		if at < 0 || h.At > want {
			hi = mid
		} else {
			lo = at
		}
	}
	f.at = lo
	return nil
}

// find is the first frame that begins in [from, to), at -1 if there is none.
func (f *flacStream) find(from, to int64) (h flac.Header, at int64, err error) {
	for from < to {
		b, err := f.read(from, 64<<10)
		if err != nil {
			return h, -1, err
		}
		for i := range b {
			if from+int64(i) >= to {
				return h, -1, nil
			}
			h, ok := flac.ParseHeader(b[i:], &f.info)
			if !ok || !f.fits(h) {
				continue
			}
			if n, err := f.frame(from+int64(i), h); err != nil || n != nil {
				return h, from + int64(i), err
			}
		}
		from += int64(max(1, len(b)-flac.MaxHeader+1))
	}
	return h, -1, nil
}

// frame reads the frame with the header h at at. It ends where its checksum is
// right and the next one or the file's end follows. It is nil if it doesn't.
func (f *flacStream) frame(at int64, h flac.Header) ([]byte, error) {
	most := 64 + h.Block*h.Channels*(h.Bits+8)/8 // as numbers, and more
	for n := 32 << 10; ; n *= 4 {
		b, err := f.read(at, min(n, most)+flac.MaxHeader)
		if err != nil {
			return nil, err
		}
		whole := at+int64(len(b)) == f.size
		sum, from := uint16(0), 0
		for i := h.Size + 2; i+flac.MaxHeader <= len(b) || whole && i <= len(b); i++ {
			if i < len(b) && (b[i] != 0xff || i+1 < len(b) && b[i+1]&0xfe != 0xf8) {
				continue
			}
			if i < len(b) {
				if next, ok := flac.ParseHeader(b[i:], &f.info); !ok || next.At <= h.At {
					continue
				}
			}
			if sum, from = flac.Checksum(sum, b[from:i]), i; sum == 0 {
				return b[:i:i], nil
			}
		}
		if whole || n >= most {
			return nil, nil
		}
	}
}

func (f *flacStream) next() ([]mediaSample, error) {
	h, at, err := f.find(f.at, f.size)
	if err != nil {
		return nil, err
	}
	if at < 0 {
		return nil, io.EOF
	}
	b, err := f.frame(at, h)
	if err != nil {
		return nil, err
	}
	f.at = at + int64(len(b))
	from := f.when(h.At)
	return []mediaSample{{track: f.track, decode: from, show: from, end: f.when(h.At + int64(h.Block)), key: true, data: b}}, nil
}

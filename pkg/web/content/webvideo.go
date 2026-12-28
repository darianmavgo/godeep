package content

import (
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"image"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8/value"
	"github.com/darianmavgo/puremedia/yuv"
)

// The pictures of WebCodecs. webvideo.js is what scripts see, and has the
// samples of each VideoFrame. Here are the video decoders behind VideoDecoder,
// and what makes colours of samples.

//go:embed webvideo.js
var webvideoJS string

// videoName is what WebCodecs calls a kind of video, taken apart.
type videoName struct {
	codec   string // vp8, vp9, av1, avc, hevc or theora
	profile int
	depth   int   // of VP9
	chroma  int   // of VP9: 420, 422 or 444
	colors  []int // primaries, transfer, matrix and range (ISO/IEC 23091-2), nil: not said
}

var rec709 = []int{1, 1, 1, 0}

// parseVideoName follows media/base/video_codec_string_parsers.cc. ok is false
// for what Chromium calls unknown or ambiguous.
func parseVideoName(c string) (n videoName, ok bool) {
	f := strings.Split(c, ".")
	nums := make([]int, len(f))
	number := func(i int) bool {
		for _, r := range f[i] {
			if r < '0' || r > '9' {
				return false
			}
		}
		v, err := strconv.ParseInt(f[i], 10, 32)
		nums[i] = int(v)
		return err == nil
	}
	// colorsAt reads the colours, which begin at field i, each optional.
	colorsAt := func(i int) bool {
		n.colors = append([]int(nil), rec709...)
		for k, most := range []int{22, 18, 11, 1} {
			if i+k >= len(f) {
				break
			}
			v := nums[i+k]
			if v > most || k < 2 && (v == 0 || v == 3) || k == 0 && v > 12 && v != 22 || k == 2 && (v == 3 || v == 10) {
				return false
			}
			n.colors[k] = v
		}
		return true
	}
	switch f[0] {
	case "vp8":
		return videoName{codec: "vp8"}, c == "vp8" || c == "vp8.0"
	case "theora":
		return videoName{codec: "theora"}, c == "theora"
	case "vp09":
		if len(f) < 4 || len(f) > 9 {
			return n, false
		}
		for i := range f[1:] {
			if !number(i + 1) {
				return n, false
			}
		}
		n.codec, n.profile = "vp9", nums[1]
		level, depth := nums[2], nums[3]
		n.depth, n.chroma = depth, 420
		if n.profile&1 == 1 {
			n.chroma = 422
			if len(f) > 4 {
				n.chroma = [4]int{420, 420, 422, 444}[min(nums[4], 3)]
			}
		}
		return n, n.profile <= 3 && level >= 10 && level <= 62 && (level%10 <= 1 || level == 52 || level == 62) &&
			(depth == 8 || depth == 10 || depth == 12) && (len(f) < 5 || nums[4] <= 3) && colorsAt(5)
	case "av01":
		if len(f) < 4 || len(f) > 10 || len(f[2]) != 3 || !strings.ContainsAny(f[2][2:], "MH") {
			return n, false
		}
		f[2] = f[2][:2]
		for i := range f[1:] {
			if !number(i + 1) {
				return n, false
			}
		}
		n.codec, n.profile = "av1", nums[1]
		if len(f[1]) != 1 || n.profile > 2 || nums[2] > 31 || len(f[3]) != 2 || nums[3] != 8 && nums[3] != 10 && nums[3] != 12 {
			return n, false
		}
		if len(f) > 4 && (len(f[4]) != 1 || nums[4] > 1 || nums[4] == 1 && n.profile == 1) {
			return n, false
		}
		if len(f) > 5 {
			s := f[5]
			if len(s) != 3 || s[0] > '1' || s[1] > '1' || s[2] > '3' || (s[0] == '0' || s[1] == '0') && s[2] != '0' {
				return n, false
			}
		}
		for i := 6; i < len(f); i++ {
			if want := 2 - i/9; len(f[i]) != want {
				return n, false
			}
		}
		n.depth, n.chroma = nums[3], [3]int{420, 444, 422}[n.profile]
		if len(f) > 4 && nums[4] == 1 {
			n.chroma = 400
		}
		return n, colorsAt(6)
	case "avc1", "avc3":
		if len(f) != 2 || len(f[1]) != 6 {
			return n, false
		}
		v, err := strconv.ParseUint(f[1], 16, 32)
		switch v >> 16 {
		case 66, 77, 88, 100, 110, 122, 244, 118, 128:
		default:
			return n, false
		}
		level := v & 0xff
		return videoName{codec: "avc"}, err == nil && (level == 9 || level >= 10 && level <= 62 && level%10 <= 3 && level%10 <= level/10)
	case "hvc1", "hev1":
		return videoName{codec: "hevc"}, hevcName(f)
	}
	if dolbyName.MatchString(c) {
		return videoName{codec: "dolby"}, true
	}
	return n, false
}

// hevcName is whether the parts f of a name say a profile, a tier and a level
// of HEVC, by ISO/IEC 14496-15's annex E, as Chromium reads them.
func hevcName(f []string) bool {
	if len(f) < 4 || len(f) > 10 || f[1] == "" || f[3] == "" || f[3][0] != 'L' && f[3][0] != 'H' {
		return false
	}
	if c := f[1][0]; c >= 'A' && c <= 'C' {
		f = slices.Clone(f)
		f[1] = f[1][1:]
	}
	profile, err1 := strconv.ParseUint(f[1], 10, 32)
	fits, err2 := strconv.ParseUint(f[2], 16, 32)
	level, err3 := strconv.ParseUint(f[3][1:], 10, 32)
	if err1 != nil || err2 != nil || err3 != nil || profile > 31 || level > 255 || (profile == 0 || profile > 11) && fits&0xffe == 0 {
		return false
	}
	for _, b := range f[4:] {
		if v, err := strconv.ParseUint(b, 16, 32); err != nil || v > 255 {
			return false
		}
	}
	return true
}

var dolbyName = regexp.MustCompile(`^dv(h1|he|a1|av)\.0[0-9]\.(0[1-9]|1[0-3])$`)

// videoCodec is what decodes video of a name here: "software", "hardware" or
// "" for nothing. known is whether the name means one kind of video.
func (p *Page) videoCodec(c string) (by string, n videoName, known bool) {
	n, known = parseVideoName(c)
	switch {
	case !known || p.barred(c):
	case n.codec == "vp8", n.codec == "vp9", n.codec == "av1":
		by = "software"
	case n.codec == "avc" && p.videoDecoder != nil:
		by = "hardware"
	}
	return by, n, known
}

// isKeyChunk is whether b begins with a key picture. Of codecs that it doesn't
// know it takes that for granted.
func isKeyChunk(codec string, b []byte) bool {
	switch codec {
	case "vp8":
		return len(b) >= 10 && b[0]&1 == 0 && b[3] == 0x9d && b[4] == 1 && b[5] == 0x2a &&
			binary.LittleEndian.Uint16(b[6:])&0x3fff != 0 && binary.LittleEndian.Uint16(b[8:])&0x3fff != 0
	case "vp9":
		if len(b) < 5 || b[0]>>6 != 2 {
			return false
		}
		at := 4 // after the marker and the profile
		if b[0]>>4&3 == 3 {
			at++
		}
		bit := func(i int) byte { return b[i/8] >> (7 - i%8) & 1 }
		if bit(at) == 1 || bit(at+1) == 1 { // shows an old one; not a key picture
			return false
		}
		sync := uint64(b[0])<<32 | uint64(binary.BigEndian.Uint32(b[1:]))
		return sync>>(40-(at+4)-24)&0xffffff == 0x498342
	case "av1":
		return isAV1Key(b)
	}
	return true
}

// isAV1Key looks for the first picture's header among the units of b.
func isAV1Key(b []byte) bool {
	reduced, sequence := false, false
	for len(b) > 0 {
		h := b[0]
		b = b[1:]
		if h&0x80 != 0 {
			return false
		}
		if h&4 != 0 { // an extension
			if len(b) == 0 {
				return false
			}
			b = b[1:]
		}
		size := len(b)
		if h&2 != 0 {
			v, n := binary.Uvarint(b)
			if n <= 0 || v > uint64(len(b)-n) {
				return false
			}
			b, size = b[n:], int(v)
		}
		unit := b[:size]
		b = b[size:]
		switch h >> 3 & 15 {
		case 1: // the sequence's
			if len(unit) == 0 {
				return false
			}
			sequence, reduced = true, unit[0]&8 != 0
		case 3, 6: // a picture's
			return sequence && len(unit) > 0 && (reduced || unit[0]>>5 == 0)
		}
	}
	return false
}

// openRawVideo opens the decoder for c. say sends what comes out to scripts.
func (p *Page) openRawVideo(c codecConfig, say func(...any)) (*rawVideo, error) {
	by, n, _ := p.videoCodec(c.codec)
	r := &rawVideo{}
	show := func(im *yuv.Image) error {
		colors := []int{2, 2, int(im.Matrix), 0}
		switch d := r.d.(type) {
		case *av1Decoder:
			colors[0], colors[1] = d.primaries, d.transfer
		case *vp8Decoder: // which doesn't say
			colors[2] = 2
		}
		if im.Full {
			colors[3] = 1
		}
		w, h := im.Width, im.Height // of the memory that Chromium's decoders use
		switch n.codec {
		case "vp8":
			w, h = (w+1)&^1, (h+1)&^1
		case "vp9": // libvpx has a border of 32 around whole blocks of 8
			w = ((w+7)&^7 + 2*32 + 31) &^ 31
		}
		format, b, err := planar(im, w, h)
		if err == nil {
			say("output", im.At.Microseconds(), format, b, w, h, im.Width, im.Height, colors[0], colors[1], colors[2], colors[3])
		}
		return err
	}
	switch {
	case by == "hardware":
		var err error
		if r.d, err = p.videoDecoder(&mp4.Track{Kind: "vide", Codec: "avc1", Config: c.description}, show); err != nil {
			return nil, errNoDecoder
		}
	case by == "":
		return nil, errNoDecoder
	case n.codec == "vp8":
		r.d = &vp8Decoder{show: show}
	case n.codec == "vp9":
		r.helpers = startDrawers(p.spawn)
		d := newVP9Decoder(r.helpers.strips, show)
		d.deep, r.d = true, d
	case n.codec == "av1":
		d := newAV1Decoder(show)
		d.deep, r.d = true, d
	}
	if p.mediaLog != nil {
		p.mediaLog("a page's VideoDecoder decodes " + c.codec + " in " + by)
	}
	return r, nil
}

var errNoDecoder = errors.New("video: no decoder for it")

// rawVideo decodes video for WebCodecs.
type rawVideo struct {
	d       VideoDecoder
	helpers *drawers
}

func (r *rawVideo) decode(ctx context.Context, j codecJob) error {
	if len(j.data) == 0 {
		return errors.New("video: an empty chunk")
	}
	return r.d.DecodeAt(ctx, j.data, time.Duration(j.n)*time.Microsecond)
}

func (r *rawVideo) flush(ctx context.Context) error { return r.d.Flush(ctx) }

func (r *rawVideo) close() {
	if r.d != nil {
		r.d.Close()
	}
	if r.helpers != nil {
		r.helpers.stop()
	}
}

// planar is a copy of im with its chroma in two planes, at the top left of a
// picture of codedW and codedH, and the format that WebCodecs calls it.
func planar(im *yuv.Image, codedW, codedH int) (format string, out []byte, err error) {
	w, h, size := im.Width, im.Height, 1
	if im.Depth > 8 {
		size = 2
	}
	stride, cw, ch := im.ChromaStride(), im.ChromaColumns(), im.ChromaRows()
	if w <= 0 || h <= 0 || codedW < w || codedH < h || im.Stride < size*w || len(im.Y) < im.Stride*(h-1)+size*w || stride < 2*size*cw || len(im.CbCr) < stride*(ch-1)+2*size*cw {
		return "", nil, errors.New("video: a picture without all its samples")
	}
	format, codedCW, codedCH, again := "I420", (codedW+1)/2, (codedH+1)/2, 1
	switch {
	case im.Wide: // 4:4:0 has no name, so its rows are there twice
		if format, codedCW, codedCH = "I444", codedW, codedH; !im.Tall {
			again = 2
		}
	case im.Tall:
		format, codedCH = "I422", codedH
	}
	if size == 2 {
		format += "P" + strconv.Itoa(im.Depth)
	}
	out = make([]byte, size*(codedW*codedH+2*codedCW*codedCH))
	// take copies the samples from in, step apart, whose value is in the upper bits.
	take := func(to, in []byte, n, step int) {
		if size == 1 {
			for x := range n {
				to[x] = in[x*step]
			}
			return
		}
		for x := range n {
			binary.LittleEndian.PutUint16(to[2*x:], binary.LittleEndian.Uint16(in[2*x*step:])>>(16-im.Depth))
		}
	}
	for y := range h {
		in, to := im.Y[y*im.Stride:], out[y*codedW*size:][:w*size]
		if size == 1 {
			copy(to, in)
		} else {
			take(to, in, w, 1)
		}
	}
	cb := out[size*codedW*codedH:]
	cr := cb[size*codedCW*codedCH:]
	for y := range min(ch*again, codedCH) {
		in := im.CbCr[y/again*stride:]
		take(cb[y*codedCW*size:], in, cw, 2)
		take(cr[y*codedCW*size:], in[size:], cw, 2)
	}
	return format, out, nil
}

// frameSamples are a VideoFrame's, or the rectangle r of them.
type frameSamples struct {
	format string
	b      []byte
	planes [][2]int // offset and stride
	r      image.Rectangle
	matrix string
	full   bool
}

// samplesFrom reads what webvideo.js's colorArgs made.
func samplesFrom(a []value.Value) (s frameSamples, ok bool) {
	if len(a) < 10 || len(a)%2 != 0 {
		return s, false
	}
	num := func(i int) int { return int(a[i].ToNumber()) }
	s = frameSamples{format: a[0].Str(), b: bufferBytes(a[1]), matrix: a[2].Str(), full: a[3].ToNumber() == 1}
	s.r = image.Rect(num(4), num(5), num(4)+num(6), num(5)+num(7))
	for i := 8; i < len(a); i += 2 {
		s.planes = append(s.planes, [2]int{num(i), num(i + 1)})
	}
	return s, true
}

// colorMatrix is how samples become colours, in 1/64: libyuv's numbers, which
// Chromium uses.
type colorMatrix struct{ yg, yb, ub, ug, vg, vr int32 }

func matrixFor(name string, full bool) colorMatrix {
	switch {
	case name == "bt709" && full:
		return colorMatrix{16320, 32, 119, 12, 30, 101}
	case name == "bt709":
		return colorMatrix{18997, -1160, 128, 14, 34, 115}
	case name == "bt2020-ncl" && full:
		return colorMatrix{16320, 32, 120, 11, 37, 94}
	case name == "bt2020-ncl":
		return colorMatrix{19003, -1160, 128, 12, 42, 107}
	case (name == "bt470bg" || name == "smpte170m") && full:
		return colorMatrix{16320, 32, 113, 22, 46, 90}
	}
	return colorMatrix{18997, -1160, 128, 25, 52, 102}
}

// picture is s as red, green, blue and alpha, which the colours are multiplied
// with if premultiplied. It is nil if samples are missing.
func (s frameSamples) picture(premultiplied bool) *image.RGBA {
	w, h := s.r.Dx(), s.r.Dy()
	if s.r.Min.X < 0 || s.r.Min.Y < 0 || w <= 0 || h <= 0 || w > 1<<15 || h > 1<<15 {
		return nil
	}
	base, depth, alpha := s.format, 8, false
	x2, y2 := 1, 1 // pixels for a chroma sample
	rgb := false
	switch s.format {
	case "RGBA", "RGBX", "BGRA", "BGRX":
		rgb, alpha = true, s.format[3] == 'A'
	case "NV12":
		x2, y2 = 2, 2
	default:
		if i := strings.IndexByte(base, 'P'); i > 0 {
			depth, _ = strconv.Atoi(base[i+1:])
			if depth != 10 && depth != 12 {
				return nil
			}
			base = base[:i]
		}
		base, alpha = strings.CutSuffix(base, "A")
		switch base {
		case "I420":
			x2, y2 = 2, 2
		case "I422":
			x2 = 2
		case "I444":
		default:
			return nil
		}
	}
	size := (depth + 7) / 8
	// row is the line y of plane i, whose samples have so many bytes.
	row := func(i, x, y, n, bytes int) []byte {
		if i >= len(s.planes) {
			return nil
		}
		from := s.planes[i][0] + y*s.planes[i][1] + x*bytes
		if from < 0 || from > len(s.b)-n*bytes {
			return nil
		}
		return s.b[from:][:n*bytes]
	}
	sample := func(line []byte, i int) int32 {
		if size == 1 {
			return int32(line[i])
		}
		return min(int32(binary.LittleEndian.Uint16(line[2*i:])), 1<<depth-1)
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	m := matrixFor(s.matrix, s.full)
	cx, cw := s.r.Min.X/x2, (w+x2-1)/x2
	for y := range h {
		to, sy := out.Pix[y*out.Stride:][:4*w], s.r.Min.Y+y
		if rgb {
			in := row(0, s.r.Min.X, sy, w, 4)
			if in == nil {
				return nil
			}
			copy(to, in)
			for i := 0; i < len(to); i += 4 {
				if s.format[0] == 'B' {
					to[i], to[i+2] = to[i+2], to[i]
				}
				if !alpha {
					to[i+3] = 255
				}
			}
		} else {
			luma := row(0, s.r.Min.X, sy, w, size)
			var cb, cr, see []byte
			if s.format == "NV12" {
				cb = row(1, cx, sy/y2, cw, 2)
			} else {
				cb, cr = row(1, cx, sy/y2, cw, size), row(2, cx, sy/y2, cw, size)
			}
			if alpha {
				see = row(3, s.r.Min.X, sy, w, size)
			}
			if luma == nil || cb == nil || cr == nil && s.format != "NV12" || alpha && see == nil {
				return nil
			}
			for x := range w {
				var u, v int32
				if cr == nil {
					u, v = int32(cb[x/x2*2]), int32(cb[x/x2*2+1])
				} else {
					u, v = sample(cb, x/x2)>>(depth-8), sample(cr, x/x2)>>(depth-8)
				}
				l := uint32(sample(luma, x))
				if s.matrix == "rgb" { // green, blue and red
					p := to[4*x:][:4]
					p[0], p[1], p[2], p[3] = s.level(v), s.level(int32(l>>(depth-8))), s.level(u), 255
					if alpha {
						p[3] = byte(sample(see, x) >> (depth - 8))
					}
					continue
				}
				// 16 bits, the lowest again from the top
				l = l<<(16-depth) | l>>(2*depth-16)
				c := int32(l*uint32(m.yg)>>16) + m.yb
				u, v = u-128, v-128
				p := to[4*x:][:4]
				p[0], p[1], p[2], p[3] = level(c+v*m.vr), level(c-u*m.ug-v*m.vg), level(c+u*m.ub), 255
				if alpha {
					p[3] = byte(sample(see, x) >> (depth - 8))
				}
			}
		}
		if premultiplied && alpha {
			for i := 0; i < len(to); i += 4 {
				if a := uint32(to[i+3]); a != 255 {
					for k := range 3 {
						to[i+k] = byte((uint32(to[i+k])*a + 127) / 255)
					}
				}
			}
		}
	}
	return out
}

// level is the colour of a sample that is one.
func (s frameSamples) level(v int32) byte {
	if s.full {
		return byte(v)
	}
	return byte(min(max((v-16)*255+109, 0)/219, 255))
}

func level(v int32) byte { return byte(min(max(v>>6, 0), 255)) }

// videoCall is codecCall for the pictures.
func (p *Page) videoCall(what string, args []value.Value) value.Value {
	none, iso := value.Undefined(), p.Runtime.V8()
	array := func(v ...value.Value) value.Value { return value.FromArray(value.NewArray(v, iso.ArrayProto())) }
	switch what {
	case "video": // [name] -> [by, primaries, transfer, matrix, range], or nothing
		by, n, known := p.videoCodec(args[0].Str())
		if !known {
			return none
		}
		out := []value.Value{value.FromString(by)}
		for _, v := range n.colors {
			out = append(out, value.FromNumber(float64(v)))
		}
		return array(out...)
	case "encoder": // [name] -> the kind of video that means, "" if not one, whether it can be written, and its profile, depth and chroma
		_, n, known := p.videoCodec(args[0].Str())
		if !known {
			n.codec = ""
		}
		return array(value.FromString(n.codec), value.FromBool((n.codec == "vp8" || n.codec == "vp9" || n.codec == "av1") && !p.barred(args[0].Str())),
			value.FromNumber(float64(n.profile)), value.FromNumber(float64(n.depth)), value.FromNumber(float64(n.chroma)))
	case "key": // [name, bytes]
		if len(args) > 1 {
			n, _ := parseVideoName(args[0].Str())
			return value.FromBool(isKeyChunk(n.codec, bufferBytes(args[1])))
		}
	case "picture": // [samples] -> a bitmap's id
		if s, ok := samplesFrom(args); ok {
			if img := s.picture(true); img != nil {
				return value.FromNumber(float64(p.Runtime.AddPicture(img)))
			}
		}
		return value.FromNumber(0)
	case "pixels": // [kind, id] -> [BGRA, width, height, solid], false if scripts may not
		if len(args) < 2 {
			return none
		}
		pix, size, solid, readable := p.Runtime.Pixels(args[0].Str(), int(args[1].ToNumber()))
		if !readable {
			return value.FromBool(false)
		}
		if pix == nil {
			return none
		}
		return array(iso.NewArrayBuffer(pix), value.FromNumber(float64(size.X)), value.FromNumber(float64(size.Y)), value.FromBool(solid))
	case "colors": // [format, whether Display P3, samples] -> pixels in that format
		if len(args) < 2 {
			return none
		}
		s, ok := samplesFrom(args[2:])
		if !ok {
			return none
		}
		img := s.picture(false)
		if img == nil {
			return none
		}
		if args[1].ToNumber() == 1 {
			js.ToP3(img.Pix)
		}
		if args[0].Str()[:1] == "B" {
			for i := 0; i+3 < len(img.Pix); i += 4 {
				img.Pix[i], img.Pix[i+2] = img.Pix[i+2], img.Pix[i]
			}
		}
		return iso.NewArrayBuffer(img.Pix)
	}
	return none
}

package skia

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/color"
	"io"
	"math"
	"sync"

	"godeep/pkg/jxl"
)

// Pictures can say what their numbers mean, in an ICC profile. Those that
// describe a screen (three curves and a matrix, or one curve for gray) are
// followed here, and the picture becomes sRGB, which is what is painted.

const maxICC = 4 << 20

// iccOf is the profile in a JPEG, PNG, WebP or JPEG XL file, or nil.
func iccOf(b []byte) []byte {
	switch {
	case jxl.Is(b):
		c, _ := jxl.Read(b)
		return c.ICC
	case len(b) > 3 && b[0] == 0xff && b[1] == 0xd8:
		return iccOfJPEG(b)
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		for i := 8; i+12 <= len(b); {
			n := int(binary.BigEndian.Uint32(b[i:]))
			if n < 0 || n > len(b)-i-12 {
				return nil
			}
			switch data := b[i+8 : i+8+n]; string(b[i+4 : i+8]) {
			case "sRGB", "IDAT", "IEND":
				return nil
			case "iCCP":
				at := bytes.IndexByte(data, 0)
				if at < 0 || at+2 > len(data) {
					return nil
				}
				z, err := zlib.NewReader(bytes.NewReader(data[at+2:]))
				if err != nil {
					return nil
				}
				defer z.Close()
				out, err := io.ReadAll(io.LimitReader(z, maxICC))
				if err != nil {
					return nil
				}
				return out
			}
			i += n + 12
		}
	case len(b) > 30 && string(b[:4]) == "RIFF" && string(b[8:16]) == "WEBPVP8X":
		for i := 12; i+8 <= len(b); {
			n := int(binary.LittleEndian.Uint32(b[i+4:]))
			if n < 0 || n > len(b)-i-8 {
				return nil
			}
			if string(b[i:i+4]) == "ICCP" {
				return b[i+8 : i+8+n]
			}
			i += 8 + n + n&1
		}
	}
	return nil
}

func iccOfJPEG(b []byte) []byte {
	const name = "ICC_PROFILE\x00"
	var parts [256][]byte
	count := 0
	for i := 2; i+4 <= len(b) && b[i] == 0xff; {
		m := b[i+1]
		if m == 0xff {
			i++
			continue
		}
		if m == 0xda || m == 0xd9 {
			break
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			return nil
		}
		if data := b[i+4 : i+2+n]; m == 0xe2 && len(data) > len(name)+2 && string(data[:len(name)]) == name {
			parts[data[len(name)]] = data[len(name)+2:]
			count = int(data[len(name)+1])
		}
		i += 2 + n
	}
	var out []byte
	for i := 1; i <= count; i++ {
		if parts[i] == nil {
			return nil
		}
		out = append(out, parts[i]...)
	}
	return out
}

// toSRGB is what a profile makes of the values of a picture.
type toSRGB struct {
	curve [3][256]float32
	m     [9]float32 // from the light of the picture's red, green and blue to that of sRGB
	gray  bool
}

// fromD50 is from XYZ, as profiles have it, to the light of sRGB.
var fromD50 = [9]float64{3.1341359, -1.6172864, -0.4906622, -0.9787955, 1.9162544, 0.0334427, 0.0719554, -0.2289769, 1.4053860}

func parseICC(b []byte) *toSRGB {
	if len(b) < 132 || string(b[36:40]) != "acsp" || string(b[20:24]) != "XYZ " {
		return nil
	}
	tag := func(name string) []byte {
		n := int(binary.BigEndian.Uint32(b[128:]))
		for i := 0; i < min(n, 200) && 132+12*i+12 <= len(b); i++ {
			t := b[132+12*i:]
			if string(t[:4]) == name {
				at, size := int(binary.BigEndian.Uint32(t[4:])), int(binary.BigEndian.Uint32(t[8:]))
				if at < 0 || size < 8 || at > len(b) || size > len(b)-at {
					return nil
				}
				return b[at : at+size]
			}
		}
		return nil
	}
	t := &toSRGB{}
	switch string(b[16:20]) {
	case "GRAY":
		t.gray = true
		if !iccCurve(tag("kTRC"), &t.curve[0]) {
			return nil
		}
	case "RGB ":
		if tag("A2B0") != nil { // it has tables that say more than the matrix
			return nil
		}
		var in [9]float64
		for i, c := range [3]string{"r", "g", "b"} {
			xyz := tag(c + "XYZ")
			if len(xyz) < 20 || !iccCurve(tag(c+"TRC"), &t.curve[i]) {
				return nil
			}
			for j := range 3 {
				in[3*j+i] = s15(xyz[8+4*j:])
			}
		}
		for i := range 3 {
			for j := range 3 {
				for k := range 3 {
					t.m[3*i+j] += float32(fromD50[3*i+k] * in[3*k+j])
				}
			}
		}
	default:
		return nil
	}
	return t
}

func s15(b []byte) float64 { return float64(int32(binary.BigEndian.Uint32(b))) / 65536 }

// iccCurve reads a curve: how much light each value is.
func iccCurve(b []byte, out *[256]float32) bool {
	if len(b) < 12 {
		return false
	}
	var f func(x float64) float64
	switch string(b[:4]) {
	case "curv":
		n := int(binary.BigEndian.Uint32(b[8:]))
		if n < 0 || n > (len(b)-12)/2 {
			return false
		}
		at := func(i int) float64 { return float64(binary.BigEndian.Uint16(b[12+2*i:])) }
		switch n {
		case 0:
			f = func(x float64) float64 { return x }
		case 1:
			f = func(x float64) float64 { return math.Pow(x, at(0)/256) }
		default:
			f = func(x float64) float64 {
				x *= float64(n - 1)
				i := min(int(x), n-2)
				return (at(i) + (at(i+1)-at(i))*(x-float64(i))) / 65535
			}
		}
	case "para":
		kind := int(binary.BigEndian.Uint16(b[8:]))
		counts := [5]int{1, 3, 4, 5, 7}
		if kind > 4 || len(b) < 12+4*counts[kind] {
			return false
		}
		var v [7]float64
		for i := range counts[kind] {
			v[i] = s15(b[12+4*i:])
		}
		g, a, bb, c, d, e, ff := v[0], v[1], v[2], v[3], v[4], v[5], v[6]
		switch kind {
		case 0:
			a, bb, c, d = 1, 0, 0, 0
		case 1, 2:
			if a == 0 {
				return false
			}
			e, ff, c, d = c, c, 0, -bb/a
		case 3:
			e, ff = 0, 0
		}
		f = func(x float64) float64 {
			if x >= d {
				return math.Pow(max(a*x+bb, 0), g) + e
			}
			return c*x + ff
		}
	default:
		return false
	}
	for i := range out {
		v := f(float64(i) / 255)
		if math.IsNaN(v) {
			return false
		}
		out[i] = float32(min(max(v, 0), 1))
	}
	return true
}

// encoded is the sRGB value of light, in 65535ths.
var encoded = sync.OnceValue(func() *[65536]uint8 {
	t := new([65536]uint8)
	for i := range t {
		v := float64(i) / 65535
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		t[i] = uint8(v*255 + 0.5)
	}
	return t
})

func (t *toSRGB) of(r, g, b uint8, enc *[65536]uint8) (uint8, uint8, uint8) {
	at := func(v float32) uint8 { return enc[int(min(max(v, 0), 1)*65535+0.5)] }
	if t.gray {
		return at(t.curve[0][r]), at(t.curve[0][g]), at(t.curve[0][b])
	}
	x, y, z, m := t.curve[0][r], t.curve[1][g], t.curve[2][b], &t.m
	return at(m[0]*x + m[1]*y + m[2]*z), at(m[3]*x + m[4]*y + m[5]*z), at(m[6]*x + m[7]*y + m[8]*z)
}

// plain reports whether t changes next to nothing: most profiles are of sRGB.
func (t *toSRGB) plain() bool {
	enc := encoded()
	off := func(a uint8, b int) bool { return int(a) > b+1 || b > int(a)+1 }
	for r := 0; r < 256; r += 51 {
		for g := 0; g < 256; g += 51 {
			for b := 0; b < 256; b += 51 {
				if t.gray && (g != r || b != r) {
					continue
				}
				if x, y, z := t.of(uint8(r), uint8(g), uint8(b), enc); off(x, r) || off(y, g) || off(z, b) {
					return false
				}
			}
		}
	}
	return true
}

// inSRGB is img in sRGB, if the file it is from says that it isn't.
func inSRGB(img image.Image, file []byte) image.Image {
	switch img.(type) {
	case *image.CMYK, *image.Paletted, nil:
		return img
	}
	icc := iccOf(file)
	if icc == nil {
		return img
	}
	t := parseICC(icc)
	if t == nil || t.plain() {
		return img
	}
	switch img.(type) {
	case *image.Gray, *image.Gray16:
		if !t.gray {
			return img
		}
	default:
		if t.gray {
			return img
		}
	}
	enc, r := encoded(), img.Bounds()
	out := image.NewNRGBA(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := out.Pix[out.PixOffset(r.Min.X, y):]
		switch src := img.(type) {
		case *image.YCbCr:
			for x := range r.Dx() {
				yi, ci := src.YOffset(r.Min.X+x, y), src.COffset(r.Min.X+x, y)
				cr, cg, cb := color.YCbCrToRGB(src.Y[yi], src.Cb[ci], src.Cr[ci])
				cr, cg, cb = t.of(cr, cg, cb, enc)
				p := row[4*x:][:4:4]
				p[0], p[1], p[2], p[3] = cr, cg, cb, 255
			}
		default:
			for x := range r.Dx() {
				c := color.NRGBAModel.Convert(img.At(r.Min.X+x, y)).(color.NRGBA)
				p := row[4*x:][:4:4]
				p[0], p[1], p[2] = t.of(c.R, c.G, c.B, enc)
				p[3] = c.A
			}
		}
	}
	return out
}

package pic

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"

	"godeep/pkg/jxl"
)

// Turned is how the picture of the file b has to be turned before it is shown,
// as EXIF counts: 1 is not at all, up to 8. Like Chromium it goes by the EXIF
// data of a JPEG, that of a PNG if it comes before the pixels, and the boxes
// irot and imir of an AVIF file. A JPEG XL file has it with the size.
func Turned(b []byte) int {
	switch {
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		for i := 2; i+4 <= len(b) && b[i] == 0xff; {
			kind := b[i+1]
			if kind == 0xff { // filling
				i++
				continue
			}
			n := int(binary.BigEndian.Uint16(b[i+2:]))
			if kind == 0xda || n < 2 || i+2+n > len(b) {
				break
			}
			if data, ok := bytes.CutPrefix(b[i+4:i+2+n], []byte("Exif\x00")); ok && kind == 0xe1 && len(data) > 0 {
				return exifTurn(data[1:])
			}
			i += 2 + n
		}
	case bytes.HasPrefix(b, []byte(pngStart)):
		for i := len(pngStart); i+8 <= len(b); {
			n, name := int(binary.BigEndian.Uint32(b[i:])), string(b[i+4:i+8])
			if name == "IDAT" || n < 0 || n > len(b)-i-8 {
				break
			}
			if name == "eXIf" {
				return exifTurn(b[i+8:][:n])
			}
			i += n + 12
		}
	case len(b) > 12 && string(b[4:8]) == "ftyp":
		return avifTurn(b)
	case jxl.Is(b):
		if c, err := jxl.Read(b); err == nil {
			return c.Turn
		}
	}
	return 1
}

// exifTurn reads the orientation from the first directory of a TIFF file.
func exifTurn(b []byte) int {
	if len(b) < 8 {
		return 1
	}
	var o binary.ByteOrder = binary.LittleEndian
	switch string(b[:4]) {
	case "II*\x00":
	case "MM\x00*":
		o = binary.BigEndian
	default:
		return 1
	}
	at := uint64(o.Uint32(b[4:]))
	if at+2 > uint64(len(b)) {
		return 1
	}
	b = b[at:]
	n := int(o.Uint16(b))
	for b = b[2:]; n > 0 && len(b) >= 12; n, b = n-1, b[12:] {
		if o.Uint16(b) != 0x112 {
			continue
		}
		if v := int(o.Uint16(b[8:])); o.Uint16(b[2:]) == 3 && o.Uint32(b[4:]) == 1 && v >= 1 && v <= 8 {
			return v
		}
		break
	}
	return 1
}

// avifTurn goes by the first irot and imir among the properties of the file:
// those of its picture, which its transparency has too.
func avifTurn(b []byte) int {
	for _, name := range []string{"meta", "iprp", "ipco"} {
		b = isoBox(b, name)
		if name == "meta" { // it has a version first
			b = b[min(4, len(b)):]
		}
	}
	angle, axis := 0, -1
	if v := isoBox(b, "irot"); len(v) > 0 {
		angle = int(v[0] & 3)
	}
	if v := isoBox(b, "imir"); len(v) > 0 {
		axis = int(v[0] & 1)
	}
	return [3][4]int{{1, 8, 3, 6}, {4, 5, 2, 7}, {2, 7, 4, 5}}[axis+1][angle]
}

// isoBox is what the first box of that name in b has, nil if there is none.
func isoBox(b []byte, name string) []byte {
	for len(b) >= 8 {
		n, head := uint64(binary.BigEndian.Uint32(b)), uint64(8)
		if n == 1 && len(b) >= 16 {
			n, head = binary.BigEndian.Uint64(b[8:]), 16
		} else if n == 0 {
			n = uint64(len(b))
		}
		if n < head || n > uint64(len(b)) {
			return nil
		}
		if string(b[4:8]) == name {
			return b[head:n]
		}
		b = b[n:]
	}
	return nil
}

// walk is how to go through w x h samples to have them turned: where the first
// one is, and the way to the next one in a line and to the next line.
func walk(turn, w, h, bytes, stride int) (at, right, down int) {
	x, y := bytes, stride
	endX, endY := (w-1)*x, (h-1)*y
	switch turn {
	case 2:
		return endX, -x, y
	case 3:
		return endX + endY, -x, -y
	case 4:
		return endY, x, -y
	case 5:
		return 0, y, x
	case 6:
		return endY, -y, x
	case 7:
		return endX + endY, -y, -x
	case 8:
		return endX, y, -x
	}
	return 0, x, y
}

// Turn is img turned as Turned says.
func Turn(img image.Image, turn int) image.Image {
	if img == nil || turn < 2 || turn > 8 {
		return img
	}
	r := img.Bounds()
	w, h := r.Dx(), r.Dy()
	to := image.Rect(0, 0, w, h)
	if turn >= 5 {
		to = image.Rect(0, 0, h, w)
	}
	if w <= 0 || h <= 0 {
		return img
	}
	// plane turns w x h samples of one byte.
	plane := func(dst []byte, step int, src []byte, stride, w, h int) {
		at, right, down := walk(turn, w, h, 1, stride)
		if turn >= 5 {
			w, h = h, w
		}
		for y := range h {
			row, from := dst[y*step:][:w], at+y*down
			for x := range row {
				row[x] = src[from]
				from += right
			}
		}
	}
	four := func(dst, src []byte, stride int) {
		at, right, down := walk(turn, w, h, 4, stride)
		for y := range to.Max.Y {
			row, from := dst[4*y*to.Max.X:][:4*to.Max.X], at+y*down
			for x := 0; x < len(row); x += 4 {
				copy(row[x:x+4], src[from:from+4])
				from += right
			}
		}
	}
	switch src := img.(type) {
	case *image.NRGBA:
		dst := image.NewNRGBA(to)
		four(dst.Pix, src.Pix[src.PixOffset(r.Min.X, r.Min.Y):], src.Stride)
		return dst
	case *image.RGBA:
		dst := image.NewRGBA(to)
		four(dst.Pix, src.Pix[src.PixOffset(r.Min.X, r.Min.Y):], src.Stride)
		return dst
	case *image.Gray:
		dst := image.NewGray(to)
		plane(dst.Pix, dst.Stride, src.Pix[src.PixOffset(r.Min.X, r.Min.Y):], src.Stride, w, h)
		return dst
	case *image.Paletted:
		dst := image.NewPaletted(to, src.Palette)
		plane(dst.Pix, dst.Stride, src.Pix[src.PixOffset(r.Min.X, r.Min.Y):], src.Stride, w, h)
		return dst
	case *image.YCbCr:
		// The samples can only move as they are if each stays with its pixels.
		ratio, x2, y2 := src.SubsampleRatio, 1, 1
		switch ratio {
		case image.YCbCrSubsampleRatio420:
			x2, y2 = 2, 2
		case image.YCbCrSubsampleRatio422:
			x2 = 2
			if turn >= 5 {
				ratio = image.YCbCrSubsampleRatio440
			}
		case image.YCbCrSubsampleRatio440:
			y2 = 2
			if turn >= 5 {
				ratio = image.YCbCrSubsampleRatio422
			}
		case image.YCbCrSubsampleRatio444:
		default:
			x2 = 0
		}
		if x2 == 0 || r.Min.X%x2 != 0 || r.Min.Y%y2 != 0 || w%x2 != 0 || h%y2 != 0 {
			break
		}
		dst := image.NewYCbCr(to, ratio)
		c := src.COffset(r.Min.X, r.Min.Y)
		plane(dst.Y, dst.YStride, src.Y[src.YOffset(r.Min.X, r.Min.Y):], src.YStride, w, h)
		plane(dst.Cb, dst.CStride, src.Cb[c:], src.CStride, w/x2, h/y2)
		plane(dst.Cr, dst.CStride, src.Cr[c:], src.CStride, w/x2, h/y2)
		return dst
	}
	dst := image.NewNRGBA(to)
	at, right, down := walk(turn, w, h, 1, w)
	for y := range to.Max.Y {
		for x := range to.Max.X {
			from := at + y*down + x*right
			dst.SetNRGBA(x, y, color.NRGBAModel.Convert(img.At(r.Min.X+from%w, r.Min.Y+from/w)).(color.NRGBA))
		}
	}
	return dst
}

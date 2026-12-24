package skia

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// icoFile puts pictures, each a PNG or a bitmap, in an icon.
func icoFile(sizes []int, bits []int, data ...[]byte) []byte {
	var b bytes.Buffer
	put := func(v ...any) {
		for _, x := range v {
			binary.Write(&b, binary.LittleEndian, x)
		}
	}
	put(uint16(0), uint16(1), uint16(len(data)))
	at := 6 + 16*len(data)
	for i, d := range data {
		put(uint8(sizes[i]), uint8(sizes[i]), uint8(0), uint8(0), uint16(1), uint16(bits[i]), uint32(len(d)), uint32(at))
		at += len(d)
	}
	for _, d := range data {
		b.Write(d)
	}
	return b.Bytes()
}

// dib is a bitmap of two by two pixels, with what follows its header.
func dib(bits int, rest ...byte) []byte {
	var b bytes.Buffer
	for _, x := range []any{uint32(40), int32(2), int32(4), uint16(1), uint16(bits), [6]uint32{}} {
		binary.Write(&b, binary.LittleEndian, x)
	}
	return append(b.Bytes(), rest...)
}

func TestDecodeICO(t *testing.T) {
	red, blue, clear := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255}, color.NRGBA{}
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i, c := range []color.NRGBA{red, blue, blue, clear} {
		src.SetNRGBA(i%2, i/2, c)
	}
	var pic bytes.Buffer
	if err := png.Encode(&pic, src); err != nil {
		t.Fatal(err)
	}
	// The last pixel is masked out. Rows go from the bottom up.
	mask := []byte{0x40, 0, 0, 0, 0, 0, 0, 0}
	bits24 := append([]byte{255, 0, 0, 0, 0, 0, 0, 0, 0, 0, 255, 255, 0, 0, 0, 0}, mask...)
	bits32 := append([]byte{255, 0, 0, 255, 0, 0, 0, 0, 0, 0, 255, 255, 255, 0, 0, 255}, make([]byte, 8)...)
	noAlpha := append([]byte{255, 0, 0, 0, 0, 0, 0, 0, 0, 0, 255, 0, 255, 0, 0, 0}, mask...)
	bits1 := append([]byte{0, 0, 255, 0, 255, 0, 0, 0, 0x80, 0, 0, 0, 0x40, 0, 0, 0}, mask...)
	pal4 := make([]byte, 64)
	copy(pal4, []byte{0, 0, 255, 0, 255, 0, 0, 0})
	bits4 := append(append(pal4, 0x10, 0, 0, 0, 0x01, 0, 0, 0), mask...)
	for _, c := range []struct {
		name string
		file []byte
	}{
		{"png", icoFile([]int{2}, []int{32}, pic.Bytes())},
		{"32 bits", icoFile([]int{2}, []int{32}, dib(32, bits32...))},
		{"32 bits without alpha", icoFile([]int{2}, []int{32}, dib(32, noAlpha...))},
		{"24 bits", icoFile([]int{2}, []int{24}, dib(24, bits24...))},
		{"4 bits", icoFile([]int{2}, []int{4}, dib(4, bits4...))},
		{"1 bit", icoFile([]int{2}, []int{1}, dib(1, bits1...))},
		{"the largest", icoFile([]int{1, 2, 1}, []int{32, 24, 32}, nil, dib(24, bits24...), nil)},
		{"the most colors", icoFile([]int{2, 2}, []int{1, 24}, dib(1, make([]byte, 24)...), dib(24, bits24...))},
	} {
		img, format, err := Decode(c.file)
		if err != nil || format != "ico" {
			t.Errorf("%s: %q, %v", c.name, format, err)
			continue
		}
		for i, want := range []color.NRGBA{red, blue, blue, clear} {
			got := color.NRGBAModel.Convert(img.At(i%2, i/2)).(color.NRGBA)
			if got != want && !(want.A == 0 && got.A == 0) {
				t.Errorf("%s: pixel %d is %v, want %v", c.name, i, got, want)
			}
		}
		for n := range c.file { // cut off anywhere it is an error or a picture, not a panic
			if _, _, err := Decode(c.file[:n]); err != nil && bytes.Contains([]byte(err.Error()), []byte("decoder failed")) {
				t.Errorf("%s, first %d bytes: %v", c.name, n, err)
				break
			}
		}
	}
}

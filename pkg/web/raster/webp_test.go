package skia

import (
	"encoding/base64"
	"image/color"
	"testing"
)

// Chrome made this picture of white, black, orange and blue, and shows it in
// the colors wanted here.
func TestLossyWebPColors(t *testing.T) {
	b, err := base64.StdEncoding.DecodeString("UklGRkQCAABXRUJQVlA4WAoAAAAgAAAAPwAADwAASUNDUMgBAAAAAAHIAAAAAAQwAABtbnRyUkdCIFhZWiAH4AABAAEAAAAAAABhY3NwAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAA9tYAAQAAAADTLQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAlkZXNjAAAA8AAAACRyWFlaAAABFAAAABRnWFlaAAABKAAAABRiWFlaAAABPAAAABR3dHB0AAABUAAAABRyVFJDAAABZAAAAChnVFJDAAABZAAAAChiVFJDAAABZAAAAChjcHJ0AAABjAAAADxtbHVjAAAAAAAAAAEAAAAMZW5VUwAAAAgAAAAcAHMAUgBHAEJYWVogAAAAAAAAb6IAADj1AAADkFhZWiAAAAAAAABimQAAt4UAABjaWFlaIAAAAAAAACSgAAAPhAAAts9YWVogAAAAAAAA9tYAAQAAAADTLXBhcmEAAAAAAAQAAAACZmYAAPKnAAANWQAAE9AAAApbAAAAAAAAAABtbHVjAAAAAAAAAAEAAAAMZW5VUwAAACAAAAAcAEcAbwBvAGcAbABlACAASQBuAGMALgAgADIAMAAxADZWUDggVgAAANAEAJ0BKkAAEAA+MRSIQqIhIRgEACADBKBigApw7gvgH4AfsBxgXYD9gAMleauAAP7/fJzfkO90VLf//P5yDCVq//++X3y++eJevp8mDiZzUNytqdQA")
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []color.NRGBA{{255, 255, 255, 255}, {0, 0, 0, 255}, {255, 153, 24, 255}, {32, 63, 192, 255}} {
		got := color.NRGBAModel.Convert(img.At(16*i+8, 8)).(color.NRGBA)
		for _, d := range [3]int{int(got.R) - int(want.R), int(got.G) - int(want.G), int(got.B) - int(want.B)} {
			if d < -2 || d > 2 {
				t.Errorf("color %d is %v, want %v", i, got, want)
				break
			}
		}
	}
}

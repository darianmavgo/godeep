package engine

import (
	"bytes"
	"image"
	_ "image/gif"  // GIF decoder
	_ "image/jpeg" // JPEG decoder
	_ "image/png"  // PNG decoder

	_ "golang.org/x/image/bmp"  // BMP decoder
	_ "golang.org/x/image/webp" // WebP decoder
)

type imageEntry struct {
	img image.Image
}

// image loads and decodes the image at absolute URL u (cached per document).
// It returns nil if the image cannot be loaded or decoded.
func (d *Document) image(u string) image.Image {
	if e, ok := d.images[u]; ok {
		return e.img
	}
	e := &imageEntry{}
	d.images[u] = e
	b, err := d.fetch(u)
	if err != nil {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	e.img = img
	return img
}

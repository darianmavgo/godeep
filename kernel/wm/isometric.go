package wm

import (
	_ "embed"
	"image"
	"sync"
)

// WallpaperIsometric is the default desktop picture: the isometric
// cross-section of the gopher, embedded so every target draws it without
// a copy in godeep.db.
const WallpaperIsometric = "godeep_isometric.jpeg"

//go:embed godeep_isometric.jpeg
var isometricJPEG []byte

var (
	isoOnce sync.Once
	isoImg  image.Image
)

// isometricPicture decodes the embedded JPEG once.
func isometricPicture() image.Image {
	isoOnce.Do(func() {
		isoImg, _ = DecodePicture(isometricJPEG)
	})
	return isoImg
}

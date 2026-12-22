package wm

import (
	_ "embed"
	"image"
	"sync"
)

// WallpaperIsometric is the built-in transparent isometric cross-section of
// the gopher, embedded as alpha-preserving WebP so every target draws it
// zoomed out over the desktop background without a copy in godeep.db.
const WallpaperIsometric = "godeep_isometric.webp"

// isometricZoom scales the isometric wallpaper to half of contain-fit size
// (2x zoomed out) so it sits comfortably centered over the background.
const isometricZoom = 0.5

// isIsometricWallpaper reports whether name refers to the built-in isometric
// wallpaper (accepting the older .jpeg name as an alias).
func isIsometricWallpaper(name string) bool {
	return name == WallpaperIsometric || name == "godeep_isometric.jpeg"
}

//go:embed godeep_isometric.webp
var isometricWebP []byte

var (
	isoOnce sync.Once
	isoImg  image.Image
)

// isometricPicture decodes the embedded WebP once.
func isometricPicture() image.Image {
	isoOnce.Do(func() {
		isoImg, _ = DecodePicture(isometricWebP)
	})
	return isoImg
}

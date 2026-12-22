package wm

import (
	_ "embed"
	"image"
	"sync"
)

// WallpaperOcean is godeep's default desktop picture: the scuba-diving gopher
// exploring an underwater Apple Silicon M1 board, embedded as WebP so every
// target draws it full-bleed without a copy in godeep.db.
const WallpaperOcean = "godeep_wallpaper_ocean.webp"

// isOceanWallpaper reports whether name refers to the built-in ocean wallpaper
// (accepting the source .jpeg name as an alias).
func isOceanWallpaper(name string) bool {
	return name == WallpaperOcean || name == "godeep_wallpaper_ocean.jpeg"
}

//go:embed godeep_wallpaper_ocean.webp
var oceanWebP []byte

var (
	oceanOnce sync.Once
	oceanImg  image.Image
)

// oceanPicture decodes the embedded WebP once.
func oceanPicture() image.Image {
	oceanOnce.Do(func() {
		oceanImg, _ = DecodePicture(oceanWebP)
	})
	return oceanImg
}

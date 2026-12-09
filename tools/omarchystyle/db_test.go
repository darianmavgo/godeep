package omarchystyle

import (
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"godeep/kernel/wm"
	"godeep/pkg/settings"
)

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestWebPName(t *testing.T) {
	for in, want := range map[string]string{"6-oma-cityscape.jpg": "6-oma-cityscape.webp", "preview.png": "preview.webp", "0-liftoff.webp": "0-liftoff.webp", "a.b.JPEG": "a.b.webp"} {
		if got := webpName(in); got != want {
			t.Errorf("webpName(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestBest: a PNG becomes lossless WebP when that's smaller, with the
// same pixels; a JPEG whose lossless WebP is bigger stays JPEG, byte for
// byte; a WebP stays as it is.
func TestBest(t *testing.T) {
	dir := t.TempDir()
	// Flat areas compress well losslessly: the WebP is smaller than the PNG.
	img := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x / 16 * 60), uint8(y / 12 * 50), 90, uint8(255 - x/32*100)})
		}
	}
	writePNG(t, filepath.Join(dir, "a.png"), img)
	p, err := best("a.webp", filepath.Join(dir, "a.png"))
	if err != nil || p.name != "a.webp" || !settings.IsWebP(p.data) {
		t.Fatalf("png: %+v %v", p.how, err)
	}
	back, err := wm.DecodePicture(p.data)
	if err != nil || !samePixels(img, back) {
		t.Fatalf("not pixel-exact: %v", err)
	}

	// Noise saved as a JPEG: its decoded pixels don't compress losslessly
	// below the JPEG's size.
	noise := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range noise.Pix {
		noise.Pix[i] = uint8(rng.IntN(256))
	}
	for i := 3; i < len(noise.Pix); i += 4 {
		noise.Pix[i] = 0xff
	}
	f, err := os.Create(filepath.Join(dir, "b.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	jpeg.Encode(f, noise, &jpeg.Options{Quality: 75})
	f.Close()
	raw, _ := os.ReadFile(filepath.Join(dir, "b.jpg"))
	p, err = best("b.webp", filepath.Join(dir, "b.jpg"))
	if err != nil || p.name != "b.jpg" || string(p.data) != string(raw) || !strings.HasPrefix(p.how, "kept JPEG") {
		t.Fatalf("jpeg: %q %q %v", p.name, p.how, err)
	}

	os.WriteFile(filepath.Join(dir, "c.webp"), back2webp(t, img), 0o644)
	cw, _ := os.ReadFile(filepath.Join(dir, "c.webp"))
	p, err = best("c.webp", filepath.Join(dir, "c.webp"))
	if err != nil || p.how != "as is" || string(p.data) != string(cw) {
		t.Fatalf("webp: %q %v", p.how, err)
	}
	if storedName([]picture{{name: "b.jpg", key: "b.webp"}}, "b.jpg") != "b.jpg" || storedName([]picture{{name: "a.webp", key: "a.webp"}}, "a.png") != "a.webp" {
		t.Error("storedName")
	}
	os.WriteFile(filepath.Join(dir, "d.png"), []byte("not a png"), 0o644)
	if _, err := best("d.webp", filepath.Join(dir, "d.png")); err == nil {
		t.Fatal("garbage taken")
	}
}

func back2webp(t *testing.T, img image.Image) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.png")
	writePNG(t, p, img)
	b, err := best("x.webp", p)
	if err != nil || !settings.IsWebP(b.data) {
		t.Fatalf("%v", err)
	}
	return b.data
}

// TestPicturesPrefersWebP: x.png beside x.webp stores the WebP; the
// user's backgrounds win over the theme's.
func TestPicturesPrefersWebP(t *testing.T) {
	theme, user := t.TempDir(), t.TempDir()
	os.Mkdir(filepath.Join(theme, "backgrounds"), 0o755)
	for _, p := range []string{"backgrounds/x.png", "backgrounds/x.webp", "backgrounds/y.jpg", "preview.png", "notes.txt"} {
		os.WriteFile(filepath.Join(theme, p), []byte("x"), 0o644)
	}
	os.WriteFile(filepath.Join(user, "y.png"), []byte("x"), 0o644)
	got := pictures(theme, user)
	want := map[string]string{
		"x.webp":       filepath.Join(theme, "backgrounds/x.webp"),
		"y.webp":       filepath.Join(user, "y.png"),
		"preview.webp": filepath.Join(theme, "preview.png"),
	}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %s, want %s", k, got[k], v)
		}
	}
}

package omarchystyle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg" // pictures to convert to WebP
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	webpenc "github.com/deepteams/webp"
	"golang.org/x/image/webp"

	"godeep/fs/hostdir"
	"godeep/kernel/wm"
	"godeep/pkg/settings"
)

// defaultDB is GODEEPDATA's godeep.db when Omarchy has it mounted, so the
// next native boot sees the style; otherwise the host's.
func defaultDB() string {
	if st, err := os.Stat("/mnt/godeepdata/godeep"); err == nil && st.IsDir() {
		return filepath.Join("/mnt/godeepdata", settings.File)
	}
	return filepath.Join(hostdir.UserData(), settings.File)
}

// isPicture: a file the capture takes (and converts to WebP if need be).
func isPicture(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".webp", ".jpg", ".jpeg", ".png":
		return true
	}
	return false
}

// webpName is the name a picture is stored under: WebP is godeep.db's
// standard, so 6-oma-cityscape.jpg is kept as 6-oma-cityscape.webp.
func webpName(name string) string {
	return strings.TrimSuffix(name, filepath.Ext(name)) + ".webp"
}

// pictures lists a theme's picture files by the name they are stored
// under (webpName): the theme's own (top level and backgrounds/), then the
// user's extra backgrounds for it, which win a clash. In one directory a
// .webp wins over a PNG or JPEG of the same name.
func pictures(theme, userBackgrounds string) map[string]string {
	out := map[string]string{}
	for _, dir := range []string{theme, filepath.Join(theme, "backgrounds"), userBackgrounds} {
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		fromHere := map[string]bool{}
		for _, e := range ents {
			if !isPicture(e.Name()) {
				continue
			}
			p := filepath.Join(dir, e.Name())
			if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() { // follows links
				continue
			}
			n := webpName(e.Name())
			if fromHere[n] && strings.EqualFold(filepath.Ext(out[n]), ".webp") {
				continue
			}
			out[n], fromHere[n] = p, true
		}
	}
	return out
}

// store writes the style sheet text as name, its pictures, and (use) the
// choice of it into the godeep.db at db.
func store(db, name, theme, text string, pics []picture, family string, use bool) error {
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		return err
	}
	vol, err := hostdir.Open(filepath.Dir(db))
	if err != nil {
		return err
	}
	defer vol.Close()
	st := settings.OpenFile(vol, filepath.Base(db))

	im := st.Images(name)
	if err := im.Clear(ctx); err != nil { // a recapture replaces the set
		return err
	}
	var total int64
	stored := 0
	for _, p := range pics {
		n, data, cfg := p.name, p.data, p.cfg
		meta := fmt.Sprintf(`{"source":%q,"how":%q}`, p.path, p.how)
		if err := im.Put(ctx, settings.Image{Name: n, Width: cfg.Width, Height: cfg.Height, Data: data, Meta: []byte(meta)}); err != nil {
			return err
		}
		total += int64(len(data))
		stored++
		fmt.Printf("  picture %s %dx%d (%d KB, %s)\n", n, cfg.Width, cfg.Height, len(data)/1024, p.how)
		if _, big := wm.RenditionBounds(cfg.Width, cfg.Height, wm.RenditionSize); !big {
			continue
		}
		r, err := rendition(data)
		if err != nil {
			fmt.Printf("  no screen copy of %s: %v\n", n, err)
			continue
		}
		r.Name, r.Meta = wm.RenditionName(n), []byte(fmt.Sprintf(`{"rendition_of":%q}`, n))
		if err := im.Put(ctx, r); err != nil {
			return err
		}
		total += int64(len(r.Data))
		stored++
		fmt.Printf("  picture %s %dx%d (%d KB)\n", r.Name, r.Width, r.Height, len(r.Data)/1024)
	}
	if err := storeFonts(ctx, st.Fonts(name), family); err != nil {
		return err
	}
	sheet := settings.StyleSheet{GSS: text, Source: "omarchy", Theme: theme, Captured: time.Now().UTC().Format(time.RFC3339)}
	if err := st.Put(ctx, settings.DesktopStyles, name, sheet); err != nil {
		return err
	}
	if use {
		if err := st.Put(ctx, settings.DesktopStyle, "current", name); err != nil {
			return err
		}
	}
	fmt.Printf("stored style %s and %d pictures (%.1f MB) in %s\n", name, stored, float64(total)/(1<<20), db)
	if use {
		fmt.Println("  the desktop's style is now", name, "(desktop.style current)")
	}
	return nil
}

// picture is one picture file, ready to store.
type picture struct {
	name string // as stored: webpName when converted, else the file's own name
	key  string // webpName of the file: what pictures() keyed it by
	path string
	data []byte
	cfg  image.Config
	how  string // as is, or what the conversion did
}

// best is a picture file in the encoding to store, by one rule: convert
// only when the result is no worse and better. WebP stays as it is. A PNG
// or JPEG is encoded as lossless WebP (every pixel kept, checked by
// decoding it back) and the WebP is kept only if it is smaller; otherwise
// the file stays as it came. That keeps PNGs as WebP (smaller, same
// pixels) and JPEGs as JPEG (lossless WebP of a JPEG is several times
// bigger; lossy WebP would lose detail a second time).
func best(key, path string) (picture, error) {
	p := picture{name: filepath.Base(path), key: key, path: path, how: "as is"}
	raw, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	p.data = raw
	if settings.PictureMIME(raw) == "" {
		return p, errors.New("not WebP, PNG or JPEG")
	}
	if p.cfg, _, err = image.DecodeConfig(bytes.NewReader(raw)); err != nil {
		return p, err
	}
	if settings.IsWebP(raw) {
		return p, nil
	}
	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return p, err
	}
	var b bytes.Buffer
	if err := webpenc.Encode(&b, img, &webpenc.EncoderOptions{Lossless: true, Exact: true, Quality: 75, Method: 4}); err != nil {
		return p, err
	}
	if b.Len() >= len(raw) {
		p.how = fmt.Sprintf("kept %s: lossless WebP would be %d KB, not smaller", strings.ToUpper(format), b.Len()/1024)
		return p, nil
	}
	back, err := webp.Decode(bytes.NewReader(b.Bytes()))
	if err != nil || !samePixels(img, back) {
		p.how = fmt.Sprintf("kept %s: lossless WebP wasn't pixel-exact (an encoder bug)", strings.ToUpper(format))
		return p, nil
	}
	p.name, p.data = key, b.Bytes()
	p.how = fmt.Sprintf("%s %d KB to lossless WebP", strings.ToUpper(format), len(raw)/1024)
	return p, nil
}

// prepare runs best on every picture, by stored name.
func prepare(pics map[string]string) []picture {
	keys := make([]string, 0, len(pics))
	for k := range pics {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []picture
	for _, k := range keys {
		p, err := best(k, pics[k])
		if err != nil {
			fmt.Printf("  skipped %s: %v\n", pics[k], err)
			continue
		}
		out = append(out, p)
	}
	return out
}

// storedName is the name file (a base name) is stored under among pics.
func storedName(pics []picture, file string) string {
	for _, p := range pics {
		if p.key == webpName(file) {
			return p.name
		}
	}
	return file
}

// samePixels compares two pictures as 8-bit non-premultiplied RGBA,
// ignoring the color of fully transparent pixels.
func samePixels(a, b image.Image) bool {
	ab, bb := a.Bounds(), b.Bounds()
	if ab.Dx() != bb.Dx() || ab.Dy() != bb.Dy() {
		return false
	}
	na, nb := image.NewNRGBA(image.Rect(0, 0, ab.Dx(), ab.Dy())), image.NewNRGBA(image.Rect(0, 0, ab.Dx(), ab.Dy()))
	draw.Draw(na, na.Bounds(), a, ab.Min, draw.Src)
	draw.Draw(nb, nb.Bounds(), b, bb.Min, draw.Src)
	for i := 0; i < len(na.Pix); i += 4 {
		if na.Pix[i+3] == 0 && nb.Pix[i+3] == 0 {
			continue
		}
		if !bytes.Equal(na.Pix[i:i+4], nb.Pix[i:i+4]) {
			return false
		}
	}
	return true
}

// rendition is a picture's screen-sized copy (wm.Rendition) as lossy WebP
// at quality 90: it's made from the original again on each capture, and
// decodes in a fraction of the original's time. Picked by the desktop
// first; stored as wm.RenditionName.
func rendition(data []byte) (settings.Image, error) {
	img, err := wm.DecodePicture(data)
	if err != nil {
		return settings.Image{}, err
	}
	r := wm.Rendition(img, wm.RenditionSize)
	if r == nil {
		return settings.Image{}, fmt.Errorf("no smaller than %v", wm.RenditionSize)
	}
	var b bytes.Buffer
	if err := webpenc.Encode(&b, r, &webpenc.EncoderOptions{Quality: 90, Method: 4}); err != nil {
		return settings.Image{}, err
	}
	return settings.Image{Width: r.Bounds().Dx(), Height: r.Bounds().Dy(), Data: b.Bytes()}, nil
}

// storeFonts keeps the terminal font's files (family as foot names it)
// for the style: regular and bold, as fontconfig resolves them. A family
// fontconfig doesn't have is skipped: the desktop keeps Go Mono.
func storeFonts(ctx context.Context, fonts settings.Fonts, family string) error {
	if err := fonts.Clear(ctx); err != nil {
		return err
	}
	if family == "" {
		return nil
	}
	for _, style := range []string{"regular", "bold"} {
		out, err := exec.Command("fc-match", "-f", "%{family}\n%{file}", family+":style="+map[string]string{"regular": "Regular", "bold": "Bold"}[style]).Output()
		if err != nil {
			fmt.Printf("  font %s %s: fc-match: %v (terminals keep Go Mono)\n", family, style, err)
			return nil
		}
		got, file, _ := strings.Cut(string(out), "\n")
		if !strings.Contains(strings.ToLower(got), strings.ToLower(strings.Fields(family)[0])) {
			fmt.Printf("  font %s %s: fontconfig offers %q instead; not stored\n", family, style, got)
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		meta := fmt.Sprintf(`{"source":%q}`, file)
		if err := fonts.Put(ctx, settings.Font{Style: style, Family: family, Data: data, Meta: []byte(meta)}); err != nil {
			return err
		}
		fmt.Printf("  font %s %s: %s (%d KB)\n", family, style, filepath.Base(file), len(data)/1024)
	}
	return nil
}

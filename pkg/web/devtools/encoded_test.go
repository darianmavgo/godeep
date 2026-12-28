package devtools

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darianmavgo/puremedia/pic"
)

// TestEncodedResponse: Audits.getEncodedResponse answers as Chromium 162's does. The
// files are other ones, as they are of other encoders; their pictures are compared.
func TestEncodedResponse(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	for i := range 40 * 30 {
		if img.Set(i%40, i/40, color.NRGBA{96, 160, 32, 255}); i%40 >= 20 {
			img.Set(i%40, i/40, color.NRGBA{192, 64, 128, 128})
		}
	}
	var file bytes.Buffer
	if err := png.Encode(&file, img); err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<!doctype html><title>Pictures</title>"))
		case "/a.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(file.Bytes())
		case "/broken.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("\xff\xfe no picture"))
		case "/text":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("text"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()

	ask := func(c asker) string {
		c.do("Network.enable", "")
		ids := map[string]string{"/none": "none"}
		for _, m := range c.run(`(async () => { for (const a of ["/a.png", "/broken.png", "/text"]) await (await fetch(a)).arrayBuffer() })()`) {
			note(m, s.URL, ids)
		}
		for range 20 {
			for _, m := range c.run("0") {
				note(m, s.URL, ids)
			}
		}
		var b strings.Builder
		for _, a := range [][2]string{
			{"/a.png", `"encoding":"png"`}, {"/a.png", `"encoding":"webp"`}, {"/a.png", `"encoding":"jpeg"`}, {"/a.png", `"encoding":"jpeg","quality":0.5`},
			{"/a.png", `"encoding":"webp","quality":0.5`}, {"/a.png", `"encoding":"png","sizeOnly":true`}, {"/a.png", `"encoding":"gif"`}, {"/a.png", `"quality":1`},
			{"/none", `"encoding":"gif"`}, {"/none", `"encoding":"png"`}, {"/broken.png", `"encoding":"png"`}, {"/text", `"encoding":"png"`}, {"/a.png", `"encoding":"webp","quality":7`},
		} {
			if ids[a[0]] == "" {
				t.Fatalf("no request for %s", a[0])
			}
			l := c.do("Audits.getEncodedResponse", fmt.Sprintf(`{"requestId":%q,%s}`, ids[a[0]], a[1]))
			fmt.Fprintf(&b, "%s %s: %s\n", a[0], a[1], pictureIn(l[len(l)-1]))
		}
		return b.String()
	}
	at := filepath.Join("testdata", "encoded.txt")
	if path := os.Getenv("DEVTOOLS_CHROMIUM"); path != "" {
		if err := os.WriteFile(at, []byte(ask(newChromium(t, path, s.URL+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ask(newOwn(t, s.URL+"/")), strings.ReplaceAll(string(want), "\r\n", "\n"); got != want {
		t.Errorf("--- got\n%s--- want\n%s", got, want)
	}
}

// note keeps the ID of the request that m tells of.
func note(m, site string, ids map[string]string) {
	var v struct {
		Method string
		Params struct {
			RequestID string
			Request   struct{ URL string }
		}
	}
	if json.Unmarshal([]byte(m), &v) == nil && v.Method == "Network.requestWillBeSent" {
		ids[strings.TrimPrefix(v.Params.Request.URL, site)] = v.Params.RequestID
	}
}

// pictureIn is an answer with the kind, the size and some colors, in steps, of its picture.
func pictureIn(m string) string {
	var v struct {
		Result struct {
			Body                      *string
			OriginalSize, EncodedSize int
		}
		Error *struct {
			Code    int
			Message string
		}
	}
	if err := json.Unmarshal([]byte(m), &v); err != nil {
		return err.Error()
	}
	if v.Error != nil {
		return fmt.Sprint(v.Error.Code, " ", v.Error.Message)
	}
	if v.Result.Body == nil {
		return fmt.Sprintf("of %d, only the size: %v", v.Result.OriginalSize, v.Result.EncodedSize > 0)
	}
	b, err := base64.StdEncoding.DecodeString(*v.Result.Body)
	if err != nil {
		return err.Error()
	}
	img, kind, err := pic.Decode(b)
	if err != nil {
		return err.Error()
	}
	s := fmt.Sprintf("of %d, %s %v, its size is told: %v", v.Result.OriginalSize, kind, img.Bounds().Size(), len(b) == v.Result.EncodedSize)
	for _, at := range []image.Point{{5, 4}, {32, 12}} {
		c := color.NRGBAModel.Convert(img.At(at.X, at.Y)).(color.NRGBA)
		s += fmt.Sprintf(" %d,%d,%d,%d", (int(c.R)+16)/32, (int(c.G)+16)/32, (int(c.B)+16)/32, (int(c.A)+16)/32)
	}
	return s
}

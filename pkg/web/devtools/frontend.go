package devtools

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"

	"github.com/andybalholm/brotli"

	"godeep/pkg/web/fetch"
)

// The page of the developer tools is Chromium 162's own (third_party/devtools-frontend,
// 162.0.8227.0): TypeScript that Chromium's build has made JavaScript of. tools/devtoolsfrontend
// packs it, unchanged, with its licenses (LICENSES.txt in it).
//
// Keep it unchanged: third_party/lighthouse/lighthouse-dt-bundle.js has axe-core in
// it, which is under the MPL-2.0. Whoever ships a changed axe-core has to publish
// the source of the change, and tools/devtoolsfrontend/more-licenses.txt says where
// the unchanged one is.
//
//go:embed frontend.zip
var packed []byte

var files = sync.OnceValue(func() map[string]*zip.File {
	z, err := zip.NewReader(bytes.NewReader(packed), int64(len(packed)))
	if err != nil {
		panic("devtools: frontend.zip: " + err.Error()) // it is a part of the program
	}
	m := make(map[string]*zip.File, len(z.File))
	for _, f := range z.File {
		m[f.Name] = f
	}
	return m
})

// File is a file of the frontend, by its path.
func File(name string) ([]byte, bool) {
	f, small := files()[name], false
	if f == nil {
		f, small = files()[name+".br"], true
	}
	if f == nil {
		return nil, false
	}
	r, err := f.Open()
	if err != nil {
		return nil, false
	}
	defer r.Close()
	from := io.Reader(r)
	if small {
		from = brotli.NewReader(r)
	}
	data, err := io.ReadAll(from)
	return data, err == nil
}

// Address is where the frontend is, as in Chromium.
const (
	Address   = "devtools://devtools/bundled/"
	app       = Address + "devtools_app.html"
	workerApp = Address + "worker_app.html"
)

// types are those of the files; a machine's own list may lack them or say otherwise.
var types = map[string]string{
	".js": "text/javascript", ".mjs": "text/javascript", ".html": "text/html", ".css": "text/css", ".json": "application/json",
	".svg": "image/svg+xml", ".png": "image/png", ".avif": "image/avif", ".md": "text/markdown", ".txt": "text/plain", ".wasm": "application/wasm",
}

// bundle is a fetch.Fetcher's Bundle: it answers for devtools: addresses.
func bundle(u *url.URL) *fetch.Response {
	if u.Scheme != "devtools" {
		return nil
	}
	res := &fetch.Response{URL: u.String(), StatusCode: http.StatusNotFound, StatusText: "Not Found", Header: http.Header{}, Type: "basic"}
	name, ok := strings.CutPrefix(u.Path, "/bundled/")
	if !ok || u.Host != "devtools" {
		return res
	}
	data, ok := File(name)
	if !ok {
		return res
	}
	kind := types[path.Ext(name)]
	if kind == "" {
		kind = mime.TypeByExtension(path.Ext(name))
	}
	res.StatusCode, res.StatusText, res.Body = http.StatusOK, "OK", data
	res.Header.Set("Content-Type", kind)
	return res
}

package webbrowser

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"net/http"
)

//go:embed ui/index.html
var uiHTML []byte

type apiLine struct {
	Text      string   `json:"text"`
	Heading   bool     `json:"heading,omitempty"`
	Link      bool     `json:"link,omitempty"`
	Href      string   `json:"href,omitempty"`
	Code      bool     `json:"code,omitempty"`
	Cells     []string `json:"cells,omitempty"`
	HeaderRow bool     `json:"headerRow,omitempty"`
}

type apiDocument struct {
	Target       string    `json:"target"`
	Title        string    `json:"title"`
	Kind         string    `json:"kind"`
	Format       string    `json:"format"`
	Lines        []apiLine `json:"lines,omitempty"`
	ImageDataURL string    `json:"imageDataUrl,omitempty"`
}

// NewHTTPHandler returns an http.Handler that serves the Chromium-style Web
// Components GUI at "/" and a JSON document API at "/api/open?target=...".
func NewHTTPHandler(
	readLocal func(path string) ([]byte, error),
	fetchHTTP func(ctx context.Context, u string) ([]byte, error),
) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(uiHTML)
	})
	mux.HandleFunc("/api/open", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		target := r.URL.Query().Get("target")
		if target == "" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "missing target parameter"})
			return
		}
		doc, err := Open(r.Context(), target, readLocal, fetchHTTP)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		resp := apiDocument{
			Target: doc.Target,
			Title:  doc.Title,
			Kind:   doc.Kind.String(),
			Format: doc.Format,
		}
		for _, l := range doc.Lines {
			resp.Lines = append(resp.Lines, apiLine{
				Text:      l.Text,
				Heading:   l.Heading,
				Link:      l.Link,
				Href:      l.Href,
				Code:      l.Code,
				Cells:     l.Cells,
				HeaderRow: l.HeaderRow,
			})
		}
		if doc.Kind == KindImage && doc.Image != nil {
			var buf bytes.Buffer
			if err := png.Encode(&buf, doc.Image); err == nil {
				resp.ImageDataURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	return mux
}

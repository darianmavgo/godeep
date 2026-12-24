package webref

import (
	"errors"
	"image"
	"image/color"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestDiffNetIdentical(t *testing.T) {
	trace := NetTrace{
		Name: "oauth",
		Hops: []NetHop{
			{
				Method:          "GET",
				URL:             "https://idp.example/authorize",
				Status:          302,
				Location:        "https://app.example/callback?code=abc",
				SecFetch:        map[string]string{"mode": "navigate", "dest": "document"},
				SetCookies:      []string{"state=s1; SameSite=Lax; HttpOnly"},
				OutboundCookies: map[string]string{"pref": "dark"},
				SessionStorage:  map[string]string{"code_verifier": "v1"},
				LocalStorage:    map[string]string{"theme": "dark"},
			},
		},
	}
	if deltas := DiffNet(trace, trace); len(deltas) != 0 {
		t.Fatalf("expected no deltas for identical traces, got %+v", deltas)
	}
}

func TestDiffNetOAuthPKCEHop3Divergence(t *testing.T) {
	ref := NetTrace{
		Name: "chrome",
		Hops: []NetHop{
			{
				Method:         "GET",
				URL:            "https://idp.example/authorize",
				Status:         302,
				Location:       "https://app.example/callback?code=c1&state=st1",
				SessionStorage: map[string]string{"code_verifier": "pkce-secret", "state": "st1"},
			},
			{
				Method:         "GET",
				URL:            "https://app.example/callback?code=c1&state=st1",
				Status:         200,
				ContentType:    "text/html",
				SessionStorage: map[string]string{"code_verifier": "pkce-secret", "state": "st1"},
			},
			{
				Method:          "POST",
				URL:             "https://idp.example/oauth/token",
				Status:          200,
				ContentType:     "application/x-www-form-urlencoded",
				Origin:          "https://app.example",
				Referer:         "https://app.example/callback",
				SecFetch:        map[string]string{"mode": "cors", "site": "same-site"},
				SetCookies:      []string{"sid=xyz; SameSite=Lax; HttpOnly"},
				OutboundCookies: map[string]string{"csrf": "tok1"},
				SessionStorage:  map[string]string{"code_verifier": "pkce-secret", "state": "st1"},
				LocalStorage:    map[string]string{"issuer": "https://idp.example"},
			},
		},
	}
	got := NetTrace{
		Name: "purego",
		Hops: []NetHop{
			ref.Hops[0],
			ref.Hops[1],
			{
				Method:          "POST",
				URL:             "https://idp.example/oauth/token",
				Status:          400,
				ContentType:     "",
				Origin:          "https://app.example",
				Referer:         "https://app.example/callback",
				SecFetch:        map[string]string{"mode": "cors", "site": "cross-site"},
				SetCookies:      []string{"sid=xyz; SameSite=None; HttpOnly"},
				OutboundCookies: map[string]string{},
				SessionStorage:  map[string]string{"state": "st1"},
				LocalStorage:    map[string]string{},
			},
		},
	}

	deltas := DiffNet(ref, got)
	byField := make(map[string]NetDelta, len(deltas))
	for _, d := range deltas {
		if d.HopIndex != 2 {
			t.Fatalf("expected all deltas on hop index 2, got %+v", d)
		}
		if !strings.HasPrefix(d.Summary, "Hop 3 (POST https://idp.example/oauth/token):") {
			t.Fatalf("unexpected summary prefix: %q", d.Summary)
		}
		byField[d.Field] = d
	}

	wantFields := []string{
		"status",
		"content_type",
		"sec_fetch.site",
		"set_cookie.sid",
		"cookie.csrf",
		"session_storage.code_verifier",
		"local_storage.issuer",
	}
	if len(byField) != len(wantFields) {
		t.Fatalf("got %d deltas (%+v), want %d (%v)", len(byField), deltas, len(wantFields), wantFields)
	}
	for _, f := range wantFields {
		if _, ok := byField[f]; !ok {
			t.Errorf("missing expected delta field %q in %+v", f, deltas)
		}
	}

	ct := byField["content_type"]
	if ct.RefValue != "application/x-www-form-urlencoded" || ct.GotValue != "" {
		t.Errorf("unexpected content_type delta: %+v", ct)
	}
	if !strings.Contains(ct.Summary, "<empty>") {
		t.Errorf("expected empty Content-Type marker in summary, got %q", ct.Summary)
	}

	pkce := byField["session_storage.code_verifier"]
	if pkce.RefValue != "pkce-secret" || pkce.GotValue != "" {
		t.Errorf("unexpected code_verifier delta: %+v", pkce)
	}
	if !strings.Contains(pkce.Summary, "code_verifier") || !strings.Contains(pkce.Summary, "<missing>") {
		t.Errorf("expected missing code_verifier diagnostic in summary, got %q", pkce.Summary)
	}
}

func TestDiffNetHopCountMismatch(t *testing.T) {
	ref := NetTrace{Hops: []NetHop{{Method: "GET", URL: "https://a.example", Status: 200}, {Method: "GET", URL: "https://b.example", Status: 200}}}
	got := NetTrace{Hops: []NetHop{{Method: "GET", URL: "https://a.example", Status: 200}}}

	deltas := DiffNet(ref, got)
	if len(deltas) != 2 {
		t.Fatalf("expected 2 deltas (hop_count + missing_url), got %+v", deltas)
	}
	if deltas[0].HopIndex != -1 || deltas[0].Field != "hop_count" || deltas[0].RefValue != "2" || deltas[0].GotValue != "1" {
		t.Fatalf("unexpected first delta: %+v", deltas[0])
	}
	if deltas[1].HopIndex != -1 || deltas[1].Field != "missing_url" || deltas[1].URL != "https://b.example" {
		t.Fatalf("unexpected second delta: %+v", deltas[1])
	}
}

func TestDiffNetOutOfOrderParallelSubresources(t *testing.T) {
	doc := NetHop{Method: "GET", URL: "https://site.example/", Status: 200}
	css := NetHop{Method: "GET", URL: "https://site.example/app.css", Status: 200, Referer: "https://site.example/"}
	js := NetHop{Method: "GET", URL: "https://site.example/app.js", Status: 200, Referer: "https://site.example/"}
	img := NetHop{Method: "GET", URL: "https://site.example/logo.svg", Status: 200, Referer: "https://site.example/"}
	icon := NetHop{Method: "GET", URL: "https://site.example/icon.svg", Status: 200, Origin: "https://site.example", Referer: "https://site.example/app.css"}

	ref := NetTrace{Name: "chrome", Hops: []NetHop{doc, css, js, img, icon}}
	got := NetTrace{Name: "purego", Hops: []NetHop{
		{Method: "GET", URL: "https://site.example", Status: 200}, // canonical trailing slash
		icon, img, js, css, // completely reversed parallel arrival order
	}}

	if deltas := DiffNet(ref, got); len(deltas) != 0 {
		t.Fatalf("expected 0 divergences for out-of-order parallel subresources, got %+v", deltas)
	}
}

func TestDiffNetOutOfOrderCatchesRealDiffsAndMissingExtra(t *testing.T) {
	ref := NetTrace{
		Name: "chrome",
		Hops: []NetHop{
			{Method: "GET", URL: "https://site.example/", Status: 200},
			{Method: "GET", URL: "https://site.example/app.css", Status: 200, Referer: "https://site.example/"},
			{Method: "GET", URL: "https://site.example/icon.svg", Status: 200, Origin: "https://site.example", Referer: "https://site.example/app.css"},
			{Method: "GET", URL: "https://site.example/api/data", Status: 200, Referer: "https://site.example/"},
			{Method: "GET", URL: "https://site.example/missing.png", Status: 200, Referer: "https://site.example/"},
			{Method: "GET", URL: "https://site.example/ping", Status: 204},
			{Method: "GET", URL: "https://site.example/ping", Status: 204},
		},
	}
	got := NetTrace{
		Name: "purego",
		Hops: []NetHop{
			{Method: "GET", URL: "https://site.example/", Status: 200},
			// Shuffled order + real diffs on icon.svg (Referer & Origin) and api/data (Status),
			// missing missing.png and 2nd /ping, plus an extra URL.
			{Method: "GET", URL: "https://site.example/api/data", Status: 403, Referer: "https://site.example/"},
			{Method: "GET", URL: "https://site.example/extra.js", Status: 200},
			{Method: "GET", URL: "https://site.example/ping", Status: 204},
			{Method: "GET", URL: "https://site.example/icon.svg", Status: 200, Origin: "", Referer: "https://site.example/"},
			{Method: "GET", URL: "https://site.example/app.css", Status: 200, Referer: "https://site.example/"},
		},
	}

	deltas := DiffNet(ref, got)
	var fields []string
	for _, d := range deltas {
		fields = append(fields, d.Field+":"+d.URL)
		if d.Field == "url" {
			t.Errorf("unexpected false-positive url shift delta: %+v", d)
		}
	}

	wantSub := []string{
		"hop_count:",
		"origin:https://site.example/icon.svg",
		"referer:https://site.example/icon.svg",
		"status:https://site.example/api/data",
		"missing_url:https://site.example/missing.png",
		"missing_url:https://site.example/ping",
		"extra_url:https://site.example/extra.js",
	}
	if len(fields) != len(wantSub) {
		t.Fatalf("got %d deltas %v, want %d %v", len(fields), fields, len(wantSub), wantSub)
	}
	for i, w := range wantSub {
		if fields[i] != w {
			t.Errorf("delta[%d] = %q, want %q (all=%v)", i, fields[i], w, fields)
		}
	}
}

func TestDiffNetSetCookieOrderIndependent(t *testing.T) {
	ref := NetTrace{Hops: []NetHop{{Method: "GET", URL: "https://a.example", Status: 200, SetCookies: []string{"b=2; Path=/", "a=1; Path=/"}}}}
	got := NetTrace{Hops: []NetHop{{Method: "GET", URL: "https://a.example", Status: 200, SetCookies: []string{"a=1; Path=/", "b=2; Path=/"}}}}
	if deltas := DiffNet(ref, got); len(deltas) != 0 {
		t.Fatalf("expected identical Set-Cookie headers regardless of order, got %+v", deltas)
	}
}

func TestDiffBoxesCollapsesCascadingDescendants(t *testing.T) {
	refCard := &DOMBox{
		Path:          "html > body > div.card",
		Rect:          Rect{X: 16, Y: 80, W: 360, H: 240},
		ComputedStyle: map[string]string{"background-color": "rgb(24,24,27)", "display": "flex"},
		Children: []*DOMBox{
			{Path: "html > body > div.card > h2", Rect: Rect{X: 32, Y: 96, W: 328, H: 32}},
			{
				Path: "html > body > div.card > div.body",
				Rect: Rect{X: 32, Y: 136, W: 328, H: 120},
				Children: []*DOMBox{
					{Path: "html > body > div.card > div.body > p.lead", Rect: Rect{X: 32, Y: 136, W: 328, H: 40}},
					{Path: "html > body > div.card > div.body > p.meta", Rect: Rect{X: 32, Y: 184, W: 328, H: 24}},
				},
			},
			{Path: "html > body > div.card > button.cta", Rect: Rect{X: 32, Y: 268, W: 140, H: 36}},
		},
	}
	gotCard := &DOMBox{
		Path:          "html > body > div.card",
		Rect:          Rect{X: 16, Y: 80, W: 1248, H: 240},
		ComputedStyle: map[string]string{"background-color": "rgba(0,0,0,0)", "display": "flex"},
		Children: []*DOMBox{
			{Path: "html > body > div.card > h2", Rect: Rect{X: 32, Y: 96, W: 1216, H: 32}},
			{
				Path: "html > body > div.card > div.body",
				Rect: Rect{X: 32, Y: 136, W: 1216, H: 120},
				Children: []*DOMBox{
					{Path: "html > body > div.card > div.body > p.lead", Rect: Rect{X: 32, Y: 136, W: 1216, H: 40}},
					{Path: "html > body > div.card > div.body > p.meta", Rect: Rect{X: 32, Y: 184, W: 1216, H: 24}},
				},
			},
			{Path: "html > body > div.card > button.cta", Rect: Rect{X: 32, Y: 268, W: 140, H: 36}},
		},
	}

	refTree := &DOMBox{
		Path: "html",
		Rect: Rect{X: 0, Y: 0, W: 1280, H: 720},
		Children: []*DOMBox{
			{
				Path: "html > body",
				Rect: Rect{X: 0, Y: 0, W: 1280, H: 720},
				Children: []*DOMBox{
					{Path: "html > body > header", Rect: Rect{X: 0, Y: 0, W: 1280, H: 64}},
					refCard,
				},
			},
		},
	}
	gotTree := &DOMBox{
		Path: "html",
		Rect: Rect{X: 0, Y: 0, W: 1280, H: 720},
		Children: []*DOMBox{
			{
				Path: "html > body",
				Rect: Rect{X: 0, Y: 0, W: 1280, H: 720},
				Children: []*DOMBox{
					// Sub-threshold 1.5px jitter on header must be ignored under default 2.0px threshold.
					{Path: "html > body > header", Rect: Rect{X: 0, Y: 1.5, W: 1280, H: 64}},
					gotCard,
				},
			},
		},
	}

	deltas := DiffBoxes(refTree, gotTree, 0)
	if len(deltas) != 1 {
		t.Fatalf("expected 1 collapsed root delta, got %d: %+v", len(deltas), deltas)
	}
	d := deltas[0]
	if d.Path != "html > body > div.card" {
		t.Fatalf("got path %q, want html > body > div.card", d.Path)
	}
	if d.RefRect.W != 360 || d.GotRect.W != 1248 {
		t.Fatalf("unexpected rects: ref=%+v got=%+v", d.RefRect, d.GotRect)
	}
	// Four descendants changed width (h2, div.body, p.lead, p.meta); button.cta stayed identical.
	if d.SuppressedDescendants != 4 {
		t.Fatalf("got SuppressedDescendants=%d, want 4", d.SuppressedDescendants)
	}
	wantStyles := map[string][2]string{"background-color": {"rgb(24,24,27)", "rgba(0,0,0,0)"}}
	if !reflect.DeepEqual(d.StyleDeltas, wantStyles) {
		t.Fatalf("got StyleDeltas=%+v, want %+v", d.StyleDeltas, wantStyles)
	}
}

func TestDiffBoxesDuplicateSiblingsAndUnmatched(t *testing.T) {
	ref := &DOMBox{
		Path: "html > body > ul",
		Rect: Rect{0, 0, 200, 120},
		Children: []*DOMBox{
			{Path: "html > body > ul > li", Rect: Rect{0, 0, 200, 40}},
			{Path: "html > body > ul > li", Rect: Rect{0, 40, 200, 40}},
			{Path: "html > body > ul > li", Rect: Rect{0, 80, 200, 40}},
		},
	}
	got := &DOMBox{
		Path: "html > body > ul",
		Rect: Rect{0, 0, 200, 120},
		Children: []*DOMBox{
			{Path: "html > body > ul > li", Rect: Rect{0, 0, 200, 40}},
			{Path: "html > body > ul > li", Rect: Rect{0, 48, 200, 40}},
		},
	}
	deltas := DiffBoxes(ref, got, 2.0)
	if len(deltas) != 2 {
		t.Fatalf("expected 2 deltas (shifted second li + missing third li), got %+v", deltas)
	}
	if deltas[0].RefRect.Y != 40 || deltas[0].GotRect.Y != 48 {
		t.Errorf("unexpected first delta: %+v", deltas[0])
	}
	if deltas[1].StyleDeltas["presence"] != [2]string{"present", "missing"} {
		t.Errorf("unexpected second delta: %+v", deltas[1])
	}
}

func solidImage(bounds image.Rectangle, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func fillRect(img *image.RGBA, r Rect, c color.RGBA) {
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

func TestDiffImagesIdentical(t *testing.T) {
	bounds := image.Rect(0, 0, 40, 30)
	ref := solidImage(bounds, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	got := solidImage(bounds, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	boxes := []DOMBox{{Path: "html > body", Rect: Rect{0, 0, 40, 30}}}

	rep, heatmap, err := DiffImages(ref, got, boxes)
	if err != nil {
		t.Fatalf("DiffImages returned error: %v", err)
	}
	if rep.ChangedPixels != 0 || rep.MismatchPct != 0 || len(rep.BoxMismatches) != 0 {
		t.Fatalf("expected 0 mismatch for identical images, got %+v", rep)
	}
	if heatmap.Bounds() != bounds {
		t.Fatalf("heatmap bounds %v != %v", heatmap.Bounds(), bounds)
	}
	c := heatmap.RGBAAt(10, 10)
	if c.R != c.G || c.G != c.B {
		t.Fatalf("expected neutral grayscale heatmap pixel for identical images, got %+v", c)
	}
}

func TestDiffImagesBoxAttributionAndHeatmap(t *testing.T) {
	bounds := image.Rect(0, 0, 100, 80)
	ref := solidImage(bounds, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	got := solidImage(bounds, color.RGBA{R: 255, G: 255, B: 255, A: 255})

	accentRect := Rect{X: 10, Y: 20, W: 30, H: 15}
	fillRect(got, accentRect, color.RGBA{R: 0, G: 0, B: 0, A: 255})

	boxes := []DOMBox{
		{Path: "html > body > header", Rect: Rect{X: 0, Y: 0, W: 100, H: 10}},
		{Path: "html > body > div.accent", Rect: accentRect},
	}

	rep, heatmap, err := DiffImages(ref, got, boxes)
	if err != nil {
		t.Fatalf("DiffImages returned error: %v", err)
	}
	if rep.Width != 100 || rep.Height != 80 || rep.TotalPixels != 8000 {
		t.Fatalf("unexpected report dimensions: %+v", rep)
	}
	if rep.ChangedPixels != 450 {
		t.Fatalf("got ChangedPixels=%d, want 450", rep.ChangedPixels)
	}
	wantPct := 450.0 * 100.0 / 8000.0
	if math.Abs(rep.MismatchPct-wantPct) > 1e-9 {
		t.Fatalf("got MismatchPct=%v, want %v", rep.MismatchPct, wantPct)
	}
	if len(rep.BoxMismatches) != 1 {
		t.Fatalf("expected only div.accent in BoxMismatches, got %+v", rep.BoxMismatches)
	}
	bm := rep.BoxMismatches[0]
	if bm.Path != "html > body > div.accent" || bm.ChangedPixels != 450 || bm.TotalPixels != 450 || bm.MismatchPct != 100.0 {
		t.Fatalf("unexpected BoxMismatch: %+v", bm)
	}

	changedPix := heatmap.RGBAAt(15, 25)
	if changedPix != (color.RGBA{R: 255, G: 0, B: 0, A: 255}) {
		t.Fatalf("expected bright red heatmap pixel at changed black/white coordinate, got %+v", changedPix)
	}
	unchangedPix := heatmap.RGBAAt(5, 5)
	if unchangedPix == changedPix || unchangedPix.R != unchangedPix.G || unchangedPix.G != unchangedPix.B {
		t.Fatalf("expected dimmed neutral heatmap pixel at unchanged coordinate, got %+v", unchangedPix)
	}
}

func TestDiffImagesShiftedBoxAndSubImageBounds(t *testing.T) {
	refBounds := image.Rect(5, 5, 25, 25)
	gotBounds := image.Rect(10, 10, 30, 30)
	ref := solidImage(refBounds, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	got := solidImage(gotBounds, color.RGBA{R: 255, G: 255, B: 255, A: 255})

	// Box drawn at (2,2,4,4) in ref shifts to (4,2,4,4) in got (offset by image Min).
	for y := 2; y < 6; y++ {
		for x := 2; x < 6; x++ {
			ref.SetRGBA(refBounds.Min.X+x, refBounds.Min.Y+y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
			got.SetRGBA(gotBounds.Min.X+x+2, gotBounds.Min.Y+y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}

	rep, _, err := DiffImages(ref, got, []DOMBox{
		{Path: "ref-pos", Rect: Rect{2, 2, 4, 4}},
		{Path: "got-pos", Rect: Rect{4, 2, 4, 4}},
	})
	if err != nil {
		t.Fatalf("DiffImages returned error: %v", err)
	}
	// Two 2x4 strips differ (8 left + 8 right = 16 changed pixels).
	if rep.ChangedPixels != 16 {
		t.Fatalf("got ChangedPixels=%d, want 16", rep.ChangedPixels)
	}
	if len(rep.BoxMismatches) != 2 {
		t.Fatalf("expected 2 BoxMismatches, got %+v", rep.BoxMismatches)
	}
	for _, bm := range rep.BoxMismatches {
		if bm.ChangedPixels != 8 || bm.TotalPixels != 16 || bm.MismatchPct != 50.0 {
			t.Errorf("unexpected BoxMismatch %+v", bm)
		}
	}
}

func TestDiffImagesSizeMismatch(t *testing.T) {
	ref := solidImage(image.Rect(0, 0, 10, 10), color.RGBA{A: 255})
	got := solidImage(image.Rect(0, 0, 12, 10), color.RGBA{A: 255})
	if _, _, err := DiffImages(ref, got, nil); err == nil {
		t.Fatal("expected error on image dimension mismatch")
	}
}

func TestFindChrome(t *testing.T) {
	path, err := FindChrome()
	if err != nil {
		if errors.Is(err, ErrChromeNotFound) {
			t.Logf("real Chrome/Chromium not installed on this host: %v", err)
			return
		}
		t.Fatalf("unexpected FindChrome error: %v", err)
	}
	t.Logf("found real Chrome/Chromium at: %s", path)
	if os.Getenv("GODEEP_CHROME") == "" && os.Getenv("CHROME_BIN") == "" {
		if err := CheckChrome(path); err != nil {
			t.Error(err)
		}
	}
}

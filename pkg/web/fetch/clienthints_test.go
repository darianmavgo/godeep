package fetch

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"net/http"
	"testing"
)

func TestClientHintsForChromeGrease(t *testing.T) {
	cases := []struct {
		ua, want, platform, mobile string
	}{
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
			`"Google Chrome";v="131", "Chromium";v="131", "Not_A Brand";v="24"`, `"Windows"`, "?0"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
			`"Not_A Brand";v="8", "Chromium";v="120", "Google Chrome";v="120"`, `"macOS"`, "?0"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chromium/162.0.0.0 Chrome/162.0.0.0 Safari/537.36",
			`"Not=A?Brand";v="8", "Chromium";v="162"`, `"Windows"`, "?0"},
		{"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36",
			`"Google Chrome";v="131", "Chromium";v="131", "Not_A Brand";v="24"`, `"Android"`, "?1"},
	}
	for _, c := range cases {
		ch, ok := ClientHintsFor(c.ua)
		if !ok {
			t.Fatalf("%s: no hints", c.ua)
		}
		if ch.UA != c.want || ch.Platform != c.platform || ch.Mobile != c.mobile {
			t.Errorf("%s:\n got %q %q %q\nwant %q %q %q", c.ua, ch.UA, ch.Platform, ch.Mobile, c.want, c.platform, c.mobile)
		}
	}
}

func TestClientHintsForEdgeBrand(t *testing.T) {
	ch, ok := ClientHintsFor("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0")
	if !ok || !bytes.Contains([]byte(ch.UA), []byte(`"Microsoft Edge";v="131"`)) {
		t.Fatalf("edge hints = %+v %v", ch, ok)
	}
}

func TestClientHintsForNonChromium(t *testing.T) {
	for _, ua := range []string{
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/131.0.6778.73 Mobile/15E148 Safari/604.1",
		"curl/8.0", "",
	} {
		if ch, ok := ClientHintsFor(ua); ok {
			t.Errorf("%q: unexpected hints %+v", ua, ch)
		}
	}
}

func TestApplyClientHintsSyncsWithUA(t *testing.T) {
	h := http.Header{}
	h.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15")
	h.Set("Sec-Ch-Ua", `"stale"`)
	h.Set("Sec-Ch-Ua-Platform", `"Windows"`)
	applyClientHints(h, true)
	if h.Get("Sec-Ch-Ua") != "" || h.Get("Sec-Ch-Ua-Platform") != "" || h.Get("Sec-Ch-Ua-Mobile") != "" {
		t.Errorf("safari kept hints: %v", h)
	}
	h.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	applyClientHints(h, false)
	if h.Get("Sec-Ch-Ua") != "" {
		t.Errorf("hints on http: %v", h)
	}
	applyClientHints(h, true)
	if h.Get("Sec-Ch-Ua-Platform") != `"Windows"` || h.Get("Sec-Ch-Ua-Mobile") != "?0" || h.Get("Sec-Ch-Ua") == "" {
		t.Errorf("chrome hints: %v", h)
	}
}

func TestApplyNavigationHeaders(t *testing.T) {
	h := http.Header{}
	applyNavigationHeaders(h, "", "", true)
	want := map[string]string{
		"Accept": ChromeNavAccept, "Upgrade-Insecure-Requests": "1", "Sec-Fetch-Mode": "navigate",
		"Sec-Fetch-Dest": "document", "Sec-Fetch-Site": "none", "Sec-Fetch-User": "?1", "Priority": "u=0, i",
	}
	for k, v := range want {
		if got := h.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	h = http.Header{}
	h.Set("Accept", "text/html")
	h.Set("Sec-Fetch-User", "?1")
	applyNavigationHeaders(h, "iframe", "same-origin", false)
	if h.Get("Accept") != "text/html" || h.Get("Sec-Fetch-Dest") != "iframe" || h.Get("Sec-Fetch-Site") != "same-origin" ||
		h.Get("Sec-Fetch-User") != "" || h.Get("Priority") != "" {
		t.Errorf("iframe nav headers: %v", h)
	}
}

func TestIsUserNavigation(t *testing.T) {
	cases := []struct {
		r    Request
		mode string
		want bool
	}{
		{Request{}, "", true},
		{Request{Dest: "document"}, "navigate", true},
		{Request{}, "navigate", true},
		{Request{Dest: "iframe"}, "navigate", false},
		{Request{Referrer: "https://a.example/"}, "", false},
		{Request{InitiatorOrigin: "https://a.example"}, "", false},
		{Request{Dest: "script"}, "", false},
		{Request{}, "cors", false},
	}
	for _, c := range cases {
		if got := isUserNavigation(c.r, c.mode); got != c.want {
			t.Errorf("isUserNavigation(%+v, %q) = %v, want %v", c.r, c.mode, got, c.want)
		}
	}
}

func TestIsZlibHeader(t *testing.T) {
	var z, raw bytes.Buffer
	zw := zlib.NewWriter(&z)
	_, _ = zw.Write([]byte("hello hello hello"))
	_ = zw.Close()
	fw, _ := flate.NewWriter(&raw, flate.BestCompression)
	_, _ = fw.Write([]byte("hello hello hello"))
	_ = fw.Close()
	if !isZlibHeader(z.Bytes()[:2]) {
		t.Errorf("zlib stream %x not detected", z.Bytes()[:2])
	}
	if isZlibHeader(raw.Bytes()[:2]) {
		t.Errorf("raw deflate %x detected as zlib", raw.Bytes()[:2])
	}
	if isZlibHeader([]byte{0x78}) {
		t.Error("short header accepted")
	}
}

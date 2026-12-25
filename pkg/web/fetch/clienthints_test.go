package fetch

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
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
	applyClientHints(t.Context(), h, true, nil, func(token, _ string) bool { return lowEntropy(token) }, nil)
	if h.Get("Sec-Ch-Ua") != "" || h.Get("Sec-Ch-Ua-Platform") != "" || h.Get("Sec-Ch-Ua-Mobile") != "" {
		t.Errorf("safari kept hints: %v", h)
	}
	h.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	applyClientHints(t.Context(), h, false, nil, func(token, _ string) bool { return lowEntropy(token) }, nil)
	if h.Get("Sec-Ch-Ua") != "" {
		t.Errorf("hints on http: %v", h)
	}
	applyClientHints(t.Context(), h, true, nil, func(token, _ string) bool { return lowEntropy(token) }, nil)
	if h.Get("Sec-Ch-Ua-Platform") != `"Windows"` || h.Get("Sec-Ch-Ua-Mobile") != "?0" || h.Get("Sec-Ch-Ua") == "" {
		t.Errorf("chrome hints: %v", h)
	}
}

func TestApplyNavigationHeaders(t *testing.T) {
	h := http.Header{}
	applyNavigationHeaders(h, "", "", true, &url.URL{Scheme: "https", Host: "site.test"}, nil)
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
	applyNavigationHeaders(h, "iframe", "same-origin", false, &url.URL{Scheme: "https", Host: "site.test"}, nil)
	if h.Get("Accept") != "text/html" || h.Get("Sec-Fetch-Dest") != "iframe" || h.Get("Sec-Fetch-Site") != "same-origin" ||
		h.Get("Sec-Fetch-User") != "" || h.Get("Priority") != "u=0, i" {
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

func TestResolveUserAgentChromeVersion(t *testing.T) {
	for _, id := range []string{"chrome", "chrome-linux"} {
		ua := ResolveUserAgent(id)
		if !strings.Contains(ua, "Chrome/162.0.0.0") {
			t.Errorf("ResolveUserAgent(%q) = %q, want Chrome/162.0.0.0", id, ua)
		}
	}
}

func TestClientHintsHighEntropyValues(t *testing.T) {
	mac, ok := ClientHintsFor("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36")
	if !ok {
		t.Fatal("expected hints for chrome preset")
	}
	if mac.Arch != `"arm"` || mac.Bitness != `"64"` || mac.FormFactors != `"Desktop"` ||
		mac.FullVersion != `"136.0.0.0"` || mac.Model != `""` ||
		mac.PlatformVersion != `"15.0.0"` || mac.WoW64 != "?0" {
		t.Errorf("mac high-entropy hints = %+v", mac)
	}
	if !strings.Contains(mac.FullVersionList, `"Google Chrome";v="136.0.0.0"`) ||
		!strings.Contains(mac.FullVersionList, `"Chromium";v="136.0.0.0"`) ||
		!strings.Contains(mac.FullVersionList, `.0.0.0"`) {
		t.Errorf("mac FullVersionList = %q", mac.FullVersionList)
	}

	lin, ok := ClientHintsFor(ResolveUserAgent("chrome-linux"))
	if !ok {
		t.Fatal("expected hints for chrome-linux preset")
	}
	if lin.Arch != `"x86"` || lin.Bitness != `"64"` || lin.Platform != `"Linux"` || lin.FormFactors != `"Desktop"` {
		t.Errorf("linux high-entropy hints = %+v", lin)
	}

	chromium, ok := ClientHintsFor("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chromium/162.0.8227.0 Chrome/162.0.8227.0 Safari/537.36")
	if !ok {
		t.Fatal("expected hints for Chromium 162")
	}
	wantFull := `"Not=A?Brand";v="8.0.0.0", "Chromium";v="162.0.8227.0"`
	if chromium.FullVersionList != wantFull {
		t.Errorf("chromium FullVersionList = %q, want %q", chromium.FullVersionList, wantFull)
	}
	if chromium.Arch != `"x86"` || chromium.FullVersion != `"162.0.8227.0"` {
		t.Errorf("chromium high-entropy = %+v", chromium)
	}
}

func TestAcceptCHAndCriticalCHPerOrigin(t *testing.T) {
	var hitsA atomic.Int32
	var gotA1, gotA2, gotAGomium http.Header
	srvA := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hitsA.Add(1)
		switch n {
		case 1:
			gotA1 = r.Header.Clone()
			w.Header().Set("Accept-CH", "Sec-CH-UA-Arch, Sec-CH-UA-Bitness, Sec-CH-UA-Full-Version, Sec-CH-UA-Full-Version-List, Sec-CH-UA-Model, Sec-CH-UA-WoW64, Sec-CH-UA-Form-Factors, Sec-CH-UA-Platform, Sec-CH-UA-Platform-Version")
		case 2:
			gotA2 = r.Header.Clone()
		case 3:
			gotAGomium = r.Header.Clone()
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srvA.Close()

	var hitsB atomic.Int32
	var gotB1, gotB2 http.Header
	srvB := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hitsB.Add(1)
		if n == 1 {
			gotB1 = r.Header.Clone()
			w.Header().Set("Accept-CH", "Sec-CH-UA-Arch, Sec-CH-UA-Full-Version")
			w.Header().Set("Critical-CH", "Sec-CH-UA-Arch, Sec-CH-UA-Full-Version")
		} else {
			gotB2 = r.Header.Clone()
		}
		_, _ = w.Write([]byte("ok-b"))
	}))
	defer srvB.Close()

	f := New()
	f.DisableCache = true
	f.SetMode(nativeMode(t))
	// Trust both test TLS servers.
	tlsClient := srvA.Client()
	trA := tlsClient.Transport.(*http.Transport).Clone()
	trA.TLSClientConfig.InsecureSkipVerify = true
	f.Client = &http.Client{Transport: trA}

	ctx := context.Background()
	if _, err := f.Get(ctx, srvA.URL+"/step1"); err != nil {
		t.Fatalf("A step1: %v", err)
	}
	if gotA1.Get("Sec-Ch-Ua") == "" || gotA1.Get("Sec-Ch-Ua-Arch") != "" {
		t.Fatalf("A step1 unexpected hints: ua=%q arch=%q", gotA1.Get("Sec-Ch-Ua"), gotA1.Get("Sec-Ch-Ua-Arch"))
	}

	if _, err := f.Get(ctx, srvA.URL+"/step2"); err != nil {
		t.Fatalf("A step2: %v", err)
	}
	wantA2 := map[string]string{
		"Sec-Ch-Ua-Arch":             `"arm"`,
		"Sec-Ch-Ua-Bitness":          `"64"`,
		"Sec-Ch-Ua-Form-Factors":     `"Desktop"`,
		"Sec-Ch-Ua-Full-Version":     `"136.0.0.0"`,
		"Sec-Ch-Ua-Model":            `""`,
		"Sec-Ch-Ua-Platform":         `"macOS"`,
		"Sec-Ch-Ua-Platform-Version": `"15.0.0"`,
		"Sec-Ch-Ua-WoW64":            "?0",
	}
	for k, w := range wantA2 {
		if got := gotA2.Get(k); got != w {
			t.Errorf("A step2 %s = %q, want %q", k, got, w)
		}
	}
	if !strings.Contains(gotA2.Get("Sec-Ch-Ua-Full-Version-List"), `"Google Chrome";v="136.0.0.0"`) {
		t.Errorf("A step2 Sec-Ch-Ua-Full-Version-List = %q", gotA2.Get("Sec-Ch-Ua-Full-Version-List"))
	}

	// Origin B must not receive origin A's hints on its first hop, and must
	// automatically retry once on Critical-CH with the newly requested hints.
	if _, err := f.Get(ctx, srvB.URL+"/crit"); err != nil {
		t.Fatalf("B crit: %v", err)
	}
	if hitsB.Load() != 2 {
		t.Fatalf("B hits = %d, want 2 (Critical-CH single retry)", hitsB.Load())
	}
	if gotB1.Get("Sec-Ch-Ua-Arch") != "" || gotB1.Get("Sec-Ch-Ua-Bitness") != "" {
		t.Errorf("B hop1 leaked hints from A: arch=%q bitness=%q", gotB1.Get("Sec-Ch-Ua-Arch"), gotB1.Get("Sec-Ch-Ua-Bitness"))
	}
	if gotB2.Get("Sec-Ch-Ua-Arch") != `"arm"` || gotB2.Get("Sec-Ch-Ua-Full-Version") != `"136.0.0.0"` || gotB2.Get("Sec-Ch-Ua-Bitness") != "" {
		t.Errorf("B hop2 hints = arch:%q full:%q bitness:%q", gotB2.Get("Sec-Ch-Ua-Arch"), gotB2.Get("Sec-Ch-Ua-Full-Version"), gotB2.Get("Sec-Ch-Ua-Bitness"))
	}

	// Non-Chromium UA must suppress all low- and high-entropy hints even on A.
	f.SetUserAgent("gomium")
	if _, err := f.Get(ctx, srvA.URL+"/step3"); err != nil {
		t.Fatalf("A step3 Gomium: %v", err)
	}
	for _, one := range allHints {
		if v := gotAGomium.Get(one.name); v != "" {
			t.Errorf("Gomium leaked %s = %q", one.name, v)
		}
	}
}

func TestIframeNavigationHeadersInRoundTrip(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		_, _ = w.Write([]byte("<html></html>"))
	}))
	defer srv.Close()

	f := New()
	_, err := f.Do(context.Background(), Request{
		Method:          http.MethodGet,
		URL:             srv.URL + "/_/bscframe",
		InitiatorOrigin: srv.URL,
		Mode:            "navigate",
		Dest:            "iframe",
	})
	if err != nil {
		t.Fatalf("Do iframe: %v", err)
	}
	if got.Get("Sec-Fetch-Mode") != "navigate" || got.Get("Sec-Fetch-Dest") != "iframe" ||
		got.Get("Sec-Fetch-Site") != "same-origin" || got.Get("Upgrade-Insecure-Requests") != "1" ||
		got.Get("Accept") != ChromeNavAccept || got.Get("Sec-Fetch-User") != "" {
		t.Errorf("iframe headers = %v", got)
	}
}

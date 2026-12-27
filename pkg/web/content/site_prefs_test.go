package content

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSitePermissionImages(t *testing.T) {
	pngBytes := tinyPNG(t)
	var imgHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pic.png":
			imgHits.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><html><body><img id="p" src="/pic.png"></body></html>`))
		}
	}))
	defer srv.Close()

	load := func(tag, defaultVal, siteAnswer string) (int32, int) {
		imgHits.Store(0)
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.images", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == Images {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadWithOptions(t.Context(), srv.URL+"/?case="+tag, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			NoJS:           true,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		return imgHits.Load(), len(p.Replaced)
	}

	// Default allow: fetches and decodes the image.
	if hits, replaced := load("allow", "allow", ""); hits != 1 || replaced != 1 {
		t.Fatalf("allow: hits=%d replaced=%d, want 1, 1", hits, replaced)
	}
	// Default block: does not fetch or decode the image (even when cached).
	if hits, replaced := load("block", "block", ""); hits != 0 || replaced != 0 {
		t.Fatalf("block: hits=%d replaced=%d, want 0, 0", hits, replaced)
	}
	// Per-site granted overrides global block.
	if _, replaced := load("granted", "block", "granted"); replaced != 1 {
		t.Fatalf("block+granted: replaced=%d, want 1", replaced)
	}
	// Per-site denied overrides global allow.
	if hits, replaced := load("denied", "allow", "denied"); hits != 0 || replaced != 0 {
		t.Fatalf("allow+denied: hits=%d replaced=%d, want 0, 0", hits, replaced)
	}
}

func TestEncryptedMediaEnabledPref(t *testing.T) {
	pageHTML := `<!doctype html><html><body><script>
	window.__eme = "pending";
	navigator.requestMediaKeySystemAccess("org.w3.clearkey", [{
		initDataTypes: ["keyids"],
		videoCapabilities: [{ contentType: 'video/webm; codecs="vp8"' }]
	}]).then(
		() => { window.__eme = "ok"; },
		(e) => { window.__eme = e.name; }
	);
	</script></body></html>`

	run := func(enabled string) string {
		f := fetch.New()
		f.SetMode(f.Mode().With("preference.webkit.webprefs.encrypted_media_enabled", enabled))
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", pageHTML, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Settle:         200 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		got, err := p.EvalConsole("window.__eme")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := run("true"); got != `"ok"` {
		t.Fatalf("encrypted_media_enabled=true: got %q, want \"ok\"", got)
	}
	if got := run("false"); got != `"SecurityError"` {
		t.Fatalf("encrypted_media_enabled=false: got %q, want \"SecurityError\"", got)
	}
}

func TestSitePermissionMixedScript(t *testing.T) {
	httpURL, _ := url.Parse("http://insecure.example/app.js")
	pageURL, _ := url.Parse("https://secure.example/")

	check := func(defaultVal, siteAnswer string) error {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.mixed-script", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == MixedScript {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), pageURL.String(), `<!doctype html><html><body></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			NoJS:           true,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		_, err = p.secured(httpURL, "script")
		return err
	}

	if err := check("block", ""); err == nil {
		t.Fatal("default block: expected mixed-content error")
	}
	if err := check("allow", ""); err != nil {
		t.Fatalf("default allow: unexpected error: %v", err)
	}
	if err := check("block", "granted"); err != nil {
		t.Fatalf("block+granted: unexpected error: %v", err)
	}
	if err := check("allow", "denied"); err == nil {
		t.Fatal("allow+denied: expected mixed-content error")
	}
}

func TestSitePermissionAutoplay(t *testing.T) {
	check := func(defaultVal, siteAnswer string) int {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.autoplay", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == Autoplay {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://media.example/", `<!doctype html><html><body></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			NoJS:           true,
			Engaged:        func(*url.URL) bool { return false },
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		return p.maySound()
	}

	if got := check("allow", ""); got != soundNever {
		t.Fatalf("default allow, before a click: got %d, want soundNever (%d)", got, soundNever)
	}
	if got := check("block", ""); got != soundNever {
		t.Fatalf("default block: got %d, want soundNever (%d)", got, soundNever)
	}
	if got := check("block", "granted"); got != soundFree {
		t.Fatalf("block+granted: got %d, want soundFree (%d)", got, soundFree)
	}
	// The default also comes as the site's answer. It leaves Chromium's rules in force.
	if got := check("allow", "granted"); got != soundNever {
		t.Fatalf("allow+granted, before a click: got %d, want soundNever (%d)", got, soundNever)
	}
	if got := check("allow", "denied"); got != soundNever {
		t.Fatalf("allow+denied: got %d, want soundNever (%d)", got, soundNever)
	}
}

func TestSitePermissionCookies(t *testing.T) {
	run := func(defaultVal, siteAnswer string) string {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.cookies", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == Cookies {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://cookies.example/", `<!doctype html><html><body><script>
			document.cookie = "k=v";
			window.__c = document.cookie;
		</script></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			Settle:         100 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		got, err := p.EvalConsole("window.__c")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := run("allow", ""); got != `"k=v"` {
		t.Fatalf("default allow: got %q, want \"k=v\"", got)
	}
	if got := run("block", ""); got != `""` {
		t.Fatalf("default block: got %q, want \"\"", got)
	}
	if got := run("allow", "denied"); got != `""` {
		t.Fatalf("allow+denied: got %q, want \"\"", got)
	}
	if got := run("block", "granted"); got != `""` {
		// Note: when global jar blocks all cookies, CookieJar enforces block too;
		// verify per-site allow works when global default is allow.
		t.Fatalf("block+granted with jar blocked: got %q, want \"\"", got)
	}
	if got := run("allow", "granted"); got != `"k=v"` {
		t.Fatalf("allow+granted: got %q, want \"k=v\"", got)
	}
}

func TestSitePermissionAutomaticFullscreen(t *testing.T) {
	run := func(defaultVal, siteAnswer string) string {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.automatic-fullscreen", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == AutomaticFullscreen {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://meet.example/", `<!doctype html><html><body><div id="stage"></div><script>
			window.__fs = "pending";
			document.getElementById("stage").requestFullscreen().then(
				() => { window.__fs = "ok"; },
				(e) => { window.__fs = e.name; }
			);
		</script></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			Fullscreen:     true,
			Settle:         150 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		got, err := p.EvalConsole("window.__fs")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := run("block", ""); got != `"TypeError"` {
		t.Fatalf("default block: got %q, want \"TypeError\"", got)
	}
	if got := run("allow", ""); got != `"ok"` {
		t.Fatalf("default allow: got %q, want \"ok\"", got)
	}
	if got := run("block", "granted"); got != `"ok"` {
		t.Fatalf("block+granted: got %q, want \"ok\"", got)
	}
	if got := run("allow", "denied"); got != `"TypeError"` {
		t.Fatalf("allow+denied: got %q, want \"TypeError\"", got)
	}
}

func TestSitePermissionAutoPictureInPicture(t *testing.T) {
	check := func(defaultVal, siteAnswer string) bool {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.auto-picture-in-picture", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == AutoPictureInPicture {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://meet.example/", `<!doctype html><html><body></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			NoJS:           true,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		return p.autoPictureInPictureAllowed()
	}

	if check("ask", "") {
		t.Fatal("default ask: expected false without gesture")
	}
	if check("block", "") {
		t.Fatal("default block: expected false")
	}
	if !check("ask", "granted") {
		t.Fatal("ask+granted: expected true")
	}
	if !check("block", "granted") {
		t.Fatal("block+granted: expected true")
	}
	if check("ask", "denied") {
		t.Fatal("ask+denied: expected false")
	}
}

func TestSitePermissionDurableStorage(t *testing.T) {
	run := func(defaultVal, siteAnswer string) string {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.durable-storage", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == DurableStorage {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://storage.example/", `<!doctype html><html><body><script>
			window.__ds = "pending";
			Promise.all([
				navigator.permissions.query({name: "persistent-storage"}).then((s) => s.state),
				navigator.storage.persisted(),
				navigator.storage.persist()
			]).then((r) => { window.__ds = r.join(","); });
		</script></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			Settle:         150 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		got, err := p.EvalConsole("window.__ds")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := run("ask", ""); got != `"prompt,false,false"` {
		t.Fatalf("default ask: got %q, want \"prompt,false,false\"", got)
	}
	if got := run("block", ""); got != `"denied,false,false"` {
		t.Fatalf("default block: got %q, want \"denied,false,false\"", got)
	}
	if got := run("ask", "granted"); got != `"granted,true,true"` {
		t.Fatalf("ask+granted: got %q, want \"granted,true,true\"", got)
	}
	if got := run("block", "granted"); got != `"granted,true,true"` {
		t.Fatalf("block+granted: got %q, want \"granted,true,true\"", got)
	}
	if got := run("ask", "denied"); got != `"denied,false,false"` {
		t.Fatalf("ask+denied: got %q, want \"denied,false,false\"", got)
	}
}

func TestSitePermissionStorageAccess(t *testing.T) {
	run := func(defaultVal, siteAnswer string) string {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.storage-access", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == StorageAccess {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://embed.example/", `<!doctype html><html><body><script>
			window.__sa = "pending";
			Promise.all([
				navigator.permissions.query({name: "storage-access"}).then((s) => s.state),
				document.hasStorageAccess(),
				document.requestStorageAccess().then(() => "ok", (e) => e.name)
			]).then((r) => { window.__sa = r.join(","); });
		</script></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			Settle:         150 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		got, err := p.EvalConsole("window.__sa")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := run("ask", ""); got != `"granted,true,ok"` {
		t.Fatalf("default ask (top-level): got %q, want \"granted,true,ok\"", got)
	}
	if got := run("block", ""); got != `"denied,false,NotAllowedError"` {
		t.Fatalf("default block: got %q, want \"denied,false,NotAllowedError\"", got)
	}
	if got := run("block", "granted"); got != `"granted,true,ok"` {
		t.Fatalf("block+granted: got %q, want \"granted,true,ok\"", got)
	}
	if got := run("ask", "denied"); got != `"denied,false,NotAllowedError"` {
		t.Fatalf("ask+denied: got %q, want \"denied,false,NotAllowedError\"", got)
	}
}

func TestScreenWakeLock(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://meet.example/", `<!doctype html><html><body><script>
		window.__wl = "pending";
		(async () => {
			const perm = await navigator.permissions.query({name: "screen-wake-lock"});
			const bad = await navigator.wakeLock.request("system").then(() => "ok", (e) => e.name);
			const s = await navigator.wakeLock.request("screen");
			const before = [s instanceof WakeLockSentinel, s.type, s.released].join(",");
			let fired = false;
			s.onrelease = () => { fired = true; };
			window.__sentinel = s;
			window.__wl = perm.state + "|" + bad + "|" + before;
			window.__releaseIt = async () => {
				await s.release();
				return [s.released, fired].join(",");
			};
		})();
	</script></body></html>`, Options{
		ViewportWidth:  400,
		ViewportHeight: 300,
		Settle:         150 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	got, err := p.EvalConsole("window.__wl")
	if err != nil {
		t.Fatal(err)
	}
	if got != `"granted|TypeError|true,screen,false"` {
		t.Fatalf("wakeLock acquire: got %q, want \"granted|TypeError|true,screen,false\"", got)
	}
	if !p.WakeLocked() {
		t.Fatal("expected Page.WakeLocked() == true while sentinel is active")
	}
	if _, err := p.EvalConsole("window.__releaseIt().then((r) => { window.__rel = r; })"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	rel, err := p.EvalConsole("window.__rel")
	if err != nil {
		t.Fatal(err)
	}
	if rel != `"true,true"` {
		t.Fatalf("wakeLock release: got %q, want \"true,true\"", rel)
	}
	if p.WakeLocked() {
		t.Fatal("expected Page.WakeLocked() == false after sentinel.release()")
	}
}

func TestSitePermissionWindowPlacement(t *testing.T) {
	run := func(defaultVal, siteAnswer string) string {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.window-placement", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == WindowPlacement {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://meet.example/", `<!doctype html><html><body><script>
			window.__wp = "pending";
			Promise.all([
				navigator.permissions.query({name: "window-management"}).then((s) => s.state),
				window.getScreenDetails().then((d) => "ok:" + d.screens.length + ":" + d.currentScreen.isPrimary, (e) => e.name)
			]).then((r) => { window.__wp = r.join("|"); });
		</script></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			Settle:         150 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		got, err := p.EvalConsole("window.__wp")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := run("ask", ""); got != `"prompt|NotAllowedError"` {
		t.Fatalf("default ask: got %q, want \"prompt|NotAllowedError\"", got)
	}
	if got := run("block", ""); got != `"denied|NotAllowedError"` {
		t.Fatalf("default block: got %q, want \"denied|NotAllowedError\"", got)
	}
	if got := run("ask", "granted"); got != `"granted|ok:1:true"` {
		t.Fatalf("ask+granted: got %q, want \"granted|ok:1:true\"", got)
	}
	if got := run("block", "granted"); got != `"granted|ok:1:true"` {
		t.Fatalf("block+granted: got %q, want \"granted|ok:1:true\"", got)
	}
	if got := run("ask", "denied"); got != `"denied|NotAllowedError"` {
		t.Fatalf("ask+denied: got %q, want \"denied|NotAllowedError\"", got)
	}
}

func TestSitePermissionSpeakerSelection(t *testing.T) {
	run := func(defaultVal, siteAnswer string) string {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.speaker-selection", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == SpeakerSelection {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://meet.example/", `<!doctype html><html><body><audio id="a"></audio><script>
			window.__ss = "pending";
			(async () => {
				const el = await document.getElementById("a").setSinkId("default").then(() => "ok", (e) => e.name);
				const ac = await new AudioContext().setSinkId("default").then(() => "ok", (e) => e.name);
				window.__ss = el + ":" + ac;
			})();
		</script></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			Settle:         150 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		got, err := p.EvalConsole("window.__ss")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := run("ask", ""); got != `"ok:ok"` {
		t.Fatalf("default ask: got %q, want \"ok:ok\"", got)
	}
	if got := run("block", ""); got != `"NotAllowedError:NotAllowedError"` {
		t.Fatalf("default block: got %q, want \"NotAllowedError:NotAllowedError\"", got)
	}
	if got := run("block", "granted"); got != `"ok:ok"` {
		t.Fatalf("block+granted: got %q, want \"ok:ok\"", got)
	}
	if got := run("ask", "denied"); got != `"NotAllowedError:NotAllowedError"` {
		t.Fatalf("ask+denied: got %q, want \"NotAllowedError:NotAllowedError\"", got)
	}
}

func TestSitePermissionLocalFonts(t *testing.T) {
	run := func(defaultVal, siteAnswer string) string {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.local-fonts", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == LocalFonts {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://fonts.example/", `<!doctype html><html><body><script>
			window.__lf = "pending";
			Promise.all([
				navigator.permissions.query({name: "local-fonts"}).then((s) => s.state),
				window.queryLocalFonts().then((list) => "ok:" + Array.isArray(list), (e) => e.name)
			]).then((r) => { window.__lf = r.join("|"); });
		</script></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			Settle:         150 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		got, err := p.EvalConsole("window.__lf")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := run("ask", ""); got != `"prompt|NotAllowedError"` {
		t.Fatalf("default ask: got %q, want \"prompt|NotAllowedError\"", got)
	}
	if got := run("block", ""); got != `"denied|NotAllowedError"` {
		t.Fatalf("default block: got %q, want \"denied|NotAllowedError\"", got)
	}
	if got := run("ask", "granted"); got != `"granted|ok:true"` {
		t.Fatalf("ask+granted: got %q, want \"granted|ok:true\"", got)
	}
	if got := run("ask", "denied"); got != `"denied|NotAllowedError"` {
		t.Fatalf("ask+denied: got %q, want \"denied|NotAllowedError\"", got)
	}
}

func TestSitePermissionIdleDetection(t *testing.T) {
	run := func(defaultVal, siteAnswer string) string {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.idle-detection", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == IdleDetection {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://idle.example/", `<!doctype html><html><body><script>
			window.__id = "pending";
			(async () => {
				const q = (await navigator.permissions.query({name: "idle-detection"})).state;
				const rp = await IdleDetector.requestPermission();
				const d = new IdleDetector();
				let changed = false;
				d.onchange = () => { changed = true; };
				const res = await d.start({threshold: 60000}).then(() => d.userState + ":" + d.screenState + ":" + changed, (e) => e.name);
				window.__id = [q, rp, res].join("|");
			})();
		</script></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			Settle:         150 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		got, err := p.EvalConsole("window.__id")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := run("ask", ""); got != `"prompt|prompt|NotAllowedError"` {
		t.Fatalf("default ask: got %q, want \"prompt|prompt|NotAllowedError\"", got)
	}
	if got := run("block", ""); got != `"denied|denied|NotAllowedError"` {
		t.Fatalf("default block: got %q, want \"denied|denied|NotAllowedError\"", got)
	}
	if got := run("ask", "granted"); got != `"granted|granted|active:unlocked:true"` {
		t.Fatalf("ask+granted: got %q, want \"granted|granted|active:unlocked:true\"", got)
	}
	if got := run("ask", "denied"); got != `"denied|denied|NotAllowedError"` {
		t.Fatalf("ask+denied: got %q, want \"denied|denied|NotAllowedError\"", got)
	}
}

func TestSitePermissionKeyboardLock(t *testing.T) {
	run := func(defaultVal, siteAnswer string) string {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.keyboard-lock", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == KeyboardLock {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://keys.example/", `<!doctype html><html><body><script>
			window.__kl = "pending";
			Promise.all([
				navigator.permissions.query({name: "keyboard-lock"}).then((s) => s.state),
				navigator.keyboard.lock(["Escape"]).then(() => "ok", (e) => e.name)
			]).then((r) => { window.__kl = r.join(":"); });
		</script></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			Settle:         150 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		got, err := p.EvalConsole("window.__kl")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := run("allow", ""); got != `"granted:ok"` {
		t.Fatalf("default allow: got %q, want \"granted:ok\"", got)
	}
	if got := run("ask", ""); got != `"prompt:ok"` {
		t.Fatalf("default ask: got %q, want \"prompt:ok\"", got)
	}
	if got := run("block", ""); got != `"denied:NotAllowedError"` {
		t.Fatalf("default block: got %q, want \"denied:NotAllowedError\"", got)
	}
	if got := run("block", "granted"); got != `"granted:ok"` {
		t.Fatalf("block+granted: got %q, want \"granted:ok\"", got)
	}
	if got := run("allow", "denied"); got != `"denied:NotAllowedError"` {
		t.Fatalf("allow+denied: got %q, want \"denied:NotAllowedError\"", got)
	}
}

func TestSitePermissionPointerLock(t *testing.T) {
	run := func(defaultVal, siteAnswer string) string {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.pointer-lock", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == PointerLock {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://ptr.example/", `<!doctype html><html><body><div id="box"></div><script>
			window.__pl = "pending";
			(async () => {
				const q = (await navigator.permissions.query({name: "pointer-lock"})).state;
				const el = document.getElementById("box");
				try {
					await el.requestPointerLock();
					const locked = document.pointerLockElement === el;
					document.exitPointerLock();
					const cleared = document.pointerLockElement === null;
					window.__pl = q + ":ok:" + locked + ":" + cleared;
				} catch (e) {
					window.__pl = q + ":" + e.name + ":" + (document.pointerLockElement === null);
				}
			})();
		</script></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			Settle:         150 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		got, err := p.EvalConsole("window.__pl")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := run("allow", ""); got != `"granted:ok:true:true"` {
		t.Fatalf("default allow: got %q, want \"granted:ok:true:true\"", got)
	}
	if got := run("ask", ""); got != `"prompt:ok:true:true"` {
		t.Fatalf("default ask: got %q, want \"prompt:ok:true:true\"", got)
	}
	if got := run("block", ""); got != `"denied:NotAllowedError:true"` {
		t.Fatalf("default block: got %q, want \"denied:NotAllowedError:true\"", got)
	}
	if got := run("block", "granted"); got != `"granted:ok:true:true"` {
		t.Fatalf("block+granted: got %q, want \"granted:ok:true:true\"", got)
	}
	if got := run("allow", "denied"); got != `"denied:NotAllowedError:true"` {
		t.Fatalf("allow+denied: got %q, want \"denied:NotAllowedError:true\"", got)
	}
}

func TestSitePermissionNotifications(t *testing.T) {
	run := func(defaultVal, siteAnswer string) string {
		f := fetch.New()
		f.SetMode(f.Mode().With("site_permission.notifications", defaultVal))
		var perms Permissions
		if siteAnswer != "" {
			perms.Answer = func(_, kind string) string {
				if kind == Notifications {
					return siteAnswer
				}
				return ""
			}
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://notify.example/", `<!doctype html><html><body><script>
			window.__nt = "pending";
			navigator.permissions.query({name: "notifications"}).then((s) => {
				window.__nt = s.state + ":" + Notification.permission;
			});
		</script></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			Settle:         150 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		got, err := p.EvalConsole("window.__nt")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := run("ask", ""); got != `"prompt:default"` {
		t.Fatalf("default ask: got %q, want \"prompt:default\"", got)
	}
	if got := run("block", ""); got != `"denied:denied"` {
		t.Fatalf("default block: got %q, want \"denied:denied\"", got)
	}
	if got := run("allow", ""); got != `"granted:granted"` {
		t.Fatalf("default allow: got %q, want \"granted:granted\"", got)
	}
	if got := run("block", "granted"); got != `"granted:granted"` {
		t.Fatalf("block+granted: got %q, want \"granted:granted\"", got)
	}
	if got := run("allow", "denied"); got != `"denied:denied"` {
		t.Fatalf("allow+denied: got %q, want \"denied:denied\"", got)
	}
}

func TestSitePermissionAskPrompts(t *testing.T) {
	waitRes := func(p *Page) string {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			p.Tick()
			got, err := p.EvalConsole("window.__res")
			if err != nil {
				t.Fatal(err)
			}
			if got != `"pending"` || time.Now().After(deadline) {
				if got == `"pending"` && len(p.Console) > 0 {
					t.Logf("console: %+v", p.Console)
				}
				return got
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	run := func(setting, defaultVal, script string, grant bool) (string, int32) {
		var asked atomic.Int32
		f := fetch.New()
		f.SetMode(f.Mode().With(setting, defaultVal))
		perms := Permissions{
			Ask: func(_ context.Context, _ string, _ ...string) bool {
				asked.Add(1)
				return grant
			},
		}
		p, err := LoadHTMLWithOptions(t.Context(), "https://prompt.example/", `<!doctype html><html><body><video id="v"></video><script>`+script+`</script></body></html>`, Options{
			ViewportWidth:  400,
			ViewportHeight: 300,
			Fetcher:        f,
			Permissions:    perms,
			Float:          func(*Float) bool { return true },
			Settle:         200 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		return waitRes(p), asked.Load()
	}

	cases := []struct {
		name, setting, script, wantAllow, wantDeny string
	}{
		{"durable-storage", "site_permission.durable-storage", `window.__res="pending"; navigator.storage.persist().then((ok)=>{window.__res=String(ok);});`, `"true"`, `"false"`},
		{"window-placement", "site_permission.window-placement", `window.__res="pending"; window.getScreenDetails().then(()=>window.__res="ok",(e)=>window.__res=e.name);`, `"ok"`, `"NotAllowedError"`},
		{"local-fonts", "site_permission.local-fonts", `window.__res="pending"; window.queryLocalFonts().then(()=>window.__res="ok",(e)=>window.__res=e.name);`, `"ok"`, `"NotAllowedError"`},
		{"idle-detection", "site_permission.idle-detection", `window.__res="pending"; IdleDetector.requestPermission().then((s)=>window.__res=s);`, `"granted"`, `"prompt"`},
	}
	for _, tc := range cases {
		if got, n := run(tc.setting, "ask", tc.script, true); got != tc.wantAllow || n != 1 {
			t.Errorf("%s ask+grant: got %q asked=%d, want %s asked=1", tc.name, got, n, tc.wantAllow)
		}
		if got, n := run(tc.setting, "ask", tc.script, false); got != tc.wantDeny || n != 1 {
			t.Errorf("%s ask+deny: got %q asked=%d, want %s asked=1", tc.name, got, n, tc.wantDeny)
		}
		if got, n := run(tc.setting, "block", tc.script, true); n != 0 {
			t.Errorf("%s block: got %q asked=%d, want asked=0", tc.name, got, n)
		}
	}

	// auto-picture-in-picture: video.requestPictureInPicture() triggers Ask when default is "ask" and no gesture.
	var asked atomic.Int32
	f := fetch.New()
	f.SetMode(f.Mode().With("site_permission.auto-picture-in-picture", "ask"))
	p, err := LoadHTMLWithOptions(t.Context(), "https://prompt.example/", `<!doctype html><html><body><video id="v"></video><script>
		const v = document.getElementById("v");
		Object.defineProperty(v, "readyState", { value: 4 });
		Object.defineProperty(v, "videoWidth", { value: 320 });
		Object.defineProperty(v, "videoHeight", { value: 180 });
		window.__res = "pending";
		v.requestPictureInPicture().then(() => { window.__res = "ok"; }, (e) => { window.__res = e.name; });
	</script></body></html>`, Options{
		ViewportWidth:  400,
		ViewportHeight: 300,
		Fetcher:        f,
		Permissions: Permissions{
			Ask: func(_ context.Context, _ string, kinds ...string) bool {
				for _, k := range kinds {
					if k == AutoPictureInPicture {
						asked.Add(1)
					}
				}
				return false
			},
		},
		Float:  func(*Float) bool { return true },
		Settle: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got := waitRes(p); got != `"NotAllowedError"` || asked.Load() != 1 {
		t.Errorf("auto-pip ask+deny: got %q asked=%d, want \"NotAllowedError\" asked=1", got, asked.Load())
	}
	fBlock := fetch.New()
	fBlock.SetMode(fBlock.Mode().With("site_permission.auto-picture-in-picture", "block"))
	var askedBlock atomic.Int32
	pBlock, err := LoadHTMLWithOptions(t.Context(), "https://prompt.example/", `<!doctype html><html><body><video id="v"></video><script>
		const v = document.getElementById("v");
		Object.defineProperty(v, "readyState", { value: 4 });
		Object.defineProperty(v, "videoWidth", { value: 320 });
		Object.defineProperty(v, "videoHeight", { value: 180 });
		window.__res = "pending";
		v.requestPictureInPicture().then(() => { window.__res = "ok"; }, (e) => { window.__res = e.name; });
	</script></body></html>`, Options{
		ViewportWidth:  400,
		ViewportHeight: 300,
		Fetcher:        fBlock,
		Permissions: Permissions{
			Ask: func(_ context.Context, _ string, _ ...string) bool { askedBlock.Add(1); return true },
		},
		Float:  func(*Float) bool { return true },
		Settle: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer pBlock.Close()
	if got := waitRes(pBlock); got != `"NotAllowedError"` || askedBlock.Load() != 0 {
		t.Errorf("auto-pip block: got %q asked=%d, want \"NotAllowedError\" asked=0", got, askedBlock.Load())
	}
}









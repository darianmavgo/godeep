package content

import (
	"net/url"

	"godeep/pkg/web/fetch"
)

// What the person can forbid or allow a site at chrome://settings/content that no
// page asks for. The site is that in the address bar, for its frames too.
const (
	JavaScript           = "javascript"
	Images               = "images"
	Popups               = "popups" // windows without a click
	MixedScript          = "mixed-script"
	Autoplay             = "autoplay"
	Cookies              = "cookies"
	AutomaticFullscreen  = "automatic-fullscreen"
	AutoPictureInPicture = "auto-picture-in-picture"
	DurableStorage       = "persistent-storage"
	StorageAccess        = "storage-access"
	WindowPlacement      = "window-management"
	SpeakerSelection     = "speaker-selection"
	LocalFonts           = "local-fonts"
	IdleDetection        = "idle-detection"
	KeyboardLock         = "keyboard-lock"
	PointerLock          = "pointer-lock"
)

// told is what the person has said of kind for the page's site: "granted",
// "denied" or, where nobody can say, "".
func (a *asks) told(kind string) string {
	if a == nil || a.Answer == nil || a.site == "" {
		return ""
	}
	return a.Answer(a.site, kind)
}

// siteAsks is what a document at u may ask for.
func (opt *Options) siteAsks(u *url.URL, secure bool) *asks {
	if opt.IframeDepth > 0 {
		return opt.asks
	}
	a := &asks{Permissions: opt.Permissions, safe: secure}
	if (u.Scheme == "https" || u.Scheme == "http") && !opt.Opaque {
		a.site = fetch.Origin(u)
	}
	return a
}

// refuseScript notes that the page has a script that the person has forbidden.
func (p *Page) refuseScript() {
	if p.scriptsRefused || p.win == nil {
		return
	}
	p.scriptsRefused = true
	p.win.ws.ask(WindowAsk{Do: WindowScripts, Window: p.win.top()})
}

// automaticFullscreenAllowed reports whether site_permission.automatic-fullscreen
// or a per-site rule permits requestFullscreen() without transient user activation.
func (p *Page) automaticFullscreenAllowed() bool {
	switch p.asks.told(AutomaticFullscreen) {
	case "granted":
		return true
	case "denied":
		return false
	}
	return p.fetcher != nil && p.fetcher.Mode().Get("site_permission.automatic-fullscreen") == "allow"
}

// autoPictureInPictureAllowed reports whether site_permission.auto-picture-in-picture
// or a per-site rule permits entering Picture-in-Picture without transient user activation.
func (p *Page) autoPictureInPictureAllowed() bool {
	switch p.asks.told(AutoPictureInPicture) {
	case "granted":
		return true
	case "denied":
		return false
	}
	return p.fetcher != nil && p.fetcher.Mode().Get("site_permission.auto-picture-in-picture") == "allow"
}

// sitePermissionState resolves a permission kind ("granted", "denied", or "prompt")
// from per-site answers first and then the mode's site_permission.<key> default.
func (p *Page) sitePermissionState(kind, modeKey string) string {
	if s := p.asks.told(kind); s != "" {
		return s
	}
	if p.fetcher != nil {
		switch p.fetcher.Mode().Get(modeKey) {
		case "block":
			return "denied"
		case "allow":
			return "granted"
		}
	}
	return "prompt"
}


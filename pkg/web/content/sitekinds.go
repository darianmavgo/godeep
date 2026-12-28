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
	if s := a.borrowed(kind); s != "" {
		return s
	}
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
	a := &asks{Permissions: opt.Permissions, safe: secure, at: SiteOf(u.String())}
	if opt.Broadcast != nil {
		a.lent = &opt.Broadcast.lent
	}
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

// sitePermissionModeKey returns the mode-table key for a site permission kind.
func sitePermissionModeKey(kind string) string {
	switch kind {
	case Notifications:
		return "site_permission.notifications"
	case DurableStorage:
		return "site_permission.durable-storage"
	case StorageAccess:
		return "site_permission.storage-access"
	case WindowPlacement:
		return "site_permission.window-placement"
	case SpeakerSelection:
		return "site_permission.speaker-selection"
	case LocalFonts:
		return "site_permission.local-fonts"
	case IdleDetection:
		return "site_permission.idle-detection"
	case KeyboardLock:
		return "site_permission.keyboard-lock"
	case PointerLock:
		return "site_permission.pointer-lock"
	case AutoPictureInPicture:
		return "site_permission.auto-picture-in-picture"
	}
	return ""
}

// sitePermissionState resolves a permission kind ("granted", "denied", or "prompt")
// from document denials first, then per-site answers, then the mode's
// site_permission.<key> default.
func (p *Page) sitePermissionState(kind, modeKey string) string {
	if p.asks != nil && p.asks.denies(kind) {
		return "denied"
	}
	if s := p.asks.told(kind); s != "" {
		return s
	}
	if p.fetcher != nil && modeKey != "" {
		switch p.fetcher.Mode().Get(modeKey) {
		case "block":
			return "denied"
		case "allow":
			return "granted"
		}
	}
	return "prompt"
}

// popupsAllowed reports whether site_permission.popups or a per-site rule
// permits pop-ups without transient user activation.
func (p *Page) popupsAllowed() bool {
	if p.origin == "devtools://devtools" { // allowlisted_primary_schemes: a recording that is loaded has a window
		return true
	}
	switch p.asks.told(Popups) {
	case "granted":
		return true
	case "denied":
		return false
	}
	return p.fetcher != nil && p.fetcher.Mode().Get("site_permission.popups") == "allow"
}

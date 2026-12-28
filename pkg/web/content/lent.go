package content

import (
	"maps"
	"net/url"
	"slices"
	"sync"

	"godeep/pkg/web/fetch"
)

// Permissions that a client of the developer tools gives and takes, instead of what the
// person has answered (Browser.grantPermissions; permission_overrides.cc in Chromium).
// They are of one run and one profile, and are never kept: the client gives them back,
// at the latest when its session ends.

// lentOf are the permissions, by the protocol's names, of what navigator.permissions and the
// kinds of Permissions call them. What isn't here can't be lent.
var lentOf = map[string]string{
	"geolocation": "geolocation", Notifications: "notifications", "push": "notifications", "midi": "midi",
	Camera: "videoCapture", Microphone: "audioCapture", "background-fetch": "backgroundFetch", "background-sync": "backgroundSync",
	DurableStorage: "durableStorage", "ambient-light-sensor": "sensors", "accelerometer": "sensors", "gyroscope": "sensors", "magnetometer": "sensors",
	"screen-wake-lock": "wakeLockScreen", "system-wake-lock": "wakeLockSystem", "nfc": "nfc", "display-capture": "displayCapture",
	"payment-handler": "paymentHandler", ClipboardRead: "clipboardReadWrite", "clipboard-write": "clipboardSanitizedWrite",
	IdleDetection: "idleDetection", "periodic-background-sync": "periodicBackgroundSync", StorageAccess: "storageAccess",
	WindowPlacement: "windowManagement", LocalFonts: "localFonts", "captured-surface-control": "capturedSurfaceControl",
	SpeakerSelection: "speakerSelection", KeyboardLock: "keyboardLock", PointerLock: "pointerLock", AutomaticFullscreen: "automaticFullscreen",
	"web-app-installation": "webAppInstallation", "local-network-access": "localNetworkAccess", LocalNetwork: "localNetwork", LoopbackNetwork: "loopbackNetwork",
}

// unasked are those of them that aren't a feature that a frame may be denied.
var unasked = []string{"background-fetch", "background-sync", "periodic-background-sync", "payment-handler", "push", DurableStorage, Notifications}

type lentKey struct{ site, permission string } // site "": all

type lent struct {
	mu  sync.Mutex
	all map[lentKey]string // granted, denied or prompt
}

func (l *lent) set(site, permission, state string) {
	if l.all == nil {
		l.all = map[lentKey]string{}
	}
	l.all[lentKey{site, permission}] = state
	// More of MIDI goes with it, and less without it.
	if permission == "midi" && state != "granted" {
		l.all[lentKey{site, "midiSysex"}] = state
	} else if permission == "midiSysex" && state == "granted" {
		l.all[lentKey{site, "midi"}] = state
	}
}

func (l *lent) state(site, kind string) string {
	if l == nil {
		return ""
	}
	permission := lentOf[kind]
	if permission == "" {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.all[lentKey{site, permission}]
	if !ok {
		s = l.all[lentKey{"", permission}]
	}
	if s == "denied" && kind == StorageAccess {
		return "prompt" // sites aren't told of that one
	}
	return s
}

// Lend has the permission be granted, denied or prompt for the origin site, or for all if
// that is empty.
func (b *BroadcastBus) Lend(site, permission, state string) {
	b.lent.mu.Lock()
	b.lent.set(site, permission, state)
	b.lent.mu.Unlock()
	b.lentChanged()
}

// LendOnly grants those of all permissions that are in granted, and denies the others.
func (b *BroadcastBus) LendOnly(site string, all, granted []string) {
	b.lent.mu.Lock()
	for _, p := range all {
		state := "denied"
		if slices.Contains(granted, p) {
			state = "granted"
		}
		b.lent.set(site, p, state)
	}
	b.lent.mu.Unlock()
	b.lentChanged()
}

// LentBack ends all that Lend and LendOnly did.
func (b *BroadcastBus) LentBack() {
	b.lent.mu.Lock()
	had := len(b.lent.all) > 0
	b.lent.all = nil
	b.lent.mu.Unlock()
	if had {
		b.lentChanged()
	}
}

// lentChanged has the pages look at their PermissionStatus objects again.
func (b *BroadcastBus) lentChanged() {
	b.mu.RLock()
	pages := slices.Collect(maps.Keys(b.pages))
	b.mu.RUnlock()
	for _, p := range pages {
		p.post(func() {
			if p.Runtime != nil {
				_, _ = p.Runtime.Call("__permissionsChanged")
			}
		})
	}
}

// borrowed is what a client of the developer tools lets the document have of kind, "" if it
// has said nothing.
func (a *asks) borrowed(kind string) string {
	if a == nil || a.lent == nil {
		return ""
	}
	s := a.lent.state(a.at, kind)
	if s != "" && a.may != nil && !slices.Contains(unasked, kind) && !a.may(kind) {
		return "denied"
	}
	return s
}

// PermissionOf is the protocol's name for what navigator.permissions calls name, or "".
func PermissionOf(name string) string {
	if name == AutomaticFullscreen {
		return ""
	}
	return lentOf[name]
}

// SiteOf is the origin that at is of, "" if it is of none that can be lent something.
func SiteOf(at string) string {
	u, err := url.Parse(at)
	if err != nil {
		return ""
	}
	switch u.Scheme {
	case "http", "https":
		return fetch.Origin(u)
	case "file":
		return "file://"
	}
	return ""
}

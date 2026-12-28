package devtools

import (
	"cmp"
	"errors"
	"slices"

	"godeep/pkg/web/content"
)

// Permissions that a client lends pages in place of what the person has answered, and
// Global Privacy Control (content/browser/devtools/protocol/browser_handler.cc). None of it is
// kept: it ends with the session, and nothing of the person's answers is touched.

func init() { Join("Browser", newLender) }

// lendable are the names of Browser.PermissionType.
var lendable = []string{
	"ar", "audioCapture", "automaticFullscreen", "backgroundFetch", "backgroundSync", "cameraPanTiltZoom", "capturedSurfaceControl",
	"clipboardReadWrite", "clipboardSanitizedWrite", "displayCapture", "durableStorage", "geolocation", "handTracking", "idleDetection",
	"keyboardLock", "localFonts", "localNetwork", "localNetworkAccess", "loopbackNetwork", "midi", "midiSysex", "nfc", "notifications",
	"paymentHandler", "periodicBackgroundSync", "pointerLock", "protectedMediaIdentifier", "sensors", "smartCard", "speakerSelection",
	"storageAccess", "vr", "wakeLockScreen", "wakeLockSystem", "webAppInstallation", "webPrinting", "windowManagement", "videoCapture",
}

// lent are the profiles that a session has lent something, of its goroutine alone.
type lent struct {
	s  *Session
	to []*content.BroadcastBus
}

func newLender(s *Session) Part {
	l := &lent{s: s}
	return Part{
		Commands: Commands{
			"grantPermissions":        l.grant,
			"setPermission":           l.set,
			"resetPermissions":        l.reset,
			"getGlobalPrivacyControl": func(*Call) (any, error) { return s.privacy(nil) },
			"setGlobalPrivacyControl": func(c *Call) (any, error) {
				var in struct {
					GPC bool `json:"gpc"`
				}
				if err := c.Bind(&in); err != nil {
					return nil, err
				}
				return s.privacy(&in.GPC)
			},
		},
		Close: func() {
			for _, b := range l.to {
				b.LentBack()
			}
			if b := s.whole(); b != nil {
				b.setPrivacy(nil)
			}
		},
	}
}

// browser is the one that the target of s is in, or nil if the client can't reach that.
func (s *Session) browser() *Browser {
	if w, ok := s.target.(Whole); ok {
		return w.Browser()
	}
	if i, ok := s.target.(inspected); ok && i.Kind() == "iframe" && s.from != nil {
		return cmp.Or(s.from.whole(), s.from.browser())
	}
	return nil
}

// in is inProfile for what is lent there.
func (l *lent) in(c *Call, id string, then func(*content.BroadcastBus) error) (any, error) {
	return l.s.inProfile(c, id, func(b *content.BroadcastBus) error { return l.done(b, then) })
}

// inProfile finds the profile with an id, and calls then with it. Without a browser there is
// only that of the page.
func (s *Session) inProfile(c *Call, id string, then func(*content.BroadcastBus) error) (any, error) {
	b := s.browser()
	if b == nil {
		if s.page == nil || s.page.Shared() == nil {
			return nil, errors.New("Browser context management is not supported.")
		}
		bus := s.page.Shared()
		if id != "" && id != bus.ID() {
			return nil, invalid("Failed to find browser context for id %s", id)
		}
		return nil, then(bus)
	}
	answer := c.Later()
	b.host.Do(func() {
		p := b.profile(id)
		s.target.Do(func(*content.Page) { // that of s
			if p == nil {
				answer(nil, invalid("Failed to find browser context for id %s", id))
				return
			}
			if s.over {
				answer(nil, notAllowed)
				return
			}
			answer(nil, then(p.Bus))
		})
	})
	return nil, nil
}

func (l *lent) done(b *content.BroadcastBus, then func(*content.BroadcastBus) error) error {
	if l.s.over {
		return notAllowed
	}
	err := then(b)
	if err == nil && !slices.Contains(l.to, b) {
		l.to = append(l.to, b)
	}
	return err
}

// siteOf reads an origin that a client gives, "" if it gives none.
func siteOf(origin *string) (string, error) {
	if origin == nil {
		return "", nil
	}
	site := content.SiteOf(*origin)
	if site == "" {
		return "", invalid("Permission can't be granted to opaque origins.")
	}
	return site, nil
}

func (l *lent) grant(c *Call) (any, error) {
	var in struct {
		Permissions []string `json:"permissions"`
		Origin      *string  `json:"origin"`
		Context     string   `json:"browserContextId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	return l.in(c, in.Context, func(b *content.BroadcastBus) error {
		for _, p := range in.Permissions {
			if !slices.Contains(lendable, p) {
				return invalid("Unknown permission type: %s", p)
			}
		}
		site, err := siteOf(in.Origin)
		if err == nil {
			b.LendOnly(site, lendable, in.Permissions)
		}
		return err
	})
}

func (l *lent) set(c *Call) (any, error) {
	var in struct {
		Permission permissionWish `json:"permission"`
		Setting    string         `json:"setting"`
		Origin     *string        `json:"origin"`
		Embedded   *string        `json:"embeddedOrigin"`
		Context    string         `json:"browserContextId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	return l.in(c, in.Context, func(b *content.BroadcastBus) error {
		permission, err := in.Permission.named()
		if err != nil {
			return err
		}
		if in.Setting != "granted" && in.Setting != "denied" && in.Setting != "prompt" {
			return invalid("Unknown permission setting: %s", in.Setting)
		}
		site, err := siteOf(in.Origin)
		if in.Origin != nil && err == nil {
			_, err = siteOf(in.Embedded)
		}
		if err == nil {
			b.Lend(site, permission, in.Setting)
		}
		return err
	})
}

func (l *lent) reset(c *Call) (any, error) {
	var in struct {
		Context string `json:"browserContextId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	return l.in(c, in.Context, func(b *content.BroadcastBus) error {
		b.LentBack()
		return nil
	})
}

// permissionWish is Browser.PermissionDescriptor.
type permissionWish struct {
	Name           string `json:"name"`
	Sysex          bool   `json:"sysex"`
	UserVisible    bool   `json:"userVisibleOnly"`
	Unsanitized    bool   `json:"allowWithoutSanitization"`
	WithoutGesture bool   `json:"allowWithoutGesture"`
	PanTiltZoom    bool   `json:"panTiltZoom"`
}

func (w *permissionWish) named() (string, error) {
	switch w.Name {
	case "camera":
		if w.PanTiltZoom {
			return "cameraPanTiltZoom", nil
		}
	case "midi":
		if w.Sysex {
			return "midiSysex", nil
		}
	case "push":
		if !w.UserVisible {
			return "", invalid("Push Permission without userVisibleOnly:true isn't supported")
		}
	case "clipboard-write":
		if w.Unsanitized {
			return "clipboardReadWrite", nil
		}
	case "fullscreen":
		if !w.WithoutGesture {
			return "", invalid("Fullscreen Permission only supports allowWithoutGesture:true")
		}
		return "automaticFullscreen", nil
	}
	name := content.PermissionOf(w.Name)
	if name == "" {
		return "", invalid("Invalid PermissionDescriptor name: %s", w.Name)
	}
	return name, nil
}

// privacy sets Global Privacy Control, if to isn't nil, and says how it is.
func (s *Session) privacy(to *bool) (any, error) {
	b := s.whole()
	if b == nil {
		return nil, errors.New("Browser agent host required")
	}
	if to != nil {
		b.setPrivacy(to)
	}
	return map[string]any{"gpc": *cmp.Or(b.gpc, new(bool))}, nil
}

func (b *Browser) setPrivacy(to *bool) {
	b.gpc = to
	for _, p := range b.profiles {
		p.Fetcher.PrivacyControl.Store(to)
	}
}

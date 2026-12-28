package devtools

import (
	"cmp"
	"image/color"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/v8"
)

// Emulation: the device toolbar, and what Rendering and Sensors have a page believe
// (Chromium's content/browser/devtools/protocol/emulation_handler.cc and blink's
// inspector_emulation_agent.cc). A command that Gomium can't do yet says so.

func init() { Register("Emulation", newEmulation) }

// DeviceKeeper is what a Target has too if it is a window: that keeps the device for the
// pages to come, shows the page as Page.ShownScale and Page.ViewSize say, and forgets it
// with nil. The session tells the page itself.
type DeviceKeeper interface{ Emulate(*content.Emulation) }

// Network has the command too, for its drawer of conditions, and hands it on.
func init() {
	Join("Network", func(s *Session) Part {
		return Part{Commands: Commands{"setUserAgentOverride": func(c *Call) (any, error) { return s.device.userAgent(c) }}}
	})
}

type emulation struct {
	s        *Session
	now      content.Emulation
	id       fetch.Identity // of now
	platform string
	on       bool // now has something
	time     virtualTime
	sensors  int  // how many there have been
	tilts    bool // the relative orientation is that of the DeviceOrientation domain
}

func newEmulation(s *Session) Part {
	e := &emulation{s: s}
	s.device = e
	return Part{
		Commands: Commands{
			"canEmulate":                        func(*Call) (any, error) { return map[string]bool{"result": true}, nil },
			"setDeviceMetricsOverride":          e.metrics,
			"clearDeviceMetricsOverride":        e.clearMetrics,
			"setTouchEmulationEnabled":          e.touch,
			"setEmitTouchEventsForMouse":        e.emit,
			"setEmulatedMedia":                  e.media,
			"setUserAgentOverride":              e.userAgent,
			"setNavigatorOverrides":             e.navigator,
			"setHardwareConcurrencyOverride":    e.cpus,
			"setScriptExecutionDisabled":        e.scripts,
			"setTimezoneOverride":               e.zone,
			"setLocaleOverride":                 e.locale,
			"setCPUThrottlingRate":              e.slow,
			"setGeolocationOverride":            e.place,
			"clearGeolocationOverride":          e.noPlace,
			"setIdleOverride":                   e.idle,
			"clearIdleOverride":                 e.noIdle,
			"setDefaultBackgroundColorOverride": e.backdrop,
			"resetPageScaleFactor":              e.ownScale,
			"setPageScaleFactor":                e.ownScale,
			"setEmulatedVisionDeficiency":       e.vision,
			"setEmulatedOSTextScale":            e.textScale,
			"setSafeAreaInsetsOverride":         e.insets,
			"setCPUPerformanceOverride":         e.tier,
			"setAutoDarkModeOverride":           e.darken,
			"setDataSaverOverride":              e.saver,
			"setFocusEmulationEnabled":          e.flag("enabled", func(n *content.Emulation) *bool { return &n.Focus }),
			"setScrollbarsHidden":               e.flag("hidden", func(n *content.Emulation) *bool { return &n.NoBars }),
			"setDocumentCookieDisabled":         e.flag("disabled", func(n *content.Emulation) *bool { return &n.NoCookies }),
			"setDisabledImageTypes":             e.images,
			"setVirtualTimePolicy":              e.virtualTime,
			"setAutomationOverride":             e.flag("enabled", func(n *content.Emulation) *bool { return &n.Driven }),
		},
		Page: func(p *content.Page) {
			if e.on && p != nil {
				p.Emulate(e.made())
			}
		},
		Close: func() {
			e.leave()
			e.time.leave()
			if e.on {
				e.tell(nil)
			}
		},
	}
}

// idle has IdleDetector find the person and the screen so.
func (e *emulation) idle(c *Call) (any, error) {
	var in struct {
		Active   bool `json:"isUserActive"`
		Unlocked bool `json:"isScreenUnlocked"`
	}
	if err := cmp.Or(need(c, "isUserActive"), need(c, "isScreenUnlocked"), c.Bind(&in)); err != nil {
		return nil, err
	}
	e.now.Idle = []string{"idle", "locked"}
	if in.Active {
		e.now.Idle[0] = "active"
	}
	if in.Unlocked {
		e.now.Idle[1] = "unlocked"
	}
	e.apply()
	return nil, nil
}

func (e *emulation) noIdle(*Call) (any, error) {
	if e.now.Idle != nil {
		e.now.Idle = nil
		e.apply()
	}
	return nil, nil
}

// backdrop is what pictures of the page have where it has no background.
func (e *emulation) backdrop(c *Call) (any, error) {
	var in struct {
		Color *struct {
			R, G, B int
			A       *float64
		}
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	was := e.now.Backdrop
	e.now.Backdrop = nil
	if in.Color != nil {
		part := func(v int) uint8 { return uint8(min(max(v, 0), 255)) }
		a := 255
		if in.Color.A != nil {
			a = int(math.Round(255 * *in.Color.A))
		}
		e.now.Backdrop = &color.NRGBA{R: part(in.Color.R), G: part(in.Color.G), B: part(in.Color.B), A: part(a)}
	}
	if was != nil || in.Color != nil {
		e.apply()
	}
	return nil, nil
}

// saver says whether the person wants pages to load little; without a value the browser does.
func (e *emulation) saver(c *Call) (any, error) {
	var a struct {
		On bool `json:"dataSaverEnabled"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if e.now.SaveData != a.On {
		e.now.SaveData = a.On
		e.apply()
	}
	return nil, nil
}

// ownScale gives the page the scale of a person's pinch, or without one its own again.
func (e *emulation) ownScale(c *Call) (any, error) {
	var in struct{ PageScaleFactor float64 }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if p := e.s.Page(); in.PageScaleFactor > 0 {
		p.SetScale(in.PageScaleFactor)
	} else {
		p.ResetScale()
	}
	return nil, nil
}

// flag is a command that switches the setting at with its parameter name.
func (e *emulation) flag(name string, at func(*content.Emulation) *bool) Command {
	return func(c *Call) (any, error) {
		m := map[string]rawValue{}
		if err := c.Bind(&m); err != nil {
			return nil, err
		}
		v := string(m[name])
		if v != "true" && v != "false" {
			if err := need(c, name); err != nil {
				return nil, err
			}
			return nil, &Error{Code: invalidParams, Message: "Invalid parameters", Data: "Failed to deserialize params." + name + " - BINDINGS: bool value expected"}
		}
		if on := at(&e.now); *on != (v == "true") {
			*on = v == "true"
			e.apply()
		}
		return nil, nil
	}
}

// darken switches automatic dark mode, which without the tools is off.
func (e *emulation) darken(c *Call) (any, error) {
	var a struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if e.now.Darken != a.Enabled {
		e.now.Darken = a.Enabled
		e.apply()
	}
	return nil, nil
}

func (e *emulation) vision(c *Call) (any, error) {
	var a struct {
		Type string `json:"type"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "type"); err != nil {
		return nil, err
	}
	if a.Type == "none" {
		a.Type = ""
	} else if !content.Vision(a.Type) {
		return nil, invalid("Unknown vision deficiency type")
	}
	if e.now.Vision != a.Type {
		e.now.Vision = a.Type
		e.apply()
	}
	return nil, nil
}

type rawValue string

func (r *rawValue) UnmarshalJSON(b []byte) error { *r = rawValue(b); return nil }

// made is a copy of what is asked for now, or nil: pages keep theirs unchanged.
func (e *emulation) made() *content.Emulation {
	if !e.on {
		return nil
	}
	n := e.now
	if n.Platform = e.platform; e.id != (fetch.Identity{}) {
		id := e.id
		n.Identity = &id
	}
	return &n
}

// apply tells the page and the window what e is now.
func (e *emulation) apply() {
	n := &e.now
	e.on = n.Time != nil || n.TextSize > 0 || n.FixedSize > 0 || n.Families != nil || n.NoLocalFonts || n.Darken || n.Metrics || n.Touch > 0 || n.Mouse || n.Media != "" || len(n.Is) > 0 || n.CPUs > 0 || n.NoJS ||
		n.Zone != "" || n.Locale != "" || n.Slow > 1 || n.Place != nil ||
		n.Vision != "" || n.Focus || n.NoBars || n.NoCookies || n.Driven || len(n.Insets) > 0 || n.TextScale > 0 || len(n.NoImages) > 0 || n.SaveData || n.Crease != nil || n.Posture != "" || len(n.Sensors) > 0 || n.Tilts > 0 || n.Tier != "" ||
		e.platform != "" || e.id != (fetch.Identity{})
	e.tell(e.made())
}

func (e *emulation) tell(n *content.Emulation) {
	if w, ok := e.s.target.(DeviceKeeper); ok {
		w.Emulate(n)
	}
	if p := e.s.page; p != nil {
		p.Emulate(n)
	}
}

const (
	mostSize  = 10000000
	mostScale = 10
)

var orientations = map[string]string{"portraitPrimary": "portrait-primary", "portraitSecondary": "portrait-secondary",
	"landscapePrimary": "landscape-primary", "landscapeSecondary": "landscape-secondary"}

func (e *emulation) metrics(c *Call) (any, error) {
	var a struct {
		Width             int      `json:"width"`
		Height            int      `json:"height"`
		Ratio             float64  `json:"deviceScaleFactor"`
		Mobile            bool     `json:"mobile"`
		Scale             *float64 `json:"scale"`
		ScreenWidth       int      `json:"screenWidth"`
		ScreenHeight      int      `json:"screenHeight"`
		X                 *int     `json:"positionX"`
		Y                 *int     `json:"positionY"`
		ScreenOrientation *struct {
			Type  string `json:"type"`
			Angle int    `json:"angle"`
		} `json:"screenOrientation"`
		Posture *struct {
			Type string `json:"type"`
		} `json:"devicePosture"`
		Feature       *displayFeature `json:"displayFeature"`
		ScrollbarType string          `json:"scrollbarType"`
		ViewportMeta  string          `json:"viewportMeta"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "width", "height", "deviceScaleFactor", "mobile"); err != nil {
		return nil, err
	}
	outside := func(v int) bool { return v < 0 || v > mostSize }
	x, y := 0, 0
	if a.X != nil {
		x = *a.X
	}
	if a.Y != nil {
		y = *a.Y
	}
	scale := 1.0
	if a.Scale != nil {
		scale = *a.Scale
	}
	switch {
	case outside(a.ScreenWidth) || outside(a.ScreenHeight):
		return nil, invalid("Screen width and height values must be positive, not greater than %d", mostSize)
	case x < 0 || y < 0 || x > a.ScreenWidth || y > a.ScreenHeight:
		return nil, invalid("View position should be on the screen")
	case outside(a.Width) || outside(a.Height):
		return nil, invalid("Width and height values must be positive, not greater than %d", mostSize)
	case a.Ratio < 0 || a.Ratio > math.MaxFloat32:
		return nil, invalid("deviceScaleFactor must be finite and non-negative")
	case a.Ratio != 0 && (a.Ratio < 0.01 || a.Ratio > 100):
		return nil, invalid("deviceScaleFactor must be zero or between 0.01 and 100")
	case scale <= 0 || scale > mostScale:
		return nil, invalid("scale must be positive, not greater than %d", mostScale)
	}
	n := e.now
	n.Orientation, n.Angle = "", 0
	n.Crease = nil
	if a.Feature != nil {
		var err error
		if n.Crease, err = a.Feature.in(a.Width, a.Height); err != nil {
			return nil, err
		}
	}
	if a.Posture != nil {
		if a.Posture.Type != "folded" && a.Posture.Type != "continuous" {
			return nil, invalid("Invalid posture type")
		}
		n.Posture = a.Posture.Type
	}
	if o := a.ScreenOrientation; o != nil {
		if n.Orientation = orientations[o.Type]; n.Orientation == "" {
			return nil, invalid("Invalid screen orientation type value")
		}
		if n.Angle = o.Angle; o.Angle < 0 || o.Angle >= 360 {
			return nil, invalid("Screen orientation angle must be non-negative, less than 360")
		}
	}
	switch a.ScrollbarType {
	case "", "default":
		n.Overlay = a.Mobile
	case "overlay", "classic":
		n.Overlay = a.ScrollbarType == "overlay"
	default:
		return nil, invalid("Invalid scrollbarType: %s", a.ScrollbarType)
	}
	n.Metrics, n.Mobile, n.Meta = true, a.Mobile, a.Mobile || a.ViewportMeta == "enable"
	n.Width, n.Height, n.Ratio, n.Scale = float64(a.Width), float64(a.Height), a.Ratio, scale
	n.ScreenW, n.ScreenH = float64(a.ScreenWidth), float64(a.ScreenHeight)
	n.Placed, n.X, n.Y = a.X != nil && a.Y != nil, float64(x), float64(y)
	e.now = n
	e.apply()
	return nil, nil
}

func (e *emulation) clearMetrics(*Call) (any, error) {
	n := &e.now
	if !n.Metrics && n.Posture == "" && n.Crease == nil {
		return nil, nil
	}
	n.Posture, n.Crease = "", nil
	n.Metrics, n.Mobile, n.Meta, n.Overlay, n.Placed, n.Orientation, n.Angle = false, false, false, false, false, "", 0
	n.Width, n.Height, n.Ratio, n.Scale, n.ScreenW, n.ScreenH, n.X, n.Y = 0, 0, 0, 0, 0, 0, 0, 0
	e.apply()
	return nil, nil
}

func (e *emulation) touch(c *Call) (any, error) {
	var a struct {
		Enabled bool `json:"enabled"`
		Points  *int `json:"maxTouchPoints"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "enabled"); err != nil {
		return nil, err
	}
	points := 1
	if a.Points != nil {
		points = *a.Points
	}
	if points < 1 {
		return nil, invalid("Touch points must be greater than 0")
	}
	if !a.Enabled {
		points = 0
	}
	if e.now.Touch != points {
		e.now.Touch = points
		e.apply()
	}
	return nil, nil
}

func (e *emulation) emit(c *Call) (any, error) {
	var a struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "enabled"); err != nil {
		return nil, err
	}
	if e.now.Mouse != a.Enabled {
		e.now.Mouse = a.Enabled
		e.apply()
	}
	return nil, nil
}

// mediaCan are the features that can be said to be something else, and their values.
var mediaCan = map[string]string{
	"color-gamut":                  "srgb p3 rec2020",
	"forced-colors":                "none active",
	"prefers-color-scheme":         "light dark",
	"prefers-contrast":             "no-preference more less custom",
	"prefers-reduced-data":         "no-preference reduce",
	"prefers-reduced-motion":       "no-preference reduce",
	"prefers-reduced-transparency": "no-preference reduce",
}

func (e *emulation) media(c *Call) (any, error) {
	var a struct {
		Media    string `json:"media"`
		Features *[]struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"features"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	is := map[string]string{} // without features, those from before are gone too
	if a.Features != nil {
		for _, f := range *a.Features {
			if delete(is, f.Name); slices.Contains(strings.Fields(mediaCan[f.Name]), f.Value) {
				is[f.Name] = f.Value
			}
		}
	}
	e.now.Media, e.now.Is = strings.ToLower(a.Media), is
	e.apply()
	return nil, nil
}

type brand struct {
	Brand   string `json:"brand"`
	Version string `json:"version"`
}

// headerValue reports whether s can stand in a header.
func headerValue(s string) bool { return !strings.ContainsAny(s, "\x00\r\n") }

// plainText reports whether s can be a string of a client hint.
func plainText(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r > 0x7e })
}

var hintEscape = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

func hintText(s string) string { return `"` + hintEscape.Replace(s) + `"` }

func hintFlag(v bool) string {
	if v {
		return "?1"
	}
	return "?0"
}

func (e *emulation) userAgent(c *Call) (any, error) {
	var a struct {
		UserAgent string `json:"userAgent"`
		Languages string `json:"acceptLanguage"`
		Platform  string `json:"platform"`
		Metadata  *struct {
			Brands          *[]brand  `json:"brands"`
			FullVersionList *[]brand  `json:"fullVersionList"`
			FullVersion     *string   `json:"fullVersion"`
			Platform        string    `json:"platform"`
			PlatformVersion string    `json:"platformVersion"`
			Architecture    string    `json:"architecture"`
			Model           string    `json:"model"`
			Mobile          bool      `json:"mobile"`
			Bitness         *string   `json:"bitness"`
			Wow64           *bool     `json:"wow64"`
			FormFactors     *[]string `json:"formFactors"`
		} `json:"userAgentMetadata"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "userAgent"); err != nil {
		return nil, err
	}
	if !headerValue(a.UserAgent) {
		return nil, invalid("Invalid characters found in userAgent")
	} else if !headerValue(a.Languages) {
		return nil, invalid("Invalid characters found in acceptLanguage")
	}
	id := fetch.Identity{UserAgent: a.UserAgent, Languages: a.Languages}
	if m := a.Metadata; m != nil {
		if a.UserAgent == "" {
			return nil, invalid("Empty userAgent invalid with userAgentMetadata provided")
		}
		h := e.s.page.BrowserHints()
		for i, l := range []*[]brand{m.Brands, m.FullVersionList} {
			if l == nil {
				continue
			}
			var out []string
			for _, b := range *l {
				if !plainText(b.Brand) {
					return nil, invalid("Invalid brand string")
				} else if !plainText(b.Version) {
					return nil, invalid("Invalid brand version string")
				}
				out = append(out, hintText(b.Brand)+";v="+hintText(b.Version))
			}
			*[]*string{&h.UA, &h.FullVersionList}[i] = strings.Join(out, ", ")
		}
		for _, t := range []struct {
			what string
			v    *string
			to   *string
		}{
			{"full version", m.FullVersion, &h.FullVersion}, {"platform", &m.Platform, &h.Platform},
			{"platform version", &m.PlatformVersion, &h.PlatformVersion}, {"architecture", &m.Architecture, &h.Arch},
			{"model", &m.Model, &h.Model}, {"bitness", m.Bitness, &h.Bitness},
		} {
			if t.v == nil {
				continue
			}
			if !plainText(*t.v) {
				return nil, invalid("Invalid %s string", t.what)
			}
			*t.to = hintText(*t.v)
		}
		if h.Mobile = hintFlag(m.Mobile); m.Wow64 != nil {
			h.WoW64 = hintFlag(*m.Wow64)
		}
		if m.FormFactors != nil {
			var out []string
			for _, f := range *m.FormFactors {
				if !plainText(f) {
					return nil, invalid("Invalid form factor string")
				}
				if !slices.Contains([]string{"Desktop", "Automotive", "Mobile", "Tablet", "XR", "EInk", "Watch"}, f) {
					return nil, invalid("Can't specify UserAgentMetadata with invalid form factors.")
				}
				out = append(out, hintText(f))
			}
			h.FormFactors = strings.Join(out, ", ")
		}
		id.Hints = &h
	}
	e.id, e.platform = id, a.Platform
	e.apply()
	return nil, nil
}

func (e *emulation) navigator(c *Call) (any, error) {
	var a struct {
		Platform string `json:"platform"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	e.platform = a.Platform
	e.apply()
	return nil, nil
}

func (e *emulation) cpus(c *Call) (any, error) {
	var a struct {
		N int `json:"hardwareConcurrency"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if a.N <= 0 {
		return nil, invalid("HardwareConcurrency must be a positive number")
	}
	e.now.CPUs = a.N
	e.apply()
	return nil, nil
}

func (e *emulation) tier(c *Call) (any, error) {
	var a struct {
		Tier *string `json:"performanceTier"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	now := ""
	if a.Tier != nil {
		if now = *a.Tier; !slices.Contains([]string{"unknown", "low", "mid", "high", "ultra"}, now) {
			return nil, invalid("Invalid performanceTier enum value")
		}
	}
	if e.now.Tier != now {
		e.now.Tier = now
		e.apply()
	}
	return nil, nil
}

func (e *emulation) textScale(c *Call) (any, error) {
	var a struct {
		Scale *float64 `json:"scale"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	now := 0.0
	if a.Scale != nil {
		now = max(*a.Scale, 0.01) // the smallest there is will do
	}
	if e.now.TextScale != now {
		e.now.TextScale = now
		e.apply()
	}
	return nil, nil
}

func (e *emulation) insets(c *Call) (any, error) {
	var a struct {
		Insets map[string]*int `json:"insets"`
	}
	if err := need(c, "insets"); err != nil {
		return nil, err
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	var now map[string]string
	for _, side := range []string{"top", "left", "bottom", "right"} {
		for from, to := range map[string]string{side: "safe-area-inset-" + side, side + "Max": "safe-area-max-inset-" + side} {
			if v := a.Insets[from]; v != nil {
				if now == nil {
					now = map[string]string{}
				}
				now[to] = strconv.Itoa(*v) + "px"
			}
		}
	}
	if !maps.Equal(e.now.Insets, now) {
		e.now.Insets = now
		e.apply()
	}
	return nil, nil
}

func (e *emulation) images(c *Call) (any, error) {
	var a struct {
		Types []string `json:"imageTypes"`
	}
	if err := need(c, "imageTypes"); err != nil {
		return nil, err
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	var now []string
	for _, t := range a.Types {
		if !slices.Contains([]string{"avif", "jxl", "webp"}, t) {
			return nil, invalid("Invalid image type")
		}
		now = append(now, "image/"+t)
	}
	if !slices.Equal(e.now.NoImages, now) {
		e.now.NoImages = now
		e.apply()
	}
	return nil, nil
}

func (e *emulation) scripts(c *Call) (any, error) {
	var a struct {
		Value bool `json:"value"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if e.now.NoJS != a.Value {
		e.now.NoJS = a.Value
		e.apply()
	}
	return nil, nil
}

func (e *emulation) zone(c *Call) (any, error) {
	var a struct {
		ID string `json:"timezoneId"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "timezoneId"); err != nil {
		return nil, err
	}
	known, _ := v8.KnowsPlace(a.ID, "")
	inPlace.Lock()
	by := inPlace.zone[e.s.target]
	switch {
	case a.ID == "" && by == e:
		delete(inPlace.zone, e.s.target)
	case by != nil && (a.ID == "" || a.ID == by.now.Zone), by == e && !known: // as Chromium: it stays, without an error
		inPlace.Unlock()
		return nil, nil
	case by != nil && by != e:
		inPlace.Unlock()
		return nil, &Error{Code: serverError, Message: "Timezone override is already in effect"}
	case !known:
		inPlace.Unlock()
		return nil, invalid("Invalid timezone id")
	case a.ID != "":
		inPlace.zone[e.s.target] = e
	}
	e.now.Zone = a.ID
	inPlace.Unlock()
	e.apply()
	return nil, nil
}

// inPlace says which session of a tab has given it a timezone or a language: another one
// can't then. (Chromium has that for all tabs of a process.)
var inPlace = struct {
	sync.Mutex
	zone, locale map[Target]*emulation
}{zone: map[Target]*emulation{}, locale: map[Target]*emulation{}}

// leave gives up what e has in inPlace.
func (e *emulation) leave() {
	inPlace.Lock()
	defer inPlace.Unlock()
	for _, m := range []map[Target]*emulation{inPlace.zone, inPlace.locale} {
		if m[e.s.target] == e {
			delete(m, e.s.target)
		}
	}
}

func (e *emulation) locale(c *Call) (any, error) {
	var a struct {
		Locale string `json:"locale"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	a.Locale = strings.ReplaceAll(a.Locale, "_", "-") // ICU's way of writing it
	_, known := v8.KnowsPlace("", a.Locale)
	inPlace.Lock()
	by := inPlace.locale[e.s.target]
	switch {
	case by != nil && by != e:
		inPlace.Unlock()
		return nil, &Error{Code: serverError, Message: "Another locale override is already in effect"}
	case !known:
		inPlace.Unlock()
		return nil, &Error{Code: serverError, Message: "Invalid locale name"}
	case a.Locale == "":
		delete(inPlace.locale, e.s.target)
	default:
		inPlace.locale[e.s.target] = e
	}
	e.now.Locale = a.Locale
	inPlace.Unlock()
	e.apply()
	return nil, nil
}

func (e *emulation) slow(c *Call) (any, error) {
	var a struct {
		Rate float64 `json:"rate"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "rate"); err != nil {
		return nil, err
	}
	e.now.Slow = a.Rate
	e.apply()
	return nil, nil
}

func (e *emulation) place(c *Call) (any, error) {
	var a struct {
		content.Place
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
		Accuracy  *float64 `json:"accuracy"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	p := &content.Place{Unknown: true}
	if a.Latitude != nil && a.Longitude != nil && a.Accuracy != nil {
		*p = a.Place
		p.Unknown, p.Latitude, p.Longitude, p.Accuracy = false, *a.Latitude, *a.Longitude, *a.Accuracy
		if math.Abs(p.Latitude) > 90 || math.Abs(p.Longitude) > 180 || p.Accuracy < 0 {
			return nil, &Error{Code: serverError, Message: "Invalid geolocation"}
		}
	}
	e.now.Place = p
	e.apply()
	return nil, nil
}

func (e *emulation) noPlace(*Call) (any, error) {
	if e.now.Place != nil {
		e.now.Place = nil
		e.apply()
	}
	return nil, nil
}

// localFonts says whether font rules find installed fonts. A page that has them already
// keeps them until it is loaded again, as in Chromium.
func (e *emulation) localFonts(c *Call) (any, error) {
	var a struct {
		Enabled bool `json:"enabled"`
	}
	if err := need(c, "enabled"); err != nil {
		return nil, err
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if e.now.NoLocalFonts == a.Enabled {
		e.now.NoLocalFonts = !a.Enabled
		e.apply()
	}
	return nil, nil
}

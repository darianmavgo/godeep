package gomiumgio

import (
	"context"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"godeep/apps/gomium"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/cookies"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/mode"
	"github.com/darianmavgo/gomium/web/search"
)

// chrome://settings, drawn as Chromium 162 draws it, with the settings that do
// something in Gomium and no others. They are the rows of browser_settings of
// the mode that runs (gomium.Choose).
const (
	SettingsURL = "chrome://settings"
	setURL      = SettingsURL + "/set" // key, value

	appearanceURL = SettingsURL + "/appearance"
	startupURL    = SettingsURL + "/onStartup"
)

const (
	showHome     = "preference.browser.show_home_button"
	showForward  = "preference.browser.show_forward_button"
	homeIsNewTab = "preference.homepage_is_newtabpage"
	homePage     = "preference.homepage"
	ctrlTabMRU     = "preference.browser.ctrl_tab_mru"
	ntpShortcuts   = "preference.ntp.shortcust_visible"
	textSize       = "preference.webkit.webprefs.default_font_size"
	minTextSize    = "preference.webkit.webprefs.minimum_font_size"
	fixedSize      = "preference.webkit.webprefs.default_fixed_font_size"
	onStartup      = "preference.session.restore_on_startup"
	startupPages   = "preference.session.startup_urls"
)

// thirdParty is CookieControlsMode: whether pages get cookies of other sites.
const (
	cookiesURL            = SettingsURL + "/cookies"
	aboutURL              = SettingsURL + "/help"
	helpURL               = "https://github.com/darianmavgo/godeep/tree/main/docs/gomium"
	thirdParty            = "preference.profile.cookie_controls_mode"
	thirdPartyNever       = "1"
	thirdPartyInIncognito = "2" // blocked there only
	doNotTrack            = "preference.enable_do_not_track"
	universalOptOut       = "preference.universal_optout.enabled"
	httpsOnly             = "preference.https_only_mode_enabled"
	encryptedMedia        = "preference.webkit.webprefs.encrypted_media_enabled"
)

// Values of onStartup: SessionStartupPref's.
const (
	startLast   = "1"
	startPages  = "4"
	startNewTab = "5"
)

// addPage and dropPage change startupPages by one address.
const (
	addPage  = "add"
	dropPage = "drop"
	openNow  = "current"
)

// Copied from Chromium (BSD-style license, The Chromium Authors).
const (
	iconProduct = "M5.225 10.265A6.996 6.996 0 0 1 12 5h9.733a11.976 11.976 0 0 0-19.512.061l3.004 5.204zM22.898 7h-6.003a6.979 6.979 0 0 1 1.162 8.498l.008.004-4.872 8.438A11.98 11.98 0 0 0 22.898 7zm-9.009 11.735A6.964 6.964 0 0 1 5.944 15.5l-.004.002-4.87-8.435a11.98 11.98 0 0 0 9.812 16.877l3.007-5.21zM12 17a5 5 0 1 0 0-10 5 5 0 0 0 0 10z" // in 24 by 24
	iconPalette = "M480-96q-79 0-149-30t-122.5-82.5Q156-261 126-331T96-480q0-80 30.5-149.5t84-122Q264-804 335.5-834T488-864q78 0 146.5 27T754-763q51 47 80.5 110T864-518q0 96-67 163t-163 67h-68q-8 0-14 5t-6 13q0 15 15 25t15 53q0 37-27 66.5T480-96Zm0-384Zm-216 36q25 0 42.5-17.5T324-504q0-25-17.5-42.5T264-564q-25 0-42.5 17.5T204-504q0 25 17.5 42.5T264-444Zm120-144q25 0 42.5-17.5T444-648q0-25-17.5-42.5T384-708q-25 0-42.5 17.5T324-648q0 25 17.5 42.5T384-588Zm192 0q25 0 42.5-17.5T636-648q0-25-17.5-42.5T576-708q-25 0-42.5 17.5T516-648q0 25 17.5 42.5T576-588Zm120 144q25 0 42.5-17.5T756-504q0-25-17.5-42.5T696-564q-25 0-42.5 17.5T636-504q0 25 17.5 42.5T696-444ZM480-168q11 0 17.5-8.5T504-192q0-16-15-28t-15-50q0-38 26.5-64t64.5-26h69q66 0 112-46t46-112q0-115-88.5-194.5T488-792q-134 0-227 91t-93 221q0 130 91 221t221 91Z"
	iconShield  = "M480-96q-135-33-223.5-153T168-515v-229l312-120 312 120v229q0 146-88.5 266T480-96Zm0-75q97-30 161.5-115.5T717-480H480v-307l-240 92v180q0 9 1 17.5t2 17.5h237v309Z"
	iconLogins  = "M288-384q39.6 0 67.8-28.2Q384-440.4 384-480q0-39.6-28.2-67.8Q327.6-576 288-576q-39.6 0-67.8 28.2Q192-519.6 192-480q0 39.6 28.2 67.8Q248.4-384 288-384Zm0 144q-100 0-170-70T48-480q0-100 70-170t170-70q72 0 131 39t89 105h332q29.7 0 50.85 21.15Q912-533.7 912-504v192q0 29.7-21.15 50.85Q869.7-240 840-240H696q-29.7 0-50.85-21.15Q624-282.3 624-312v-72H508q-30 66-89 105t-131 39Zm166-216h242v144h48v-72q0-10.4 6.8-17.2 6.8-6.8 17.2-6.8 10.4 0 17.2 6.8 6.8 6.8 6.8 17.2v72h48v-192H454q-8-63-55.62-103.5Q350.77-648 288-648q-70 0-119 49t-49 119q0 70 49 119t119 49q62.77 0 110.38-40.5Q446-393 454-456Z"
	iconSearch  = "M765-144 526-383q-30 22-65.79 34.5-35.79 12.5-76.18 12.5Q284-336 214-406t-70-170q0-100 70-170t170-70q100 0 170 70t70 170.03q0 40.39-12.5 76.18Q599-464 577-434l239 239-51 51ZM384-408q70 0 119-49t49-119q0-70-49-119t-119-49q-70 0-119 49t-49 119q0 70 49 119t119 49Z"
	iconPower   = "M444-432v-384h72v384h-72Zm36 288q-70 0-130.92-26.51-60.92-26.5-106.49-72.08-45.58-45.57-72.08-106.49Q144-410 144-480.16 144-556 176.5-624T268-740l51 51q-49 38-76 92.5T216-480q0 110 77.25 187t186.53 77Q590-216 667-293t77-187q0-61.84-26.5-116.92T641-689l51-51q60 48 92 115.8T816-480q0 70-26.6 130.92-26.6 60.92-71.87 106.49-45.26 45.58-106.4 72.08Q550-144 480-144Z"
	iconImport  = "M480-320 280-520l56-58 104 104v-326h80v326l104-104 56 58-200 200ZM240-160q-33 0-56.5-23.5T160-240v-120h80v120h480v-120h80v120q0 33-23.5 56.5T720-160H240Z"
)

var (
	//go:embed ntp/settings.html
	settingsHTML     string
	settingsTemplate = template.Must(template.New("settings").Parse(settingsHTML))
)

// settingsColors are measured in Chromium, dark and light.
type settingsColors struct {
	Page, Text, Dim, Card, Rule, Edge, Hover, On, Accent, OnKnob, Off, OffKnob, Field, Line template.CSS
}

type settingsRow struct {
	Kind, ID, Name, Sub string
	Head                string // before a button
	In, On              bool
	To                  template.URL
	Key, Value, Do      string // of a text
	Options             []settingsRow
	Box, Icon           string
	Sign                string // in rowIcons
	Image               template.URL
	Site                string // with its icon
	Remove              template.URL
	Answer              string // of a text for a site
}

// setTo is the address that sets key to value.
func setTo(key, value string) template.URL {
	return template.URL(setURL + "?" + url.Values{"key": {key}, "value": {value}}.Encode())
}

// isSettings reports whether at is one of the settings' pages.
func isSettings(at string) bool {
	at = builtInURL(at)
	return at == SettingsURL || at == SearchEnginesURL || at == appearanceURL || at == startupURL || at == privacyURL || at == clearDataURL || at == importDataURL || at == autofillURL || at == cookiesURL || at == aboutURL || isSitePage(at)
}

func settingsPalette(light bool) settingsColors {
	if light {
		return settingsColors{"#ffffff", "#1f1f1f", "#474747", "#ffffff", "#e3e3e3", "#747775", "#f2f2f2", "#d3e3fd", "#0b57d0", "#ffffff", "#e3e3e3", "#747775", "#f2f2f2", "#a8c7fa"}
	}
	return settingsColors{"#191b1f", "#e3e3e3", "#c7c7c7", "#22242a", "#383a3f", "#6b6d73", "#22242a", "#22242a", "#a8c7fa", "#062e6f", "#4a4d55", "#8e9099", "#2f3239", "#047db7"}
}

const suggestOn = "preference.search.suggest_enabled"

func settingsPageHTML(at string, m *mode.Mode, p searchPrefs, light bool, dialog template.HTML, told []settings.WebSiteSetting, kept []string, jar *cookies.CookieJar, icon func(page string) string) string {
	of := at
	if isSitePage(at) || at == cookiesURL {
		of = privacyURL
	}
	switch at {
	case SettingsURL:
		at = appearanceURL
	case clearDataURL: // over it
		at = privacyURL
	}
	d := struct {
		C     settingsColors
		Title string
		Sub   bool
		Back  template.URL
		Menu  []settingsRow
		Rows  []settingsRow

		Body   template.HTML
		Dialog template.HTML
	}{C: settingsPalette(light), Sub: true, Dialog: dialog}
	if at == importDataURL {
		d.Body = dialog
		d.Dialog = ""
	}
	for _, it := range [][3]string{
		{"Autofill and passwords", autofillURL, iconLogins},
		{"Privacy and security", privacyURL, iconShield},
		{"Appearance", appearanceURL, iconPalette},
		{"Search engine", SearchEnginesURL, iconSearch},
		{"On startup", startupURL, iconPower},
		{"Import from Chrome", importDataURL, iconImport},
	} {
		d.Menu = append(d.Menu, settingsRow{Name: it[0], To: template.URL(it[1]), Icon: it[2], On: it[1] == of})
		if it[1] == of {
			d.Title = it[0]
		}
	}
	d.Menu = append(d.Menu, settingsRow{Kind: "last", Name: "About Gomium", To: aboutURL, Icon: iconProduct, On: at == aboutURL})
	add := func(r settingsRow) { d.Rows = append(d.Rows, r) }
	toggle := func(key, id, name, sub string) {
		add(settingsRow{Kind: "toggle", ID: id, Name: name, Sub: sub, On: m.Bool(key), To: setTo(key, strconv.FormatBool(!m.Bool(key)))})
	}
	if isSitePage(at) {
		d.Title, d.Back, d.Rows = siteRows(at, m, told, kept, jar)
		globe := "data:image/png;base64," + base64.StdEncoding.EncodeToString(map[bool][]byte{true: globePNG, false: globeDarkPNG}[light])
		for i := range d.Rows {
			if r := &d.Rows[i]; r.Site != "" {
				if r.Image = template.URL(globe); icon != nil {
					if s := icon(r.Site + "/"); s != "" {
						r.Image = template.URL(s)
					}
				}
			}
		}
	}
	switch at {
	case aboutURL:
		d.Title = "About Gomium"
		bits := 32 << (^uint(0) >> 63)
		add(settingsRow{Kind: "product", Name: "Gomium", Icon: iconProduct})
		add(settingsRow{Kind: "version", ID: "version", Name: fmt.Sprintf("Version %s (Developer Build) (%d-bit)", m.Get("browser_identity.version"), bits)})
		add(settingsRow{Kind: "out", ID: "help", Name: "Get help with Gomium", To: helpURL})
		add(settingsRow{Kind: "made", Name: "Gomium", Sub: "A port of Chromium to Go, part of GoDeep."})
	case appearanceURL:
		add(settingsRow{Kind: "open", ID: "import-data", Name: "Import bookmarks and settings", Sub: "Bring bookmarks, settings, search engine, and history from Chrome, Edge, Brave, or an HTML file", To: importDataURL})
		home := m.Get(homePage)
		sub := "Disabled"
		if m.Bool(showHome) {
			if sub = home; m.Bool(homeIsNewTab) || home == "" {
				sub = "New tab page"
			}
		}
		toggle(showHome, "home", "Show home button", sub)
		if m.Bool(showHome) {
			add(settingsRow{Kind: "radio", In: true, ID: "home-newtab", Name: "New tab page", On: m.Bool(homeIsNewTab), To: setTo(homeIsNewTab, "true")})
			add(settingsRow{Kind: "radio", In: true, ID: "home-own", Name: "Enter custom web address", On: !m.Bool(homeIsNewTab), To: setTo(homeIsNewTab, "false")})
			if !m.Bool(homeIsNewTab) {
				add(settingsRow{Kind: "text", ID: "home-address", Name: "Enter custom web address", To: setURL, Key: homePage, Value: home, Do: "Change"})
			}
		}
		toggle(showForward, "forward", "Show forward button", "")
		choice := func(key, id, name string, all ...[2]string) {
			r := settingsRow{Kind: "select", ID: id, Name: name}
			for _, s := range all {
				r.Options = append(r.Options, settingsRow{Name: s[0], To: setTo(key, s[1]), On: m.Get(key) == s[1]})
			}
			if !slices.ContainsFunc(r.Options, func(o settingsRow) bool { return o.On }) {
				r.Options = append(r.Options, settingsRow{Name: "Custom", To: setTo(key, m.Get(key)), On: true})
			}
			add(r)
		}
		choice(barShown, "bar", "Bookmarks bar", [2]string{"Always show", barAlways}, [2]string{"Only show on New Tab page", barNewTab}, [2]string{"Always hide", barNever})
		toggle(ntpShortcuts, "ntp-shortcuts", "Show shortcuts on New Tab page", "")
		toggle(ctrlTabMRU, "mru", "Switch between two most recently used tabs with Ctrl+Tab", "")
		choice(textSize, "size", "Font size", [2]string{"Very small", "9"}, [2]string{"Small", "12"}, [2]string{"Medium (Recommended)", "16"}, [2]string{"Large", "20"}, [2]string{"Very large", "24"})
		choice(minTextSize, "min-size", "Minimum font size", [2]string{"None", "0"}, [2]string{"9 px", "9"}, [2]string{"12 px", "12"}, [2]string{"14 px", "14"}, [2]string{"16 px", "16"}, [2]string{"20 px", "20"}, [2]string{"24 px", "24"})
	case autofillURL:
		add(settingsRow{Kind: "open", ID: "passwords", Name: "Password Manager", Sub: "Saved passwords and whether to offer to save them", To: PasswordsURL})
	case privacyURL:
		add(settingsRow{Kind: "open", ID: "clear-data", Sign: "clear-data", Name: "Delete browsing data", Sub: "Delete history, cookies, cache, and more", To: clearDataURL})
		sub := "Third-party cookies are allowed"
		if m.Get(thirdParty) == thirdPartyNever {
			sub = "Third-party cookies are blocked"
		}
		add(settingsRow{Kind: "open", ID: "third-party-cookies", Sign: "cookies", Name: "Third-party cookies", Sub: sub, To: cookiesURL})
		add(settingsRow{Kind: "open", ID: "sites", Sign: "sites", Name: "Site settings", Sub: "Control what information websites can use and what content they can show you", To: sitesURL})
		toggle(httpsOnly, "https-only", "Always use secure connections", "Upgrade navigations to HTTPS automatically.")
		toggle(encryptedMedia, "eme", "Sites can play protected content", "Allow Clear Key encrypted media playback (requestMediaKeySystemAccess).")
		toggle(suggestOn, "suggest", "Improve search suggestions", "When you type in the address bar or search box, Gomium sends what you type to your default search engine to get better suggestions.")
	case cookiesURL:
		d.Title, d.Back = "Third-party cookies", privacyURL
		add(settingsRow{Kind: "note", Name: "A site you visit can embed content from other sites, for example, images, ads, and text. Cookies set by these other sites are called third-party cookies."})
		never := m.Get(thirdParty) == thirdPartyNever
		says := func(rows ...[2]string) {
			for _, r := range rows {
				add(settingsRow{Kind: "note", In: true, Sign: r[0], Name: r[1]})
			}
		}
		add(settingsRow{Kind: "radio", ID: "cookies-allow", Name: "Allow third-party cookies", On: !never, To: setTo(thirdParty, thirdPartyInIncognito)})
		if !never {
			says([2]string{"cookies", "Sites can use third-party cookies to personalize content and ads, and learn about actions you take on other sites"},
				[2]string{"site-features", "Site features that rely on third-party cookies should work as expected"},
				[2]string{"incognito", "When you're in Incognito mode, Gomium blocks sites from using third-party cookies"})
		}
		add(settingsRow{Kind: "radio", ID: "cookies-block", Name: "Block third-party cookies", On: never, To: setTo(thirdParty, thirdPartyNever)})
		if never {
			says([2]string{"cookies-off", "Sites can't use third-party cookies to personalize content and ads, and learn about actions you take on other sites"},
				[2]string{"cookies", "Site features that rely on third-party cookies may not work"})
		}
		toggle(doNotTrack, "dnt", `Send a "Do Not Track" request with your browsing traffic`, "Enabling this sends a DNT: 1 header and sets navigator.doNotTrack to 1.")
		toggle(universalOptOut, "gpc", `Send a "Global Privacy Control" request with your browsing traffic`, "Enabling this sends a Sec-GPC: 1 header and sets navigator.globalPrivacyControl to true.")
		add(settingsRow{Kind: "open", ID: "all-sites", Name: "See all site data and permissions", To: allSitesURL})
	case SearchEnginesURL:
		now, list := engineOf(m, p), append(search.For(p.Country), p.Own...)
		for _, key := range []string{now.Key, "duckduckgo"} {
			if e, ok := p.byKey(key); ok && !slices.ContainsFunc(list, func(e search.Engine) bool { return e.Key == key }) {
				list = append(list, e)
			}
		}
		add(settingsRow{Name: "Search engine", Sub: "The search engine you choose will be used for searching from the address bar and the new tab page."})
		for _, e := range list {
			add(settingsRow{Kind: "radio", ID: e.Key, Name: e.Name, On: e.Key == now.Key, To: template.URL(engineURL + "?" + url.Values{"engine": {e.Key}}.Encode())})
		}
	case startupURL:
		for _, r := range [][3]string{{"new", "Open the new tab page", startNewTab}, {"last", "Continue where you left off", startLast}, {"pages", "Open a specific page or set of pages", startPages}} {
			add(settingsRow{Kind: "radio", ID: r[0], Name: r[1], On: m.Get(onStartup) == r[2], To: setTo(onStartup, r[2])})
		}
		if m.Get(onStartup) == startPages {
			for _, u := range strings.Fields(m.Get(startupPages)) {
				add(settingsRow{Kind: "page", Name: u, To: setTo(dropPage, u)})
			}
			add(settingsRow{Kind: "text", ID: "add", Name: "Site URL", To: setURL, Key: addPage, Do: "Add a new page"})
			add(settingsRow{Kind: "link", ID: "current", Name: "Use current pages", To: setTo(openNow, "")})
		}
	}
	for i := range d.Rows {
		if at := rowIcons[d.Rows[i].Sign]; d.Rows[i].Sign != "" {
			d.Rows[i].Box, d.Rows[i].Icon = at[0], at[1]
		}
	}
	var b strings.Builder
	if err := settingsTemplate.Execute(&b, d); err != nil {
		return "<!doctype html><title>Settings</title><p>" + template.HTMLEscapeString(err.Error())
	}
	return b.String()
}

// setSetting does what a control of the settings asks for.
func (w *Tab) setSetting(key, value string) {
	m := w.win.ensureFetcher().Mode()
	pages := strings.Fields(m.Get(startupPages))
	address := func(typed string) string {
		if typed = strings.TrimSpace(typed); typed != "" && !strings.Contains(typed, "://") {
			typed = "https://" + typed // as url_formatter fixes it up, but for http
		}
		return typed
	}
	switch key {
	case homePage:
		value = address(value)
	case addPage:
		if value = address(value); value == "" || strings.ContainsAny(value, " \t\n") {
			w.showActionToast("Invalid URL", 3*time.Second)
			return
		}
		if !slices.Contains(pages, value) {
			pages = append(pages, value)
		}
		key, value = startupPages, strings.Join(pages, " ")
	case dropPage:
		pages = slices.DeleteFunc(pages, func(u string) bool { return u == value })
		key, value = startupPages, strings.Join(pages, " ")
	case openNow:
		pages = nil
		for _, u := range w.win.addresses() {
			if s, _, _ := strings.Cut(u, ":"); (s == "http" || s == "https" || s == "chrome") && !isSettings(u) && !strings.ContainsAny(u, " \t\n") {
				pages = append(pages, u)
			}
		}
		key, value = startupPages, strings.Join(pages, " ")
	}
	w.choose(key, value)
	if n, err := strconv.Atoi(value); key == textSize && err == nil {
		w.choose(fixedSize, strconv.Itoa(n-3)) // SIZE_DIFFERENCE_FIXED_STANDARD
	}
	if key == textSize || key == minTextSize {
		for _, t := range w.win.tabs {
			t.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
				p.InvalidateSheets()
				return content.ClickResult{}
			}, func(content.ClickResult) { t.web.dirtyPaint = true })
		}
	}
}

// choose keeps a setting and has every window go by it.
func (w *Tab) choose(key, value string) {
	ctx, cancel := context.WithTimeout(w.ctx, 2*time.Second)
	defer cancel()
	if err := gomium.Choose(ctx, w.win.saved, w.win.ensureFetcher().Mode().Name, key, value); err != nil {
		text := "Couldn't save the setting: " + err.Error()
		if key == homePage || key == startupPages {
			text = "Invalid URL"
		}
		w.showActionToast(text, 4*time.Second)
		return
	}
	w.win.ensureFetcher().Prefer(key, value)
	if strings.HasPrefix(key, "site_permission.") {
		w.win.profile.sites.changes.Add(1)
	}
}

// home is where the home button leads.
func (w *Window) home() string {
	if m := w.ensureFetcher().Mode(); !m.Bool(homeIsNewTab) && m.Get(homePage) != "" {
		return m.Get(homePage)
	}
	return HomeURL
}

// ---- what is open when the browser starts

// keptTabs is what godeep.db has of the tabs open, under the key session, only
// while the browser is to continue with them.
type keptTabs struct {
	Tabs []string `json:"tabs"`
	Cur  int      `json:"cur"`
}

// tabKeeper is how far a window is with that.
type tabKeeper struct {
	last   keptTabs
	due    time.Time
	mu     sync.Mutex // for closed and the store
	closed bool
}

// close stores the tabs of a window that closes, and nothing after it.
func (w *Window) closeTabs(ctx context.Context) {
	tabs, ok := w.tabsNow()
	w.kept.mu.Lock()
	defer w.kept.mu.Unlock()
	if w.kept.closed = true; ok {
		_ = tabsTable(w.opt.Store).Put(ctx, "session", tabs)
	}
}

const keepTabsAfter = 2500 * time.Millisecond // SessionService's delay

func tabsTable(st *settings.Store) settings.Table[keptTabs] {
	return settings.ForPackage[keptTabs](st, "godeep/apps/gomium/gomiumgio")
}

// addresses are what the window's tabs show, from the left.
func (w *Window) addresses() []string {
	var all []string
	for _, t := range w.tabs {
		if at := t.currentURL(); at != "" {
			all = append(all, at)
		}
	}
	return all
}

// firstTabs is what the first window of the browser opens instead of the new
// tab page, and which of them it shows.
func (w *Window) firstTabs() ([]string, int) {
	m := w.ensureFetcher().Mode()
	switch m.Get(onStartup) {
	case startPages:
		return strings.Fields(m.Get(startupPages)), 0
	case startLast:
		if w.opt.Store == nil {
			return nil, 0
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		was, _, _ := tabsTable(w.opt.Store).Get(ctx, "session") // without it a new tab
		return was.Tabs[:min(len(was.Tabs), maxTabs)], was.Cur
	}
	return nil, 0
}

// tabsNow is what to keep, or false if nothing is.
func (w *Window) tabsNow() (keptTabs, bool) {
	if w.opt.Store == nil || w.incognito() || w.ensureFetcher().Mode().Get(onStartup) != startLast {
		return keptTabs{}, false
	}
	now := keptTabs{Tabs: w.addresses()}
	now.Cur = max(0, slices.Index(now.Tabs, w.tab().currentURL()))
	return now, len(now.Tabs) > 0
}

// keepTabs stores the tabs some time after they have changed. It returns when
// it wants to be asked again, or zero.
func (w *Window) keepTabs(now time.Time) time.Time {
	k := &w.kept
	tabs, ok := w.tabsNow()
	if !ok || slices.Equal(tabs.Tabs, k.last.Tabs) && tabs.Cur == k.last.Cur {
		k.due = time.Time{}
		return k.due
	}
	if k.due.IsZero() {
		k.due = now.Add(keepTabsAfter)
	}
	if now.Before(k.due) {
		return k.due
	}
	k.due, k.last = time.Time{}, tabs
	st := w.opt.Store
	w.opt.Go("gomium-session", func() {
		ctx, cancel := context.WithTimeout(context.Background(), closeWait)
		defer cancel()
		k.mu.Lock()
		defer k.mu.Unlock()
		if !k.closed {
			_ = tabsTable(st).Put(ctx, "session", tabs)
		}
	})
	return time.Time{}
}

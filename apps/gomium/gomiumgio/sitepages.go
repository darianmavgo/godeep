package gomiumgio

import (
	"context"
	"errors"
	"html/template"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/cookies"
	"github.com/darianmavgo/gomium/web/mode"
)

// chrome://settings/content: what sites may, with a page for each kind and one
// for each site (chrome/browser/resources/settings/site_settings). Only kinds
// that do something in Gomium are there.
const (
	sitesURL     = SettingsURL + "/content"
	allSitesURL  = sitesURL + "/all"
	siteURL      = sitesURL + "/siteDetails"  // site
	siteClearURL = SettingsURL + "/clearSite" // site
	siteSetURL   = SettingsURL + "/setSite"   // site, kind, answer
)

// sitePage is a kind with Chromium's words.
type sitePage struct {
	kind, path          string
	content             bool // under Content instead of Permissions
	about               string
	open, shut, shutSub string // the default: asking or allowed, and not
	allowed, refused    string // over the sites with an answer
}

// sitePages are in Chromium's order.
var sitePages = []sitePage{
	{content.Camera, "camera", false, "Sites usually use your video camera for communication features like video chatting",
		"Sites can ask to use your camera", "Don't allow sites to use your camera", "Features that need a camera won't work",
		"Allowed to use your camera", "Not allowed to use your camera"},
	{content.Microphone, "microphone", false, "Sites usually use your microphone for communication features like video chatting",
		"Sites can ask to use your microphone", "Don't allow sites to use your microphone", "Features that need a microphone won't work",
		"Allowed to use your microphone", "Not allowed to use your microphone"},
	{content.Notifications, "notifications", false, "Sites usually use notifications to alert you about breaking news or chat messages",
		"Sites can ask to send notifications", "Don't allow sites to send notifications", "Features that need notifications won't work",
		"Allowed to send notifications", "Not allowed to send notifications"},
	{automaticDownloads, "automaticDownloads", false, "Sites might automatically download related files together to save you time",
		"Sites can ask to automatically download multiple files", "Don't allow sites to automatically download multiple files", "",
		"Allowed to automatically download multiple files", "Not allowed to automatically download multiple files"},
	{content.ClipboardRead, "clipboard", false, "Sites usually read your clipboard for features like keeping the formatting of text you copied",
		"Sites can ask to see text and images on your clipboard", "Don't allow sites to see text or images on your clipboard", "",
		"Allowed to see your clipboard", "Not allowed to see your clipboard"},
	{content.LocalNetwork, "localNetwork", false, "Sites can use this feature to access other devices on your local network",
		"Sites can ask to access other devices on your local network", "Don't allow sites to access other devices on your local network", "",
		"Allowed to access other devices on your local network", "Not allowed to access other devices on your local network"},
	{content.LoopbackNetwork, "loopbackNetwork", false, "Sites can use this feature to access other apps and services on this device",
		"Sites can ask to access other apps and services on this device", "Don't allow sites to access other apps and services on this device", "",
		"Allowed to access other apps and services on this device", "Not allowed to access other apps and services on this device"},
	{content.JavaScript, "javascript", true, "Sites usually use JavaScript to display interactive features, like video games or web forms",
		"Sites can use JavaScript", "Don't allow sites to use JavaScript", "",
		"Allowed to use JavaScript", "Not allowed to use JavaScript"},
	{content.Images, "images", true, "Sites usually show images to provide visual information, such as photos or illustrations",
		"Sites can show images", "Don't allow sites to show images", "",
		"Allowed to show images", "Not allowed to show images"},
	{content.Popups, "popups", true, "Sites might send pop-ups to show ads, or use redirects to lead you to websites you may not want to visit",
		"Sites can send pop-ups and use redirects", "Don't allow sites to send pop-ups or use redirects", "",
		"Allowed to send pop-ups and use redirects", "Not allowed to send pop-ups or use redirects"},
	{siteSound, "sound", true, "Sites might play sound to provide audio for music, videos, and other media",
		"Sites can play sound", "Don't allow sites to play sound", "Features that need sound won't work",
		"Allowed to play sound", "Not allowed to play sound"},
	{content.MixedScript, "insecureContent", true, "Some sites might load insecure content like scripts or stylesheets over HTTP on HTTPS pages",
		"Sites can load insecure content", "Don't allow sites to load insecure content", "",
		"Allowed to load insecure content", "Not allowed to load insecure content"},
	{content.Autoplay, "autoplay", true, "Sites might play media automatically with sound",
		"Sites can autoplay media", "Don't allow sites to autoplay media", "",
		"Allowed to autoplay media", "Not allowed to autoplay media"},
	{content.Cookies, "cookies", true, "Sites use cookies to remember your sign-in state and preferences",
		"Sites can save and read cookie data", "Don't allow sites to save and read cookie data", "",
		"Allowed to use cookies", "Not allowed to use cookies"},
	{content.AutomaticFullscreen, "automaticFullscreen", true, "Sites might enter fullscreen without your interaction, such as during a video call presentation",
		"Sites can enter fullscreen automatically", "Don't allow sites to enter fullscreen automatically", "",
		"Allowed to enter fullscreen automatically", "Not allowed to enter fullscreen automatically"},
	{content.AutoPictureInPicture, "autoPictureInPicture", false, "Sites might automatically open a picture-in-picture window when you switch tabs during a call or video",
		"Sites can ask to automatically enter picture-in-picture", "Don't allow sites to automatically enter picture-in-picture", "",
		"Allowed to automatically enter picture-in-picture", "Not allowed to automatically enter picture-in-picture"},
	{content.DurableStorage, "durableStorage", false, "Sites can request persistent storage so their offline data is not automatically cleared",
		"Sites can ask for persistent storage", "Don't allow sites to use persistent storage", "",
		"Allowed to use persistent storage", "Not allowed to use persistent storage"},
	{content.StorageAccess, "storageAccess", false, "Embedded sites might ask to access their cookies and site data while you visit another site",
		"Sites can ask to access their data in embedded content", "Don't allow embedded sites to access their data", "",
		"Allowed to access data in embedded content", "Not allowed to access data in embedded content"},
	{content.WindowPlacement, "windowPlacement", false, "Sites can use display information to place windows across your screens, such as during a presentation",
		"Sites can ask to manage windows on your displays", "Don't allow sites to manage windows on your displays", "",
		"Allowed to manage windows on your displays", "Not allowed to manage windows on your displays"},
	{content.SpeakerSelection, "speakerSelection", false, "Sites can switch which speakers or headphones play call and media audio",
		"Sites can ask to select audio output devices", "Don't allow sites to select audio output devices", "",
		"Allowed to select audio output devices", "Not allowed to select audio output devices"},
	{content.LocalFonts, "localFonts", false, "Sites can use fonts installed on your device to render custom typography",
		"Sites can ask to use fonts installed on your device", "Don't allow sites to use fonts installed on your device", "",
		"Allowed to use fonts installed on your device", "Not allowed to use fonts installed on your device"},
	{content.IdleDetection, "idleDetection", false, "Sites can detect when you're actively using your device to update your availability status",
		"Sites can ask to know when you're actively using your device", "Don't allow sites to know when you're actively using your device", "",
		"Allowed to know when you're actively using your device", "Not allowed to know when you're actively using your device"},
	{content.KeyboardLock, "keyboardLock", true, "Sites can capture system keyboard shortcuts while in fullscreen mode",
		"Sites can lock your keyboard", "Don't allow sites to lock your keyboard", "",
		"Allowed to lock your keyboard", "Not allowed to lock your keyboard"},
	{content.PointerLock, "pointerLock", true, "Sites can hide and lock your mouse pointer for 3D apps and games",
		"Sites can lock your mouse pointer", "Don't allow sites to lock your mouse pointer", "",
		"Allowed to lock your mouse pointer", "Not allowed to lock your mouse pointer"},
}

// isSitePage reports whether at, without its query, is one of these pages.
func isSitePage(at string) bool {
	at, _, _ = strings.Cut(at, "?")
	if at == sitesURL || at == allSitesURL || at == siteURL {
		return true
	}
	path, ok := strings.CutPrefix(at, sitesURL+"/")
	return ok && slices.ContainsFunc(sitePages, func(p sitePage) bool { return p.path == path })
}

// allTold is every answer that counts, by site.
func (p *Profile) allTold(ctx context.Context) ([]settings.WebSiteSetting, error) {
	all := map[siteKind]settings.WebSiteSetting{}
	if p.store != nil {
		kept, err := p.store.WebSiteSettings(ctx)
		if err != nil {
			return nil, err
		}
		for _, s := range kept {
			all[siteKind{s.Site, s.Kind}] = s
		}
	}
	p.sites.mu.Lock()
	for k, s := range p.sites.own {
		all[k] = s
	}
	p.sites.mu.Unlock()
	var out []settings.WebSiteSetting
	for _, s := range all {
		if s.Answer == "allow" || s.Answer == "block" {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b settings.WebSiteSetting) int {
		return strings.Compare(a.Site+" "+a.Kind, b.Site+" "+b.Kind)
	})
	return out, nil
}

func siteTo(site string) template.URL {
	return template.URL(siteURL + "?" + url.Values{"site": {site}}.Encode())
}

func siteAnswerTo(site, kind, answer string) template.URL {
	return template.URL(siteSetURL + "?" + url.Values{"site": {site}, "kind": {kind}, "answer": {answer}}.Encode())
}

// siteRows are the title and the rows of the page at. kept are the sites that
// keep data.
func siteRows(at string, m *mode.Mode, told []settings.WebSiteSetting, kept []string, jar *cookies.CookieJar) (title string, back template.URL, rows []settingsRow) {
	add := func(r settingsRow) { rows = append(rows, r) }
	at, query, _ := strings.Cut(at, "?")
	switch at {
	case sitesURL:
		add(settingsRow{Kind: "head", Name: "Recent activity"})
		recent := slices.Clone(told)
		slices.SortStableFunc(recent, func(a, b settings.WebSiteSetting) int { return b.Changed.Compare(a.Changed) })
		var shown []string
		for _, s := range recent {
			if slices.Contains(shown, s.Site) || !isSiteKind(s.Kind) {
				continue
			}
			if shown = append(shown, s.Site); len(shown) > recentSites {
				break
			}
			add(settingsRow{Kind: "open", Site: s.Site, Name: siteShown(s.Site), Sub: recentOf(told, s.Site), To: siteTo(s.Site)})
		}
		if len(shown) == 0 {
			add(settingsRow{Kind: "note", In: true, Name: "No recently changed permissions"})
		}
		add(settingsRow{Kind: "open", ID: "all-sites", Name: "View permissions and data stored across sites", To: allSitesURL})
		for _, in := range []bool{false, true} {
			name := "Permissions"
			if in {
				name = "Content"
			}
			add(settingsRow{Kind: "head", Name: name})
			for _, p := range sitePages {
				if p.content != in {
					continue
				}
				sub := p.open
				if m.Get(permissionKinds[p.kind].setting) == "block" {
					sub = p.shut
				}
				add(settingsRow{Kind: "open", ID: p.path, Sign: p.path, Name: permissionKinds[p.kind].name, Sub: sub, To: template.URL(sitesURL + "/" + p.path)})
			}
		}
		return "Site settings", privacyURL, rows
	case allSitesURL:
		var sites []string
		for _, s := range told {
			sites = append(sites, s.Site)
		}
		for _, o := range kept {
			if site := siteOf(settings.WebWorkerSiteOf(o).Origin); site != "" {
				sites = append(sites, site)
			}
		}
		slices.Sort(sites)
		for _, site := range slices.Compact(sites) {
			add(settingsRow{Kind: "open", Site: site, Name: siteShown(site), To: siteTo(site)})
		}
		if len(rows) == 0 {
			add(settingsRow{Kind: "note", Name: "No sites added"})
		}
		return "All sites", sitesURL, rows
	case siteURL:
		q, _ := url.ParseQuery(query)
		site := siteOf(q.Get("site"))
		if site == "" {
			add(settingsRow{Kind: "note", Name: "Not a valid web address"})
			return "Site settings", sitesURL, rows
		}
		add(settingsRow{Kind: "head", ID: "usage", Name: "Usage"})
		var has []string
		if slices.ContainsFunc(kept, func(o string) bool { return settings.WebWorkerSiteOf(o).Origin == site }) {
			has = append(has, "Stored data")
		}
		if n := cookiesOf(jar, site); n == 1 {
			has = append(has, "1 cookie")
		} else if n > 1 {
			has = append(has, strconv.Itoa(n)+" cookies")
		}
		if len(has) == 0 {
			add(settingsRow{Kind: "note", In: true, Name: "No usage data"})
		} else {
			add(settingsRow{Kind: "sure", ID: "delete-data", Name: "Delete data", Value: strings.Join(has, " · "),
				To:  template.URL(siteClearURL + "?" + url.Values{"site": {site}}.Encode()),
				Sub: "Delete site data?\n\nAll data and cookies stored by " + siteShown(site) + " will be deleted.\n\nYou’ll be signed out of this site, including in open tabs\nAny offline data will be deleted"})
		}
		add(settingsRow{Kind: "sure", ID: "reset", Name: "Reset permissions", Head: "Permissions", To: siteAnswerTo(site, "", "reset"),
			Sub: "Reset permissions?\n\nThe next time you visit, " + siteShown(site) + " will use default permissions"})
		for _, p := range sitePages {
			normal := map[string]string{"allow": "Allow (default)", "block": "Block (default)"}[m.Get(permissionKinds[p.kind].setting)]
			if normal == "" {
				normal = "Ask (default)"
			}
			i := slices.IndexFunc(told, func(s settings.WebSiteSetting) bool { return s.Site == site && s.Kind == p.kind })
			r := settingsRow{Kind: "select", ID: p.path, Sign: p.path, Name: permissionKinds[p.kind].name}
			for _, o := range [][2]string{{normal, "reset"}, {"Allow", "allow"}, {"Block", "block"}} {
				r.Options = append(r.Options, settingsRow{Name: o[0], To: siteAnswerTo(site, p.kind, o[1]), On: i < 0 && o[1] == "reset" || i >= 0 && told[i].Answer == o[1]})
			}
			add(r)
		}
		return siteShown(site), allSitesURL, rows
	}
	for _, p := range sitePages {
		if at != sitesURL+"/"+p.path {
			continue
		}
		k := permissionKinds[p.kind]
		add(settingsRow{Kind: "note", ID: "about", Name: p.about})
		add(settingsRow{Kind: "head", Name: "Default behavior", Sub: "Sites automatically follow this setting when you visit them"})
		open, shut := "ask", m.Get(k.setting) == "block"
		if p.content {
			open = "allow"
		}
		add(settingsRow{Kind: "radio", ID: "default-open", Sign: p.path, Name: p.open, On: !shut, To: setTo(k.setting, open)})
		add(settingsRow{Kind: "radio", ID: "default-block", Sign: p.path + "-off", Name: p.shut, Sub: p.shutSub, On: shut, To: setTo(k.setting, "block")})
		add(settingsRow{Kind: "head", Name: "Customized behaviors", Sub: "Sites listed below follow a custom setting instead of the default"})
		for _, l := range [][2]string{{p.refused, "block"}, {p.allowed, "allow"}} {
			add(settingsRow{Kind: "list", ID: "add-" + l[1], Name: l[0], To: siteSetURL, Key: p.kind, Answer: l[1],
				On: p.kind != content.Camera && p.kind != content.Microphone})
			none := true
			for _, s := range told {
				if s.Kind == p.kind && s.Answer == l[1] {
					none = false
					add(settingsRow{Kind: "site", Site: s.Site, Name: siteShown(s.Site), To: siteTo(s.Site), Remove: siteAnswerTo(s.Site, s.Kind, "reset")})
				}
			}
			if none {
				add(settingsRow{Kind: "note", In: true, Name: "No sites added"})
			}
		}
		return k.name, sitesURL, rows
	}
	return "Site settings", sitesURL, rows
}

const recentSites = 3

func isSiteKind(kind string) bool {
	return slices.ContainsFunc(sitePages, func(p sitePage) bool { return p.kind == kind })
}

// recentOf says what the person has told a site
// (recent_site_permissions.ts, getPermissionsText_).
func recentOf(told []settings.WebSiteSetting, site string) string {
	var says []string
	for _, l := range [][2]string{{"Allowed", "allow"}, {"Blocked", "block"}} {
		var names []string
		for _, p := range sitePages {
			if slices.ContainsFunc(told, func(s settings.WebSiteSetting) bool {
				return s.Site == site && s.Kind == p.kind && s.Answer == l[1]
			}) {
				names = append(names, strings.ToLower(permissionKinds[p.kind].name))
			}
		}
		if n := len(names); n > 2 {
			says = append(says, l[0]+" "+names[0]+" and "+strconv.Itoa(n-1)+" more")
		} else if n > 0 {
			says = append(says, l[0]+" "+strings.Join(names, ", "))
		}
	}
	if len(says) > 1 {
		return strings.Join(says, ". ") + "."
	}
	return strings.Join(says, "")
}

// setSite does what a control of these pages asks for. An empty kind is all.
func (w *Tab) setSite(typed, kind, answer string) {
	if typed = strings.TrimSpace(typed); !strings.Contains(typed, "://") {
		typed = "https://" + typed
	}
	site := siteOf(typed)
	if u, err := url.Parse(site); err != nil || u.Hostname() == "" || strings.ContainsAny(u.Host, " *[]") && !strings.HasPrefix(u.Host, "[") {
		w.showActionToast("Not a valid web address", 3*time.Second)
		return
	}
	var kinds []string
	for _, p := range sitePages {
		if p.kind == kind || kind == "" && answer == "reset" {
			kinds = append(kinds, p.kind)
		}
	}
	if len(kinds) == 0 || answer != "allow" && answer != "block" && answer != "reset" {
		return
	}
	if answer != "block" && w.win.driven() { // as with the question
		w.showActionToast("Only a person can allow a site something", 4*time.Second)
		return
	}
	w.win.tell(site, kinds, answer)
}

func cookiesOf(jar *cookies.CookieJar, site string) int {
	u, err := url.Parse(site)
	if jar == nil || err != nil {
		return 0
	}
	return jar.CountHost(u.Hostname())
}

// clearSite deletes what a site keeps, and its cookies.
func (w *Tab) clearSite(site string) {
	u, err := url.Parse(siteOf(site))
	if err != nil || u.Host == "" || w.clearing {
		return
	}
	w.clearing = true
	p, at := w.win.profile, w.currentURL()
	w.win.keep("gomium-clear", func(context.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), clearWait)
		defer cancel()
		err := p.shared.ForgetSite(ctx, p.store, siteOf(site))
		if jar := p.fetcher.Cookies; jar != nil {
			err = errors.Join(err, jar.ClearHost(ctx, u.Hostname()))
		}
		done := &clearDone{text: "Deleted", again: at}
		if err != nil {
			done.text = "Couldn't delete everything: " + strings.ReplaceAll(err.Error(), "\n", "; ")
		}
		w.cleared.Store(done)
		w.poke()
	})
}

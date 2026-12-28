package gomiumgio

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/base64"
	"html/template"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/mode"
)

// chrome://password-manager as Chromium 162 draws it: the saved passwords by
// site, one site's, and the settings. A password isn't in the page's markup:
// it comes when the person asks to see, to copy or to change it. There is no
// checkup (which needs Google's lists), and nothing asks for the computer's own
// password first, as Chromium does on Windows and a Mac.
const (
	PasswordsURL    = "chrome://password-manager"
	passwordsOf     = PasswordsURL + "/passwords/" // and the name of a site
	passwordsPrefs  = PasswordsURL + "/settings"
	passwordsDo     = PasswordsURL + "/do/" // and what: passwordsDo
	autofillURL     = SettingsURL + "/autofill"
	passwordsWaits  = 2 * time.Second
	hiddenPassword  = "••••••••••" // whatever the length
	passwordsAnswer = 4 * time.Second
)

// Copied from Chromium (BSD-style license, The Chromium Authors) and Material Symbols (Apache 2.0).
const (
	iconKey   = "M280-400q-33 0-56.5-23.5T200-480q0-33 23.5-56.5T280-560q33 0 56.5 23.5T360-480q0 33-23.5 56.5T280-400Zm0 160q-100 0-170-70T40-480q0-100 70-170t170-70q67 0 121.5 33t86.5 87h352l120 120-180 180-80-60-80 60-85-60h-47q-32 54-86.5 87T280-240Zm0-80q56 0 98.5-34t56.5-86h125l58 41 82-61 71 55 75-75-40-40H435q-14-52-56.5-86T280-640q-66 0-113 47t-47 113q0 66 47 113t113 47Z"
	iconGlobe = "M11.99 2C6.47 2 2 6.48 2 12s4.47 10 9.99 10C17.52 22 22 17.52 22 12S17.52 2 11.99 2zm6.93 6h-2.95a15.65 15.65 0 0 0-1.38-3.56A8.03 8.03 0 0 1 18.92 8zM12 4.04c.83 1.2 1.48 2.53 1.91 3.96h-3.82c.43-1.43 1.08-2.76 1.91-3.96zM4.26 14C4.1 13.36 4 12.69 4 12s.1-1.36.26-2h3.38c-.08.66-.14 1.32-.14 2s.06 1.34.14 2H4.26zm.82 2h2.95c.32 1.25.78 2.45 1.38 3.56A7.987 7.987 0 0 1 5.08 16zm2.95-8H5.08a7.987 7.987 0 0 1 4.33-3.56A15.65 15.65 0 0 0 8.03 8zM12 19.96c-.83-1.2-1.48-2.53-1.91-3.96h3.82c-.43 1.43-1.08 2.76-1.91 3.96zM14.34 14H9.66c-.09-.66-.16-1.32-.16-2s.07-1.35.16-2h4.68c.09.65.16 1.32.16 2s-.07 1.34-.16 2zm.25 5.56c.6-1.11 1.06-2.31 1.38-3.56h2.95a8.03 8.03 0 0 1-4.33 3.56zM16.36 14c.08-.66.14-1.32.14-2s-.06-1.34-.14-2h3.38c.16.64.26 1.31.26 2s-.1 1.36-.26 2h-3.38z"
	iconGear  = "M19.14 12.94c.04-.3.06-.61.06-.94s-.02-.64-.07-.94l2.03-1.58a.49.49 0 0 0 .12-.61l-1.92-3.32a.49.49 0 0 0-.59-.22l-2.39.96a7.03 7.03 0 0 0-1.62-.94l-.36-2.54A.48.48 0 0 0 13.92 2h-3.84a.48.48 0 0 0-.48.41l-.36 2.54c-.59.24-1.13.57-1.62.94l-2.39-.96a.48.48 0 0 0-.59.22L2.72 8.47a.48.48 0 0 0 .12.61l2.03 1.58c-.05.3-.07.62-.07.94s.02.64.07.94l-2.03 1.58a.49.49 0 0 0-.12.61l1.92 3.32c.12.22.37.29.59.22l2.39-.96c.5.38 1.03.7 1.62.94l.36 2.54c.05.24.24.41.48.41h3.84c.24 0 .44-.17.47-.41l.36-2.54c.59-.24 1.13-.56 1.62-.94l2.39.96c.22.08.47 0 .59-.22l1.92-3.32a.48.48 0 0 0-.12-.61zM12 15.6a3.6 3.6 0 1 1 0-7.2 3.6 3.6 0 0 1 0 7.2z"
)

var (
	//go:embed ntp/passwords.html
	passwordsHTML     string
	passwordsTemplate = template.Must(template.New("passwords").Parse(passwordsHTML))
)

type passwordRow struct {
	ID                             int64
	Site, User, Note               string
	Link                           template.URL // "": the site isn't one of http or https
	Show, Copy, Name, Edit, Delete template.URL
}

type passkeyRow struct {
	RP, User string
	Delete   template.URL
}

type passwordGroup struct {
	Name, Find string
	To         template.URL
	Count      int
}

// passwordsGroup is the name that the logins of an origin stand under.
func passwordsGroup(origin string) string {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" {
		return origin
	}
	host := u.Hostname()
	if d, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return d
	}
	return host
}

func passwordsDoes(what string, id int64) template.URL {
	return template.URL(passwordsDo + what + "?id=" + strconv.FormatInt(id, 10))
}

// passwordsPageHTML is the page at, for logins without their passwords.
func passwordsPageHTML(at string, all []settings.WebLogin, passkeys []settings.WebPasskey, never []string, m *mode.Mode, light bool) string {
	d := struct {
		C                                settingsColors
		Search, Key, Globe, Gear, Clear  string
		Prefs, On, Any, Auto             bool
		Site, Dots                       string
		Home, Settings, Set, SetAuto, Do template.URL
		Groups                           []passwordGroup
		Passkeys                         []passkeyRow
		Rows                             []passwordRow
		Never                            []passwordRow
	}{C: settingsPalette(light), Search: iconSearch, Key: iconKey, Globe: iconGlobe, Gear: iconGear, Clear: iconClear,
		Dots: hiddenPassword, Home: PasswordsURL, Settings: passwordsPrefs, On: m.Bool(savePasswords), Any: len(all) > 0,
		Set: setTo(savePasswords, strconv.FormatBool(!m.Bool(savePasswords))), Prefs: at == passwordsPrefs,
		Auto: m.Bool(autoSignIn), SetAuto: setTo(autoSignIn, strconv.FormatBool(!m.Bool(autoSignIn))), Do: passwordsDo}
	if site, ok := strings.CutPrefix(at, passwordsOf); ok {
		if s, err := url.PathUnescape(site); err == nil {
			d.Site = s
		}
	}
	for _, l := range all {
		name := passwordsGroup(l.Origin)
		if d.Site != "" {
			if name == d.Site {
				d.Rows = append(d.Rows, passwordRow{ID: l.ID, Site: siteShown(l.Origin), User: l.Username, Note: l.Note, Link: template.URL(l.Origin),
					Show: passwordsDoes("show", l.ID), Copy: passwordsDoes("copy", l.ID), Name: passwordsDoes("user", l.ID), Edit: passwordsDoes("edit", l.ID), Delete: passwordsDoes("delete", l.ID)})
			}
			continue
		}
		i := slices.IndexFunc(d.Groups, func(g passwordGroup) bool { return g.Name == name })
		if i < 0 {
			i = len(d.Groups)
			d.Groups = append(d.Groups, passwordGroup{Name: name, To: template.URL(passwordsOf + url.PathEscape(name))})
		}
		d.Groups[i].Count++
		d.Groups[i].Find += strings.ToLower(l.Origin + " " + l.Username + "\n")
	}
	slices.SortFunc(d.Groups, func(a, b passwordGroup) int { return cmp.Compare(a.Name, b.Name) })
	for _, pk := range passkeys {
		user := pk.UserDisplay
		if user == "" {
			user = pk.UserName
		} else if pk.UserName != "" && pk.UserName != user {
			user += " (" + pk.UserName + ")"
		}
		cid := base64.RawURLEncoding.EncodeToString(pk.CredentialID)
		d.Passkeys = append(d.Passkeys, passkeyRow{
			RP:     pk.RPID,
			User:   user,
			Delete: template.URL(passwordsDo + "delete-passkey?" + url.Values{"cid": {cid}}.Encode()),
		})
	}
	for _, o := range never {
		d.Never = append(d.Never, passwordRow{Site: siteShown(o), Delete: template.URL(passwordsDo + "allow?" + url.Values{"site": {o}}.Encode())})
	}
	var b strings.Builder
	if err := passwordsTemplate.Execute(&b, d); err != nil {
		return "<!doctype html><title>Password Manager</title><p>" + template.HTMLEscapeString(err.Error())
	}
	return b.String()
}

// isPasswords reports whether at is one of the password manager's pages.
func isPasswords(at string) bool {
	at = builtInURL(at)
	return at == PasswordsURL || at == passwordsPrefs || strings.HasPrefix(at, passwordsOf)
}

// passwordsDo does what a control of chrome://password-manager asks for: show,
// copy, user, edit or delete one (by its id), adding and save (what is in the
// page's form), allow (a site), delete-passkey, import, importreplace, importskip,
// importcancel, importdone, export. It
// returns the page to load then, or true if that one stays. No program that
// drives the browser gets a password out of here.
func (w *Tab) passwordsDo(what string, q url.Values) (string, bool) {
	st, at := w.opt.Store, builtInURL(w.currentURL())
	if st == nil || w.win.driven() {
		return "", true
	}
	ctx, cancel := context.WithTimeout(w.ctx, passwordsWaits)
	defer cancel()
	fail := func(err error) (string, bool) {
		w.showActionToast("That didn't work: "+err.Error(), passwordsAnswer)
		return "", true
	}
	if what == "allow" {
		if err := st.WebLoginNever(ctx, q.Get("site"), false); err != nil {
			return fail(err)
		}
		return at, false
	}
	if what == "delete-passkey" {
		cid, err := base64.RawURLEncoding.DecodeString(q.Get("cid"))
		if err != nil || len(cid) == 0 {
			return at, false
		}
		if err := st.WebPasskeyDelete(ctx, cid); err != nil {
			return fail(err)
		}
		w.showActionToast("Passkey deleted", passwordsAnswer)
		return at, false
	}
	if s, done, ok := w.passwordsMore(ctx, what, q); ok {
		return s, done
	}
	all, err := st.WebLoginList(ctx)
	if err != nil {
		return fail(err)
	}
	id, _ := strconv.ParseInt(q.Get("id"), 10, 64)
	i := slices.IndexFunc(all, func(l settings.WebLogin) bool { return l.ID == id })
	if i < 0 {
		return at, false
	}
	l := all[i]
	switch what {
	case "delete":
		if err := st.WebLoginDelete(ctx, id); err != nil {
			return fail(err)
		}
		w.showActionToast("Password deleted", passwordsAnswer)
		if !slices.ContainsFunc(all, func(o settings.WebLogin) bool {
			return o.ID != id && passwordsGroup(o.Origin) == passwordsGroup(l.Origin)
		}) {
			return PasswordsURL, false
		}
		return at, false
	case "user":
		w.web.copied = l.Username
		w.showActionToast("Username copied to clipboard", passwordsAnswer)
	case "edit", "show", "copy":
		c, ok, err := st.WebSecretGet(ctx, l.Origin, l.Username)
		if err != nil {
			return fail(err)
		}
		if !ok {
			w.showActionToast("Another computer or person has encrypted this password", passwordsAnswer)
			return "", true
		}
		if what == "edit" {
			f := passwordForm{ID: id, Site: l.Origin, User: l.Username, Password: c.Password, Taken: map[string][]string{l.Origin: {}}}
			for _, o := range all {
				if o.Origin == l.Origin && o.ID != id {
					f.Taken[o.Origin] = append(f.Taken[o.Origin], o.Username)
				}
			}
			known, err := st.WebLoginsOf(ctx, l.Origin)
			if err != nil {
				return fail(err)
			}
			for _, o := range known {
				if o.ID == id {
					f.Note = o.Note
				}
			}
			w.tellPage("formShows", f)
			break
		}
		if what == "copy" {
			w.web.copied = c.Password
			w.showActionToast("Password copied to clipboard", passwordsAnswer)
			break
		}
		w.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
			return content.ClickResult{Changed: showPassword(p, id, c.Password)}
		}, func(res content.ClickResult) { w.applyWebResult(res, 0) })
	}
	w.poke()
	return "", true
}

// showPassword puts the password into its field of the page, or takes it out.
func showPassword(p *content.Page, id int64, password string) (changed bool) {
	field, button := "password-"+strconv.FormatInt(id, 10), "show-"+strconv.FormatInt(id, 10)
	p.Doc.Walk(func(n *dom.Node) {
		switch n.Get("id") {
		case field:
			changed = true
			if n.Get("type") == "text" {
				n.SetAttr("type", "password")
				n.SetAttr("value", hiddenPassword)
			} else {
				n.SetAttr("type", "text")
				n.SetAttr("value", password)
			}
		case button:
			says := "Hide password"
			if n.Get("title") == says {
				says = "Show password"
			}
			n.SetAttr("title", says)
			n.SetAttr("aria-label", says)
		}
	})
	return changed
}

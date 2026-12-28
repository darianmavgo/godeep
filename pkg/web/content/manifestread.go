package content

import (
	"fmt"
	"image/color"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/publicsuffix"
	"golang.org/x/text/language"

	"github.com/darianmavgo/gomium/web/css"
	"godeep/pkg/web/fetch"
)

// What is in a web app manifest, read as blink does it
// (modules/manifest/manifest_parser.cc): what is wrong is left out, and an error
// says so. Gomium installs no apps; the developer tools show all this. The names of
// the values are those that the DevTools protocol gives them.

// ManifestError is something wrong in a manifest. A critical one makes it useless.
type ManifestError struct {
	Message      string
	Critical     bool
	Line, Column int // 0 without a place
}

// Manifest is what a manifest says, with what it doesn't say filled in.
type Manifest struct {
	Name, ShortName, Description *string
	Dir, Display, Orientation    string
	Lang                         string
	Overrides                    []string
	StartURL, ID, Scope          string
	started                      bool // it names the start itself
	Icons                        []ManifestImage
	Screenshots                  []ManifestShot
	Shortcuts                    []ManifestShortcut
	Share                        *ManifestShare
	Files                        []ManifestFiles
	Protocols                    [][2]string // a scheme, and the address for it
	Extensions                   []string    // origins
	Related                      []ManifestApp
	PreferRelated                bool
	Launch                       string // without a launch_handler ""
	Theme, Background            *color.NRGBA
}

type ManifestImage struct {
	URL, Type string
	Sizes     [][2]int // 0, 0 is any
	purposes  []string
}

type ManifestShot struct {
	Image      ManifestImage
	FormFactor string
	Label      *string
}

type ManifestShortcut struct{ Name, URL string }

type ManifestFilter struct {
	Name    string
	Accepts []string
}

type ManifestShare struct {
	Action, Method, Enctype string
	Title, Text, URL        *string
	Files                   []ManifestFilter
}

type ManifestFiles struct {
	Action, Name, Launch string
	Accepts              []ManifestFilter
}

type ManifestApp struct {
	ID  *string
	URL string
}

type manifestReader struct {
	at, doc *url.URL // the manifest's address and the document's
	scope   *url.URL
	custom  bool // it has an id
	errors  []ManifestError
	failed  bool
	files   int // extensions of file handlers so far
}

// readManifest reads the manifest in s, which came from at for the document at doc.
// It returns nil if s is no use.
func readManifest(s string, at, doc *url.URL) (*Manifest, []ManifestError) {
	r := &manifestReader{at: at, doc: doc}
	v, message, line, column := readManifestJSON(s)
	if message != "" {
		return nil, []ManifestError{{message, true, line, column}}
	}
	o, ok := v.(*manifestObject)
	if !ok {
		return nil, []ManifestError{{Message: "root element must be a valid JSON object.", Critical: true}}
	}
	m := r.read(o)
	if r.failed {
		m = nil
	}
	return m, r.errors
}

func (r *manifestReader) say(format string, a ...any) {
	r.errors = append(r.errors, ManifestError{Message: fmt.Sprintf(format, a...)})
}

func (r *manifestReader) fail(format string, a ...any) {
	r.say(format, a...)
	r.errors[len(r.errors)-1].Critical = true
	r.failed = true
}

func (r *manifestReader) read(o *manifestObject) *Manifest {
	m := &Manifest{Dir: r.dir(o), Lang: r.lang(o)}
	m.Name, m.ShortName, m.Description = r.line(o, "name"), r.line(o, "short_name"), r.string(o, "description", true)

	start := r.url(o, "start_url", r.at, r.sameOrigin)
	if m.started = start != nil; !m.started {
		start = r.doc
	}
	m.StartURL = addressText(start)
	id := start
	if s, text := o.vals["id"].(string); !text || s != "" {
		if u := r.url(o, "id", &url.URL{Scheme: start.Scheme, Host: start.Host, Path: "/"}, r.sameOrigin); u != nil {
			id, r.custom = u, true
		}
	}
	m.ID = addressText(cutAddress(id, false))

	r.scope = cutAddress(start, true)
	r.scope.Path, r.scope.RawPath = r.scope.Path[:strings.LastIndexByte(r.scope.Path, '/')+1], ""
	if u := r.url(o, "scope", r.at, nil); u != nil {
		if withinScope(start, u) {
			r.scope = cutAddress(u, true)
		} else {
			r.say("property 'scope' ignored. Start url should be within scope of scope URL.")
		}
	}
	m.Scope = addressText(r.scope)

	m.Display = r.display(o)
	m.Overrides = r.overrides(o)
	m.Orientation = r.orientation(o)
	m.Icons = r.images(o, "icons")
	r.localImages(o)
	m.Screenshots = r.screenshots(o)
	m.Share = r.share(o)
	m.Files = r.fileHandlers(o)
	m.Protocols = r.protocols(o)
	m.Extensions = r.extensions(o)
	if note := r.object(o, "note_taking"); note != nil {
		r.url(note, "new_note_url", r.at, r.inScope)
	}
	m.Related = r.related(o)
	if v, ok := o.get("prefer_related_applications"); ok {
		if m.PreferRelated, ok = v.(bool); !ok {
			r.say("property 'prefer_related_applications' ignored, type boolean expected.")
		}
	}
	r.migrateFrom(o)
	r.migrateTo(o)
	m.Theme, m.Background = r.color(o, "theme_color"), r.color(o, "background_color")
	r.string(o, "gcm_sender_id", true)
	m.Shortcuts = r.shortcuts(o)
	r.permissions(o)
	r.url(o, "update_manifest_url", nil, nil)
	m.Launch = r.launch(o)
	r.string(o, "version", false)
	for _, k := range []string{"name_localized", "short_name_localized", "description_localized"} {
		r.localText(o, k)
	}
	return m
}

// trimText takes away the white space at both ends that blink's StripWhiteSpace does.
func trimText(s string) string {
	return strings.TrimFunc(s, func(c rune) bool { return c != 0x85 && c != 0xa0 && unicode.IsSpace(c) })
}

func (r *manifestReader) string(o *manifestObject, key string, trim bool) *string {
	v, ok := o.get(key)
	if !ok {
		return nil
	}
	s, ok := v.(string)
	if !ok {
		r.say("property '%s' ignored, type string expected.", key)
		return nil
	}
	if trim {
		s = trimText(s)
	}
	return &s
}

// line is a string on one line; an empty one counts as none.
func (r *manifestReader) line(o *manifestObject, key string) *string {
	s := r.string(o, key, true)
	if s == nil {
		return nil
	}
	one := strings.NewReplacer("\n", "", "\r", "", "\t", "").Replace(*s)
	if one == "" {
		return nil
	}
	return &one
}

func (r *manifestReader) array(o *manifestObject, key string) []manifestValue {
	v, ok := o.get(key)
	if !ok {
		return nil
	}
	l, ok := v.([]manifestValue)
	if !ok {
		r.say("property '%s' ignored, type array expected.", key)
	}
	return l
}

func (r *manifestReader) object(o *manifestObject, key string) *manifestObject {
	v, ok := o.get(key)
	if !ok {
		return nil
	}
	is, ok := v.(*manifestObject)
	if !ok {
		r.say("property '%s' ignored, type object expected.", key)
	}
	return is
}

// member is a string of an object that errors call name.
func (r *manifestReader) member(o *manifestObject, name, key string, required bool) *string {
	v, ok := o.get(key)
	if !ok {
		if required {
			r.say("property '%s' of '%s' not present.", key, name)
		}
		return nil
	}
	s, ok := v.(string)
	if !ok {
		r.say("property '%s' of '%s' ignored, type string expected.", key, name)
		return nil
	}
	if s = trimText(s); s == "" {
		r.say("property '%s' of '%s' is an empty string.", key, name)
		if required {
			return nil
		}
	}
	return &s
}

// strayPercent stands for a % that begins no code, which url.Parse refuses.
const strayPercent = "%FE%FF%FE"

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// manifestAddress is s seen from base, which may be nil.
func manifestAddress(s string, base *url.URL) *url.URL {
	var b strings.Builder
	query := false
	for i := range len(s) {
		if s[i] == '?' || s[i] == '#' {
			query = s[i] == '?'
		}
		if query && (s[i] >= 0x80 || s[i] == ' ' || s[i] == '"' || s[i] == '<' || s[i] == '>') {
			fmt.Fprintf(&b, "%%%02X", s[i])
		} else if s[i] == '%' && (i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2])) {
			b.WriteString(strayPercent)
		} else {
			b.WriteByte(s[i])
		}
	}
	return parseAddress(b.String(), base)
}

func addressText(u *url.URL) string {
	if u == nil {
		return ""
	}
	return strings.ReplaceAll(u.String(), strayPercent, "%")
}

// cutAddress is a copy of u without its fragment, and without its query if that is
// said.
func cutAddress(u *url.URL, query bool) *url.URL {
	c := *u
	c.Fragment, c.RawFragment = "", ""
	if query {
		c.RawQuery, c.ForceQuery = "", false
	}
	return &c
}

func sameOrigins(a, b *url.URL) bool {
	return a.Host != "" && a.Host == b.Host && a.Scheme == b.Scheme
}

func withinScope(u, scope *url.URL) bool {
	return sameOrigins(u, scope) && strings.HasPrefix(u.EscapedPath(), scope.EscapedPath())
}

// The rules say why an address won't do.
func (r *manifestReader) sameOrigin(u *url.URL) string {
	if sameOrigins(u, r.doc) {
		return ""
	}
	return "should be same origin as document."
}

func (r *manifestReader) sameSite(u *url.URL) string {
	if fetch.SameSite(u, r.doc) {
		return ""
	}
	return "should be same site as document."
}

func (r *manifestReader) inScope(u *url.URL) string {
	if withinScope(u, r.scope) {
		return ""
	}
	return "should be within scope of the manifest."
}

func (r *manifestReader) url(o *manifestObject, key string, base *url.URL, rule func(*url.URL) string) *url.URL {
	s := r.string(o, key, false)
	if s == nil {
		return nil
	}
	if base != nil && base.Scheme == "data" {
		base = r.doc
	}
	u := manifestAddress(*s, base)
	if u == nil {
		r.say("property '%s' ignored, URL is invalid.", key)
		return nil
	}
	if rule != nil {
		if why := rule(u); why != "" {
			r.say("property '%s' ignored, %s", key, why)
			return nil
		}
	}
	return u
}

// choice is the first string of a member, which may be a list of them, that names
// has, or "".
func (r *manifestReader) choice(o *manifestObject, key string, names map[string]string) string {
	v, ok := o.get(key)
	if !ok {
		return ""
	}
	l := []manifestValue{v}
	if _, one := v.(string); !one {
		if l, ok = v.([]manifestValue); !ok {
			r.say("property '%s' ignored, type string or array of strings expected.", key)
			return ""
		}
	}
	for _, v := range l {
		s, ok := v.(string)
		if !ok {
			r.say("%s value '%s' ignored, string expected.", key, writeManifestJSON(v))
			continue
		}
		if is := names[strings.ToLower(s)]; is != "" {
			return is
		}
		r.say("%s value '%s' ignored, unknown value.", key, s)
	}
	return ""
}

func (r *manifestReader) color(o *manifestObject, key string) *color.NRGBA {
	s := r.string(o, key, true)
	if s == nil {
		return nil
	}
	c, current, ok := css.ParseColor(*s)
	if !ok || current {
		r.say("property '%s' ignored, '%s' is not a valid color.", key, *s)
		return nil
	}
	return &c
}

func (r *manifestReader) dir(o *manifestObject) string {
	s := r.string(o, "dir", true)
	if s == nil {
		return "kAuto"
	}
	switch strings.ToLower(*s) {
	case "ltr":
		return "kLTR"
	case "rtl":
		return "kRTL"
	case "auto":
	default:
		r.say("unknown 'dir' value ignored.")
	}
	return "kAuto"
}

func (r *manifestReader) lang(o *manifestObject) string {
	s := r.string(o, "lang", true)
	if s == nil || *s == "" {
		return ""
	}
	tag := languageTag(*s)
	if tag == "" {
		r.say("property 'lang' ignored, invalid language tag '%s'.", *s)
	}
	return tag
}

// languageTag writes the name of a language as Chromium's base::i18n does, or
// returns "" if it isn't one.
func languageTag(s string) string {
	switch strings.ToLower(s) {
	case "zh-chs":
		return "zh-CN"
	case "zh-cht":
		return "zh-TW"
	}
	parts := strings.FieldsFunc(s, func(c rune) bool { return c == '-' || c == '_' })
	if len(parts) == 0 || strings.Count(s, "-")+strings.Count(s, "_") != len(parts)-1 {
		return ""
	}
	for i, p := range parts {
		letters := !strings.ContainsFunc(p, func(c rune) bool { return c|0x20 < 'a' || c|0x20 > 'z' })
		if strings.ContainsFunc(p, func(c rune) bool { return c > 0x7f || !isWord(byte(c)) }) || len(p) > 8 {
			return ""
		}
		if i == 0 && (!letters || len(p) < 2 || len(p) == 4) {
			return ""
		}
		if len(p) == 1 { // of an extension, which has a form of its own
			break
		}
		if i > 0 && len(p) == 3 && letters || len(p) == 4 && i > 1 && letters {
			return "" // blink's library knows no such parts
		}
	}
	if strings.EqualFold(s, "mo") { // Go makes it ro-MD
		return "ro"
	}
	if strings.EqualFold(parts[0], "sh") { // it is left as it is
		parts[0] = "sh"
		return strings.Join(parts, "-")
	}
	if t, err := language.Parse(s); err == nil {
		if t, err = (language.DeprecatedBase | language.Macro).Canonicalize(t); err == nil && t.String() != "nb" {
			return t.String()
		}
	}
	for i, p := range parts {
		switch {
		case i > 0 && len(p) == 4 && p[0] > '9':
			parts[i] = strings.ToUpper(p[:1]) + strings.ToLower(p[1:])
		case i > 0 && len(p) == 2:
			parts[i] = strings.ToUpper(p)
		default:
			parts[i] = strings.ToLower(p)
		}
	}
	return strings.Join(parts, "-")
}

func isWord(c byte) bool { return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z' }

var manifestDisplays = map[string]string{"browser": "kBrowser", "minimal-ui": "kMinimalUi", "standalone": "kStandalone", "fullscreen": "kFullscreen",
	"window-controls-overlay": "kWindowControlsOverlay", "tabbed": "kTabbed", "unframed": "kUnframed"}

func (r *manifestReader) display(o *manifestObject) string {
	s := r.string(o, "display", true)
	if s == nil {
		return "kUndefined"
	}
	is := manifestDisplays[strings.ToLower(*s)]
	switch is {
	case "":
		r.say("unknown 'display' value ignored.")
	case "kWindowControlsOverlay", "kTabbed", "kUnframed":
		r.say("inapplicable 'display' value ignored.")
	default:
		return is
	}
	return "kUndefined"
}

func (r *manifestReader) overrides(o *manifestObject) (out []string) {
	for _, v := range r.array(o, "display_override") {
		s, _ := v.(string)
		one, _ := v.(*manifestObject)
		if one != nil {
			s, _ = one.vals["display"].(string)
		}
		s = trimText(s)
		is := manifestDisplays[strings.ToLower(s)]
		if is == "" || is == "kTabbed" || is == "kUnframed" { // the last two are switched off
			continue
		}
		if one != nil {
			if l, _ := one.vals["url_patterns"].([]manifestValue); slices.ContainsFunc(l, func(v manifestValue) bool { _, ok := v.(*manifestObject); return ok }) {
				r.say("display override '%s' ignored, url_patterns are not allowed.", s)
				continue
			}
		}
		out = append(out, is)
	}
	return out
}

func (r *manifestReader) orientation(o *manifestObject) string {
	s := r.string(o, "orientation", true)
	if s == nil {
		return "DEFAULT"
	}
	switch is := strings.ToLower(*s); is {
	case "portrait-primary", "portrait-secondary", "landscape-primary", "landscape-secondary", "any", "landscape", "portrait", "natural":
		return strings.ToUpper(strings.ReplaceAll(is, "-", "_"))
	}
	r.say("unknown 'orientation' value ignored.")
	return "DEFAULT"
}

func (r *manifestReader) images(o *manifestObject, key string) (out []ManifestImage) {
	for _, v := range r.array(o, key) {
		if one := r.image(v); one != nil {
			out = append(out, *one)
		}
	}
	return out
}

func (r *manifestReader) image(v manifestValue) *ManifestImage {
	o, ok := v.(*manifestObject)
	if !ok {
		return nil
	}
	src := r.url(o, "src", r.at, nil)
	if src == nil {
		return nil
	}
	if s := src.Scheme; s != "http" && s != "https" && s != "data" && s != r.doc.Scheme {
		r.say("property 'src' of 'icon' ignored, invalid scheme.")
		return nil
	}
	m := &ManifestImage{URL: addressText(src)}
	if s := r.string(o, "type", true); s != nil {
		m.Type = *s
	}
	if s := r.string(o, "sizes", false); s != nil {
		if m.Sizes = manifestSizes(*s); len(m.Sizes) == 0 {
			r.say("found icon with no valid size.")
		}
	}
	s := r.string(o, "purpose", false)
	if s == nil || strings.Trim(*s, " ") == "" {
		m.purposes = []string{"any"}
		return m
	}
	unknown := false
	for _, w := range strings.Split(*s, " ") {
		switch w = strings.ToLower(trimText(w)); w {
		case "":
		case "any", "monochrome", "maskable":
			m.purposes = append(m.purposes, w)
		default:
			unknown = true
		}
	}
	if len(m.purposes) == 0 {
		r.say("found icon with no valid purpose; ignoring it.")
		return nil
	}
	if unknown {
		r.say("found icon with one or more invalid purposes; those purposes are ignored.")
	}
	return m
}

// manifestSizes are the sizes of an attribute sizes (WebIconSizesParser).
func manifestSizes(s string) (out [][2]int) {
	number := func(s string) int {
		if s == "" || s[0] < '1' || s[0] > '9' || strings.Trim(s, "0123456789") != "" {
			return -1
		}
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil {
			return 0
		}
		return int(n)
	}
	for _, f := range strings.FieldsFunc(s, func(c rune) bool { return strings.ContainsRune(" \t\n\f\r", c) }) {
		f = strings.ToLower(f)
		if f == "any" {
			out = append(out, [2]int{})
			continue
		}
		w, h, _ := strings.Cut(f, "x")
		if a, b := number(w), number(h); a >= 0 && b >= 0 {
			out = append(out, [2]int{a, b})
		}
	}
	return out
}

func (r *manifestReader) localImages(o *manifestObject) {
	l := r.object(o, "icons_localized")
	if l == nil {
		return
	}
	for _, k := range l.keys {
		if languageTag(k) == "" {
			r.say("property 'icons_localized' entry for '%s' ignored, invalid locale key.", k)
			continue
		}
		r.images(l, k)
	}
}

func (r *manifestReader) localText(o *manifestObject, name string) {
	l := o.object(name)
	if l == nil {
		return
	}
	for _, k := range l.keys {
		if languageTag(k) == "" {
			r.say("property '%s' entry for '%s' ignored, invalid locale key.", name, k)
			continue
		}
		of, _ := l.vals[k].(*manifestObject)
		if of == nil {
			continue
		}
		var text, lang *string
		if _, ok := of.get("value"); ok {
			text = r.member(of, name, "value", true)
		}
		if _, ok := of.get("lang"); ok {
			lang = r.member(of, name, "lang", false)
		}
		r.dir(of)
		if text != nil && lang != nil && *lang != "" && languageTag(*lang) == "" {
			r.say("property '%s' entry for '%s' ignored, invalid language tag '%s'.", name, k, *lang)
		}
	}
}

func (r *manifestReader) screenshots(o *manifestObject) (out []ManifestShot) {
	for _, v := range r.array(o, "screenshots") {
		pic := r.image(v)
		if pic == nil {
			continue
		}
		one := v.(*manifestObject)
		shot := ManifestShot{Image: *pic, FormFactor: "kUnknown"}
		if s := r.string(one, "form_factor", false); s != nil {
			switch strings.ToLower(*s) {
			case "wide":
				shot.FormFactor = "kWide"
			case "narrow":
				shot.FormFactor = "kNarrow"
			default:
				r.say("property 'form_factor' on screenshots has an invalid value, ignoring it.")
			}
		}
		shot.Label = r.string(one, "label", true)
		out = append(out, shot)
	}
	return out
}

func (r *manifestReader) shortcuts(o *manifestObject) (out []ManifestShortcut) {
	const most = 10
	for i, v := range r.array(o, "shortcuts") {
		if i == most {
			r.say("property 'shortcuts' contains more than %d valid elements, only the first %d are parsed.", most, most)
			break
		}
		one, ok := v.(*manifestObject)
		if !ok {
			continue
		}
		u := r.url(one, "url", r.at, r.inScope)
		if u == nil {
			r.say("property 'url' of 'shortcut' not present.")
			continue
		}
		name := r.member(one, "shortcut", "name", true)
		if name == nil {
			continue
		}
		r.member(one, "shortcut", "short_name", false)
		r.member(one, "shortcut", "description", false)
		for _, k := range []string{"name_localized", "short_name_localized", "description_localized"} {
			r.localText(one, k)
		}
		r.images(one, "icons")
		r.localImages(one)
		out = append(out, ManifestShortcut{*name, addressText(u)})
	}
	return out
}

// kindOf splits a media type without parameters; ok is false if s isn't one.
func kindOf(s string) (top, sub string, ok bool) {
	s = strings.Trim(s, " \t\n\f\r\v")
	if at := strings.IndexByte(s, ';'); at >= 0 {
		s = strings.TrimRight(s[:at], " \t\n\f\r\v")
	}
	top, sub, ok = strings.Cut(s, "/")
	token := func(s string) bool {
		return s != "" && !strings.ContainsFunc(s, func(c rune) bool { return c <= ' ' || c > '~' || strings.ContainsRune(`()<>@,;:\"/[]?=`, c) })
	}
	return top, sub, ok && token(top) && token(sub)
}

var topKinds = []string{"application", "audio", "example", "font", "image", "message", "model", "multipart", "text", "video"}

func topKind(s string) bool {
	s = strings.ToLower(s)
	switch s {
	case "x-scheme-handler", "x-content", "x-directory", "x-special":
		return false
	}
	return slices.Contains(topKinds, s) || len(s) > 2 && strings.HasPrefix(s, "x-")
}

func (r *manifestReader) shareFilter(o *manifestObject) *ManifestFilter {
	v, ok := o.get("name")
	if !ok {
		r.say("property 'name' missing.")
		return nil
	}
	f := &ManifestFilter{}
	if f.Name, ok = v.(string); !ok {
		r.say("property 'name' ignored, type string expected.")
	}
	if f.Name == "" {
		return nil
	}
	if v, ok = o.get("accept"); !ok {
		return nil
	}
	switch v := v.(type) {
	case string:
		f.Accepts = []string{v}
	case []manifestValue:
		for _, one := range v {
			if s, ok := one.(string); ok {
				f.Accepts = append(f.Accepts, s)
			} else {
				r.say("'accept' entry ignored, expected to be of type string.")
			}
		}
	default:
		r.say("property 'accept' ignored, type array or string expected.")
	}
	if len(f.Accepts) == 0 {
		return nil
	}
	return f
}

func (r *manifestReader) shareFiles(o *manifestObject) (out []ManifestFilter) {
	v, ok := o.get("files")
	if !ok {
		return nil
	}
	l, ok := v.([]manifestValue)
	if !ok {
		if _, one := v.(*manifestObject); !one {
			r.say("property 'files' ignored, type array or FileFilter expected.")
			return nil
		}
		l = []manifestValue{v}
	}
	for _, v := range l {
		one, ok := v.(*manifestObject)
		if !ok {
			r.say("files must be a sequence of non-empty file entries.")
		} else if f := r.shareFilter(one); f != nil {
			out = append(out, *f)
		}
	}
	return out
}

func (r *manifestReader) share(o *manifestObject) *ManifestShare {
	of := o.object("share_target")
	if of == nil {
		return nil
	}
	u := r.url(of, "action", r.at, r.inScope)
	if u == nil {
		r.say("property 'share_target' ignored. Property 'action' is invalid.")
		return nil
	}
	s := &ManifestShare{Action: addressText(u)}
	if v, ok := of.get("method"); !ok {
		r.say("Method should be set to either GET or POST. It currently defaults to GET.")
		s.Method = "kGet"
	} else if is, _ := v.(string); strings.EqualFold(is, "GET") {
		s.Method = "kGet"
	} else if strings.EqualFold(is, "POST") {
		s.Method = "kPost"
	}
	if v, ok := of.get("enctype"); !ok {
		r.say("Enctype should be set to either application/x-www-form-urlencoded or multipart/form-data. It currently defaults to application/x-www-form-urlencoded")
		s.Enctype = "kFormUrlEncoded"
	} else if is, _ := v.(string); strings.EqualFold(is, "application/x-www-form-urlencoded") {
		s.Enctype = "kFormUrlEncoded"
	} else if strings.EqualFold(is, "multipart/form-data") {
		s.Enctype = "kMultipartFormData"
	}
	params := of.object("params")
	if params == nil {
		r.say("property 'share_target' ignored. Property 'params' type dictionary expected.")
		return nil
	}
	s.Text, s.Title, s.URL = r.string(params, "text", true), r.string(params, "title", true), r.string(params, "url", true)
	s.Files = r.shareFiles(params)
	many := s.Enctype == "kMultipartFormData"
	switch {
	case s.Method == "":
		r.say("invalid method. Allowed methods are:GET and POST.")
		return nil
	case s.Enctype == "":
		r.say("invalid enctype. Allowed enctypes are:application/x-www-form-urlencoded and multipart/form-data.")
		return nil
	case s.Method == "kGet" && many:
		r.say("invalid enctype for GET method. Only application/x-www-form-urlencoded is allowed.")
		return nil
	case len(s.Files) > 0 && !(s.Method == "kPost" && many):
		r.say("files are only supported with multipart/form-data POST.")
		return nil
	}
	for _, f := range s.Files {
		for _, a := range f.Accepts {
			if strings.HasPrefix(a, ".") {
				continue
			}
			if top, sub, ok := kindOf(a); !ok || !(top == "*" && sub == "*") && !topKind(top) {
				r.say("invalid mime type inside files.")
				return nil
			}
		}
	}
	return s
}

func (r *manifestReader) fileHandlers(o *manifestObject) (out []ManifestFiles) {
	for _, v := range r.array(o, "file_handlers") {
		one, ok := v.(*manifestObject)
		if !ok {
			r.say("FileHandler ignored, type object expected.")
			continue
		}
		u := r.url(one, "action", r.at, r.inScope)
		if u == nil {
			r.say("FileHandler ignored. Property 'action' is invalid.")
			continue
		}
		f := ManifestFiles{Action: addressText(u), Launch: "kSingleClient"}
		if s := r.string(one, "name", true); s != nil {
			f.Name = *s
		}
		if f.Accepts = r.fileKinds(one.object("accept")); len(f.Accepts) == 0 {
			r.say("FileHandler ignored. Property 'accept' is invalid.")
			continue
		}
		if s := r.choice(one, "launch_type", map[string]string{"single-client": "kSingleClient", "multiple-clients": "kMultipleClients"}); s != "" {
			f.Launch = s
		}
		out = append(out, f)
	}
	return out
}

func (r *manifestReader) fileKinds(o *manifestObject) (out []ManifestFilter) {
	const most = 300
	if o == nil || r.files > most {
		return nil
	}
	for _, kind := range o.keys {
		if top, sub, ok := kindOf(kind); !ok || len(top)+1+len(sub) != len(kind) || !topKind(top) || strings.HasPrefix(strings.ToLower(top), "x-") {
			r.say("invalid MIME type: %s", kind)
			continue
		}
		var names []string
		add := func(s string) {
			switch {
			case !strings.HasPrefix(s, ".") || len(s) < 2:
				r.say("property 'accept' file extension ignored, must start with a '.' and contain at least one extension character.")
			case strings.ContainsFunc(s, func(c rune) bool { return unicode.In(c, unicode.Cc, unicode.Cf) }):
				r.say("property 'accept' file extension ignored, contains invalid control or format characters.")
			default:
				names = append(names, s)
			}
		}
		switch v := o.vals[kind].(type) {
		case string:
			add(v)
		case []manifestValue:
			for _, one := range v {
				if s, ok := one.(string); ok {
					add(s)
				} else {
					r.say("property 'accept' file extension ignored, type string expected.")
				}
			}
		default:
			r.say("property 'accept' type ignored. File extensions must be type array or type string.")
			continue
		}
		r.files += len(names)
		if over := r.files - most; over > 0 {
			at := len(names) - over
			r.say("property 'accept': too many total file extensions, ignoring extensions starting from \"%s\"", names[at])
			names = names[:at]
		}
		if len(names) > 0 {
			out = append(out, ManifestFilter{kind, names})
		}
		if r.files > most {
			break
		}
	}
	slices.SortFunc(out, func(a, b ManifestFilter) int { return strings.Compare(a.Name, b.Name) })
	return out
}

var handledSchemes = strings.Fields("bitcoin cabal dat did doi dweb ethereum geo hyper im ipfs ipns irc ircs magnet mailto matrix mms news nntp openpgp4fpr sip sms smsto ssb ssh tel urn webcal wtai xmpp ftp ftps sftp")

// refusedScheme says why sites may not handle a scheme, or "".
func refusedScheme(s string) string {
	letter := func(c rune) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
	if s == "" || !letter(rune(s[0])) || strings.ContainsFunc(s, func(c rune) bool { return c > '~' || !isWord(byte(c)) && !strings.ContainsRune("+-.", c) }) {
		return "The scheme name '" + s + "' is not allowed by URI syntax (RFC3986)."
	}
	low := strings.ToLower(s)
	if rest, ok := strings.CutPrefix(low, "web+"); ok {
		if rest == "" || strings.ContainsFunc(rest, func(c rune) bool { return !letter(c) }) {
			return "The scheme name '" + s + "' is not allowed. Schemes starting with '" + s + "' must be followed by one or more ASCII letters."
		}
		return ""
	}
	if !slices.Contains(handledSchemes, low) {
		return "The scheme '" + s + "' doesn't belong to the scheme allowlist. Please prefix non-allowlisted schemes with the string 'web+'."
	}
	return ""
}

func (r *manifestReader) protocols(o *manifestObject) (out [][2]string) {
	for _, v := range r.array(o, "protocol_handlers") {
		one, ok := v.(*manifestObject)
		if !ok {
			r.say("protocol_handlers entry ignored, type object expected.")
			continue
		}
		if _, ok := one.get("protocol"); !ok {
			r.say("protocol_handlers entry ignored, required property 'protocol' is missing.")
			continue
		}
		scheme := r.string(one, "protocol", true)
		if scheme != nil {
			if why := refusedScheme(*scheme); why != "" {
				r.say("%s", why)
				scheme = nil
			}
		}
		if scheme == nil {
			r.say("protocol_handlers entry ignored, required property 'protocol' is invalid.")
			continue
		}
		if _, ok := one.get("url"); !ok {
			r.say("protocol_handlers entry ignored, required property 'url' is missing.")
			continue
		}
		u := r.url(one, "url", r.at, r.inScope)
		if u != nil && !strings.Contains(addressText(u), "%s") {
			r.say("The url provided ('%s') does not contain '%%s'.", addressText(u))
			u = nil
		}
		if u == nil {
			r.say("protocol_handlers entry ignored, required property 'url' is invalid.")
			continue
		}
		out = append(out, [2]string{*scheme, addressText(u)})
	}
	return out
}

func (r *manifestReader) extensions(o *manifestObject) (out []string) {
	const most = 10
	for i, v := range r.array(o, "scope_extensions") {
		if i == most {
			r.say("property 'scope_extensions' contains more than %d valid elements, only the first %d are parsed.", most, most)
			break
		}
		one, ok := v.(*manifestObject)
		if !ok {
			r.say("scope_extensions entry ignored, type object expected.")
			continue
		}
		_, kind := one.get("type")
		if _, origin := one.get("origin"); !kind || !origin {
			r.say("scope_extensions entry ignored, required properties 'type' and 'origin' are missing.")
			continue
		}
		if s := r.string(one, "type", true); s == nil || *s != "origin" {
			r.say("Scope extension 'type' invalid.")
			continue
		}
		s := r.string(one, "origin", true)
		if s == nil {
			r.say("Scope extension 'origin' invalid.")
			continue
		}
		if origin := r.extension(*s); origin != "" {
			out = append(out, origin)
		}
	}
	return out
}

func (r *manifestReader) extension(s string) string {
	const longest = 2000
	if len(s) > longest {
		r.say("scope_extensions entry ignored, 'origin' exceeds maximum character length of %d .", longest)
		return ""
	}
	u := parseAddress(s, nil)
	if u == nil || u.Host == "" {
		r.say("scope_extensions entry ignored, required property 'origin' is invalid.")
		return ""
	}
	if u.Scheme != "https" {
		r.say("scope_extensions entry ignored, required property 'origin' must use the https scheme.")
		return ""
	}
	u = fetch.Canonical(u)
	if !registeredHost(u.Hostname()) {
		r.say("scope_extensions entry ignored, domain of required property 'origin' is invalid.")
		return ""
	}
	return "https://" + strings.ReplaceAll(u.Host, "*", "%2A")
}

// registeredHost reports whether host is an address of the network or a name below
// a registry that is known.
func registeredHost(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	for at := host; ; {
		suffix, public := publicsuffix.PublicSuffix(at)
		if public {
			return suffix != host
		}
		_, above, ok := strings.Cut(suffix, ".") // of one who gives names to others
		if !ok {
			return false
		}
		at = above
	}
}

func (r *manifestReader) related(o *manifestObject) (out []ManifestApp) {
	for _, v := range r.array(o, "related_applications") {
		one, ok := v.(*manifestObject)
		if !ok {
			continue
		}
		if s := r.string(one, "platform", true); s == nil || *s == "" {
			r.say("'platform' is a required field, related application ignored.")
			continue
		}
		app := ManifestApp{ID: r.string(one, "id", true)}
		u := r.url(one, "url", r.at, nil)
		if u == nil && (app.ID == nil || *app.ID == "") {
			r.say("one of 'url' or 'id' is required, related application ignored.")
			continue
		}
		app.URL = addressText(u)
		out = append(out, app)
	}
	return out
}

// nonEmptyURL is url for a member whose empty text counts as none.
func (r *manifestReader) nonEmptyURL(o *manifestObject, key string) *url.URL {
	if s, ok := o.vals[key].(string); ok && s == "" {
		return nil
	}
	return r.url(o, key, r.at, r.sameSite)
}

func (r *manifestReader) migrateFrom(o *manifestObject) {
	l := r.array(o, "migrate_from")
	if l == nil {
		return
	}
	if !r.custom {
		r.say("property 'migrate_from' ignored, manifest must specify an 'id' property in order to receive a migration.")
		return
	}
	for _, v := range l {
		if s, ok := v.(string); ok {
			if u := manifestAddress(s, r.at); u == nil {
				r.say("migrate_from entry ignored, string is not a valid URL.")
			} else if r.sameSite(u) != "" {
				r.say("migrate_from entry ignored, id should be same site as document.")
			}
			continue
		}
		one, ok := v.(*manifestObject)
		if !ok {
			r.say("migrate_from entry ignored, type string or object expected.")
			continue
		}
		id := r.nonEmptyURL(one, "id")
		if id == nil {
			r.say("migrate_from entry ignored, 'id' is missing, not a valid URL, or should be same site as document.")
			continue
		}
		if u := r.url(one, "install_url", r.at, nil); u != nil && !sameOrigins(id, u) {
			r.say("migrate_from entry ignored, 'install_url' must be same origin as 'id'.")
			continue
		}
		r.choice(one, "behavior", map[string]string{"suggest": "kSuggest", "force": "kForce"})
	}
}

func (r *manifestReader) migrateTo(o *manifestObject) {
	to := r.object(o, "migrate_to")
	if to == nil {
		return
	}
	id := r.nonEmptyURL(to, "id")
	if id == nil {
		r.say("property 'migrate_to' ignored, 'id' is missing, not a valid URL, or should be same site as document.")
		return
	}
	if u := r.url(to, "install_url", r.at, nil); u == nil {
		r.say("property 'migrate_to' ignored, 'install_url' is missing or invalid.")
	} else if !sameOrigins(id, u) {
		r.say("property 'migrate_to' ignored, 'install_url' must be same origin as 'id'.")
	}
}

func (r *manifestReader) permissions(o *manifestObject) {
	v, ok := o.get("permissions_policy")
	if !ok {
		return
	}
	of, ok := v.(*manifestObject)
	if !ok {
		r.fail("property 'permissions_policy' invalid: object expected, found: %s", writeManifestJSON(v))
		return
	}
	for _, k := range of.keys {
		l, ok := of.vals[k].([]manifestValue)
		if !ok {
			r.fail("property 'permissions_policy' invalid: allowlist for '%s': array expected, found: %s", k, writeManifestJSON(of.vals[k]))
			return
		}
		for _, one := range l {
			if _, ok := one.(string); !ok {
				r.fail("property 'permissions_policy' invalid: allowlist for '%s': invalid element: string expected, found: %s", k, writeManifestJSON(one))
				return
			}
		}
	}
}

func (r *manifestReader) launch(o *manifestObject) string {
	v, ok := o.get("launch_handler")
	if !ok {
		return ""
	}
	of, ok := v.(*manifestObject)
	if !ok {
		r.say("launch_handler value ignored, object expected.")
		return ""
	}
	if s := r.choice(of, "client_mode", map[string]string{"auto": "kAuto", "navigate-new": "kNavigateNew", "navigate-existing": "kNavigateExisting", "focus-existing": "kFocusExisting"}); s != "" {
		return s
	}
	return "kAuto"
}

// kind is the media type of a picture, by its name if the manifest doesn't say.
func (m *ManifestImage) kind() string {
	if m.Type != "" {
		return strings.ToLower(m.Type)
	}
	name, _, _ := strings.Cut(m.URL, "#")
	name, _, _ = strings.Cut(name, "?")
	return map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".jpe": "image/jpeg", ".jfif": "image/jpeg", ".pjpeg": "image/jpeg", ".pjp": "image/jpeg",
		".webp": "image/webp", ".svg": "image/svg+xml", ".svgz": "image/svg+xml", ".gif": "image/gif", ".apng": "image/apng", ".avif": "image/avif", ".ico": "image/x-icon", ".bmp": "image/bmp"}[strings.ToLower(path.Ext(name))]
}

// The size that an app's icon has at least, and at most (InstallableEvaluator).
const manifestIconLeast, manifestIconMost = 144, 1024

// icon chooses the icon of the app (ManifestIconSelector::FindBestMatchingIcon);
// strict is for whether there is one that an installed app can have.
func (m *Manifest) icon(strict bool) *ManifestImage {
	var fits, drawn, any *ManifestImage
	best := 0
	for i := range m.Icons {
		ic := &m.Icons[i]
		kind := ic.kind()
		switch kind {
		case "image/png", "image/svg+xml", "image/webp":
		case "image/jpeg", "image/pjpeg", "image/jpg", "image/apng", "image/gif", "image/bmp", "image/vnd.microsoft.icon", "image/x-icon", "image/x-xbitmap", "image/x-png", "image/avif":
			if strict {
				continue
			}
		default:
			continue
		}
		if !slices.Contains(ic.purposes, "any") {
			continue
		}
		for _, s := range ic.Sizes {
			switch over := s[1] - manifestIconLeast; {
			case s == [2]int{} && kind == "image/svg+xml":
				drawn = ic
			case s == [2]int{}:
				any = ic
			case s[0] != s[1] || over < 0 || strict && s[0] > manifestIconMost:
			case fits == nil || over <= best:
				fits, best = ic, over
			}
		}
	}
	switch {
	case fits != nil && best == 0:
		return fits
	case drawn != nil:
		return drawn
	case any != nil:
		return any
	}
	return fits
}

// problems are the ids of what keeps the manifest's app from being installed
// (InstallableEvaluator::CheckInstallability).
func (m *Manifest) problems() (ids []string) {
	if !m.started {
		ids = append(ids, "start-url-not-valid")
	}
	if m.Name == nil && m.ShortName == nil {
		ids = append(ids, "manifest-missing-name-or-short-name")
	}
	if len(m.Overrides) > 0 {
		if m.Overrides[0] == "kBrowser" {
			ids = append(ids, "manifest-display-override-not-supported")
		}
	} else if m.Display == "kBrowser" || m.Display == "kUndefined" {
		ids = append(ids, "manifest-display-not-supported")
	}
	if m.icon(true) == nil {
		ids = append(ids, "manifest-missing-suitable-icon")
	}
	return ids
}

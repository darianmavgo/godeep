package cookies

import (
	"net/http"
	"slices"
	"strings"
	"time"
)

// Note is what the Issues panel has to say about a cookie: why it was held back, or
// what is wrong with it though it wasn't. The reasons are by the protocol
// (Audits.CookieExclusionReason and CookieWarningReason).
type Note struct {
	Name, Domain, Path string
	Excluded, Warned   []string
}

const unspecified = "SchemefulSameSiteUnspecifiedTreatedAsLax"

// issueWords are the reasons to hold a cookie back that make an issue, in the order of
// that; by the name that they have elsewhere.
var issueWords = [][2]string{
	{unspecified, "ExcludeSameSiteUnspecifiedTreatedAsLax"}, {"SameSiteNoneInsecure", "ExcludeSameSiteNoneInsecure"},
	{"SchemefulSameSiteLax", "ExcludeSameSiteLax"}, {"SchemefulSameSiteStrict", "ExcludeSameSiteStrict"},
}

// noteOn is the Note on k, which stays behind or isn't kept for why. warned are the
// warnings that hold in any case, oversize the one that comes before the others.
func noteOn(r Asked, k *Kept, why []string, oversize bool, warned ...string) (Note, bool) {
	n := Note{Name: k.Name, Domain: k.Domain, Path: k.Path}
	for _, w := range issueWords {
		if slices.Contains(why, w[0]) {
			n.Excluded = append(n.Excluded, w[1])
		}
	}
	if oversize {
		n.Warned = append(n.Warned, "WarnAttributeValueExceedsMaxSize")
	}
	// Of what is wrong with SameSite one is told only if nothing else is wrong.
	if !slices.ContainsFunc(why, func(s string) bool { return s != unspecified && s != "SameSiteNoneInsecure" }) {
		if slices.Contains(why, unspecified) {
			n.Warned = append(n.Warned, "WarnSameSiteUnspecifiedCrossSiteContext")
		}
		if slices.Contains(why, "SameSiteNoneInsecure") {
			n.Warned = append(n.Warned, "WarnSameSiteNoneInsecure")
		}
		n.Warned = append(n.Warned, warned...)
	}
	if len(why) == 0 && fromOtherSite(r.Partition) && k.TopSite == "" {
		n.Warned = append(n.Warned, "WarnThirdPartyPhaseout")
	}
	// A cookie that is only held back as its site wants it is no issue, unless
	// something about it is odd that has no word here.
	https := strings.EqualFold(r.URL.Scheme, "https")
	here := !https && Trusted(r.URL)
	odd := k.Secure && here ||
		k.SourceScheme == 1 && https || k.SourceScheme == 2 && !https && !here && !k.Secure ||
		!strings.HasPrefix(k.Domain, ".") && k.SourcePort > 0 && k.SourcePort != sourceOf(r.URL, false, time.Time{}).port && !(k.SourcePort == 443 && here)
	return n, len(n.Warned) > 0 || odd && len(n.Excluded) > 0
}

// NotesOn is the Notes on what Consider has found for r.
func NotesOn(r Asked, all []Considered) (out []Note) {
	for _, c := range all {
		var warned []string
		if (!r.SameSite || fromOtherSite(r.Partition)) && r.TopLevel && !isSafeMethod(r.Method) && c.SameSite <= http.SameSiteDefaultMode && !slices.Contains(c.Why, unspecified) {
			warned = []string{"WarnSameSiteUnspecifiedLaxAllowUnsafe"}
		}
		if n, ok := noteOn(r, &c.Kept, c.Why, false, warned...); ok {
			out = append(out, n)
		}
	}
	return out
}

// NotesOnSet is the Notes on the cookies that an answer to r with the headers h sets.
// Nothing changes by it; ask before they are stored.
func (j *CookieJar) NotesOnSet(r Asked, h http.Header) (out []Note) {
	if j == nil || r.URL == nil {
		return nil
	}
	j.mu.RLock()
	defer j.mu.RUnlock()
	for _, line := range h["Set-Cookie"] {
		k, why := j.refusesLine(r, h, line)
		if k == nil {
			continue // it never becomes a cookie
		}
		if n, ok := noteOn(r, k, why, oversized(line)); ok {
			out = append(out, n)
		}
	}
	return out
}

// oversized reports whether an attribute of line is left out for its length.
func oversized(line string) bool {
	for i, a := range strings.Split(line, ";") {
		if _, v, _ := strings.Cut(a, "="); i > 0 && len(trim(v)) > maxAttribute {
			return true
		}
	}
	return false
}

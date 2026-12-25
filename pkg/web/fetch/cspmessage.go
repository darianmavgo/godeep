package fetch

import (
	"net/url"
	"slices"
	"strings"
	"unicode/utf16"
)

var cspDeeds = map[string]string{
	"base-uri": "Setting the document's base URI to '", "connect-src": "Connecting to '", "default-src": "Fetching content from '",
	"font-src": "Loading the font '", "form-action": "Sending form data to '", "frame-src": "Framing '", "img-src": "Loading the image '",
	"manifest-src": "Loading a manifest from '", "media-src": "Loading media from  '", "object-src": "Loading plugin data from '",
	"script-src": "Loading the script '", "script-src-elem": "Loading the script '", "script-src-attr": "Loading the script '",
	"style-src": "Loading the stylesheet '", "style-src-elem": "Loading the stylesheet '", "style-src-attr": "Loading the stylesheet '",
	"worker-src": "Creating a worker from '",
}

// Message is what Chromium's console says of the violation (csp_directive_list.cc,
// and content_security_policy.cc of its network service for frames).
func (v *Violation) Message() string {
	if v.why != "" {
		return v.why
	}
	rule := v.Effective + " " + strings.Join(v.sources, " ")
	end := " The action has been blocked."
	if v.ReportOnly {
		end = " The policy is report-only, so the violation has been logged but no further action has been taken."
	}
	has := func(s ...string) bool {
		return slices.ContainsFunc(v.sources, func(e string) bool {
			return slices.ContainsFunc(s, func(s string) bool { return len(e) >= len(s) && strings.EqualFold(e[:len(s)], s) })
		})
	}
	switch v.Blocked {
	case "eval":
		return "Evaluating a string as JavaScript violates the following Content Security Policy directive because 'unsafe-eval' is not an allowed source of script: \"" + rule + "\"." + end
	case "inline":
		deed, attr := "Executing inline script", strings.HasSuffix(v.Directive, "-attr")
		script := strings.HasPrefix(v.Directive, "script")
		switch {
		case !script:
			deed = "Applying inline style"
		case attr:
			deed = "Executing inline event handler"
		}
		why := " Note that 'unsafe-inline' is ignored if either a hash or nonce value is present in the source list."
		if !has("'unsafe-inline'") || !has("'nonce-", "'sha256-", "'sha384-", "'sha512-") {
			why = " Either the 'unsafe-inline' keyword, a hash ('" + v.hash + "'), or a nonce ('nonce-...') is required to enable inline execution."
			if attr && !has("'unsafe-hashes'") {
				why += " Note that hashes do not apply to event handlers, style attributes and javascript: navigations unless the 'unsafe-hashes' keyword is present."
			}
			if v.Effective == "default-src" {
				why += " Note also that '" + map[bool]string{true: "script", false: "style"}[script] + "-src' was not explicitly set, so 'default-src' is used as a fallback."
			}
		}
		return deed + " violates the following Content Security Policy directive '" + rule + "'." + why + end
	}
	why, last := "", ""
	if v.Effective != v.Directive {
		why = " Note that '" + v.Directive + "' was not explicitly set, so '" + v.Effective + "' is used as a fallback."
	}
	if slices.Contains(v.sources, "*") {
		why += " Note that '*' matches only URLs with network schemes ('http', 'https', 'ws', 'wss'), or URLs whose scheme matches `self`'s scheme. The scheme '" + v.scheme() + ":' must be added explicitly."
	}
	of := "Content Security Policy directive: \""
	if v.Directive == "frame-src" {
		end, last = " The request has been blocked.", "\n"
		if v.ReportOnly {
			of, end = "report-only "+of, " The violation has been logged, but no further action has been taken."
		}
		why, end = end+why, ""
	}
	return cspDeeds[v.Directive] + elided(v.address) + "' violates the following " + of + rule + "\"." + why + end + last
}

func (v *Violation) scheme() string {
	if u, err := url.Parse(v.address); err == nil {
		return u.Scheme
	}
	return ""
}

// elided is a long address as consoles show it (KURL::ElidedString).
func elided(s string) string {
	u := utf16.Encode([]rune(s))
	if len(u) <= 1024 {
		return s
	}
	return string(utf16.Decode(u[:511])) + "..." + string(utf16.Decode(u[len(u)-510:]))
}

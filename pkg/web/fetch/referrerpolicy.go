package fetch

import (
	"net/url"
	"strings"
)

// referrerPolicies are the valid Referrer Policy tokens
// (https://w3c.github.io/webappsec-referrer-policy/#referrer-policies).
var referrerPolicies = map[string]bool{
	"no-referrer": true, "no-referrer-when-downgrade": true, "same-origin": true, "origin": true,
	"strict-origin": true, "origin-when-cross-origin": true, "strict-origin-when-cross-origin": true,
	"unsafe-url": true,
}

// ParseReferrerPolicy returns the policy a Referrer-Policy header or a
// <meta name="referrer"> content sets: the last token a browser recognizes
// (header values are comma lists so newer tokens can fall back), plus the
// legacy meta keywords never/always/default/origin-when-crossorigin. It is ""
// when nothing valid is set, which leaves the current policy in place.
func ParseReferrerPolicy(v string) string {
	policy := ""
	for _, tok := range strings.Split(v, ",") {
		t := strings.ToLower(strings.TrimSpace(tok))
		switch t {
		case "never":
			t = "no-referrer"
		case "always":
			t = "unsafe-url"
		case "default":
			t = "strict-origin-when-cross-origin"
		case "origin-when-crossorigin":
			t = "origin-when-cross-origin"
		}
		if referrerPolicies[t] {
			policy = t
		}
	}
	return policy
}

// ReferrerForPolicy is the Referer a document at ref sends to target under
// policy ("" means Chromium's default, strict-origin-when-cross-origin).
// It is "" when no Referer is sent.
func ReferrerForPolicy(policy string, ref, target *url.URL) string {
	if ref == nil || target == nil {
		return ""
	}
	scheme := strings.ToLower(ref.Scheme)
	if scheme != "http" && scheme != "https" || ref.Host == "" {
		return ""
	}
	full := *ref
	full.User = nil
	full.Fragment, full.RawFragment = "", ""
	if full.Path == "" && full.Opaque == "" {
		full.Path = "/"
	}
	origin := scheme + "://" + ref.Host + "/"
	downgrade := scheme == "https" && strings.ToLower(target.Scheme) != "https" && strings.ToLower(target.Scheme) != "wss"
	same := SameOrigin(ref, target)
	switch policy {
	case "no-referrer":
		return ""
	case "unsafe-url":
		return full.String()
	case "origin":
		return origin
	case "same-origin":
		if same {
			return full.String()
		}
		return ""
	case "strict-origin":
		if downgrade {
			return ""
		}
		return origin
	case "origin-when-cross-origin":
		if same {
			return full.String()
		}
		return origin
	case "no-referrer-when-downgrade":
		if downgrade {
			return ""
		}
		return full.String()
	}
	if downgrade {
		return ""
	}
	if same {
		return full.String()
	}
	return origin
}

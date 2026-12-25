package fetch

import (
	"slices"
	"strings"
)

// Features are what a permissions policy may name, in the order that
// document.featurePolicy of Chromium 162 gives on Windows.
var Features = strings.Fields(`geolocation ch-ua-full-version-list cross-origin-isolated screen-wake-lock on-device-speech-recognition translator
	publickey-credentials-get ch-ua-arch bluetooth compute-pressure focus-without-user-activation ch-prefers-reduced-transparency
	deferred-fetch web-app-installation usb ch-save-data publickey-credentials-create deferred-fetch-minimal
	ch-downlink ch-ua-form-factors otp-credentials payment ch-ua ch-ua-model
	ch-ect autoplay camera language-detector private-state-token-issuance digital-credentials-get
	accelerometer ch-ua-platform-version idle-detection language-model speaker-selection ch-viewport-height
	captured-surface-control local-fonts ch-ua-platform midi ch-ua-full-version xr-spatial-tracking
	clipboard-read gamepad display-capture keyboard-map aria-notify local-network
	ch-ua-high-entropy-values ch-width ch-prefers-reduced-motion encrypted-media local-network-access gyroscope
	serial ch-rtt ch-ua-mobile window-management unload ch-dpr
	ch-prefers-color-scheme ch-ua-wow64 fullscreen identity-credentials-get private-state-token-redemption hid
	summarizer ch-ua-bitness digital-credentials-create storage-access sync-xhr ch-device-memory
	ch-viewport-width picture-in-picture loopback-network magnetometer clipboard-write media-playback-while-not-visible
	microphone`)

// Notice is a message for the console.
type Notice struct{ Level, Text string }

// PolicyNotices is what Chromium's console says of the headers Feature-Policy and
// Permissions-Policy of a document (permissions_policy_parser.cc). reporting: of
// those that only report.
func PolicyNotices(feature, permissions []string, reporting bool) []Notice {
	end := " header: "
	if reporting {
		end = "-Report-Only header: "
	}
	var named []string
	theirs := permissionNotices(strings.Join(permissions, ", "), &named)
	var own []Notice
	var both []string
	for _, item := range strings.Split(strings.Join(feature, ", "), ",") {
		for _, name := range allowNotices(item, &own) {
			if slices.Contains(named, name) && !slices.Contains(both, name) {
				both = append(both, name)
			}
		}
	}
	if len(both) > 0 {
		own = append(own, Notice{"warn", "Some features are specified in both Feature-Policy and Permissions-Policy header: " + strings.Join(both, ", ") +
			". Values defined in Permissions-Policy header will be used."})
	}
	for i := range own {
		own[i].Text = "Error with Feature-Policy" + end + own[i].Text
	}
	for i := range theirs {
		theirs[i].Text = "Error with Permissions-Policy" + end + theirs[i].Text
	}
	return append(own, theirs...)
}

// AllowNotices is what the console says of a frame's attribute allow, and the
// features that it names.
func AllowNotices(allow string) (l []Notice, named []string) {
	named = allowNotices(allow, &l)
	return l, named
}

func allowNotices(policy string, l *[]Notice) (named []string) {
	for _, entry := range strings.Split(policy, ";") {
		words := strings.Fields(entry)
		if len(words) == 0 {
			continue
		}
		if !slices.Contains(Features, words[0]) {
			*l = append(*l, Notice{"warn", "Unrecognized feature: '" + words[0] + "'."})
			continue
		}
		for _, w := range words[1:] {
			switch low := strings.ToLower(w); {
			case low == "'self'", low == "'src'", low == "'none'", w == "*":
			case originOf(strings.Replace(w, "://*.", "://", 1)) == "":
				*l = append(*l, Notice{"warn", "Unrecognized origin: '" + w + "'."})
			}
		}
		named = append(named, words[0])
	}
	return named
}

// permissionNotices reads the dictionary of a header Permissions-Policy.
func permissionNotices(header string, named *[]string) (l []Notice) {
	type member struct {
		name  string
		items []string
	}
	var all []member
	if strings.TrimSpace(header) == "" {
		return nil
	}
	for _, m := range splitOutside(header, ',') {
		name, items, ok := dictionaryMember(strings.Trim(m, " \t"))
		if !ok {
			return []Notice{{"error", "Parse of permissions policy failed because of errors reported by structured header parser."}}
		}
		if i := slices.IndexFunc(all, func(m member) bool { return m.name == name }); i >= 0 {
			all[i].items = items
			continue
		}
		all = append(all, member{name, items})
	}
	for _, m := range all {
		for _, item := range m.items {
			switch {
			case item == "*", item == "self", item[0] == '"':
			case item[0] >= 'a' && item[0] <= 'z', item[0] >= 'A' && item[0] <= 'Z', item[0] == '*':
				l = append(l, Notice{"warn", "Invalid allowlist item(" + item + ") for feature " + m.name + ". Allowlist item must be *, self or quoted url."})
			default:
				l = append(l, Notice{"warn", "Invalid allowlist item for feature " + m.name + ". Allowlist item must be *, self, or quoted url."})
			}
		}
	}
	for _, m := range all {
		if !slices.Contains(Features, m.name) {
			l = append(l, Notice{"warn", "Unrecognized feature: '" + m.name + "'."})
			continue
		}
		*named = append(*named, m.name)
		for _, item := range m.items {
			if item[0] == '"' && len(item) > 2 && originOf(strings.Replace(item[1:len(item)-1], "://*.", "://", 1)) == "" {
				l = append(l, Notice{"warn", "Unrecognized origin: '" + item[1:len(item)-1] + "'."})
			}
		}
	}
	return l
}

// dictionaryMember reads a member of a dictionary of RFC 8941: its key and items,
// which keep their quotes. What comes after a semicolon isn't looked at.
func dictionaryMember(s string) (name string, items []string, ok bool) {
	i := 0
	for i < len(s) && (s[i] >= 'a' && s[i] <= 'z' || s[i] == '*' || i > 0 && (s[i] >= '0' && s[i] <= '9' || strings.IndexByte("_-.", s[i]) >= 0)) {
		i++
	}
	if name = s[:i]; name == "" {
		return "", nil, false
	}
	s = s[i:]
	if s == "" || s[0] == ';' {
		return name, []string{"?1"}, true // true, as a boolean
	}
	if s[0] != '=' || len(s) == 1 {
		return "", nil, false
	}
	list := s[1] == '('
	if s = s[1:]; list {
		s = s[1:]
	}
	for {
		if list {
			s = strings.TrimLeft(s, " ")
			if strings.HasPrefix(s, ")") {
				rest := s[1:]
				return name, items, rest == "" || rest[0] == ';'
			}
		}
		end := 0
		if strings.HasPrefix(s, `"`) {
			for end = 1; end < len(s) && s[end] != '"'; end++ {
				if s[end] == '\\' {
					end++
				}
			}
			if end >= len(s) {
				return "", nil, false
			}
			end++
		} else {
			for end < len(s) && strings.IndexByte(" ;)(\",'", s[end]) < 0 {
				end++
			}
		}
		if end == 0 {
			return "", nil, false
		}
		items = append(items, s[:end])
		s = s[end:]
		if strings.HasPrefix(s, ";") { // parameters
			if j := strings.IndexAny(s, " )"); list && j >= 0 {
				s = s[j:]
			} else {
				s = ""
			}
		}
		if !list {
			return name, items, s == ""
		}
		if s == "" || s[0] != ' ' && s[0] != ')' {
			return "", nil, false
		}
	}
}

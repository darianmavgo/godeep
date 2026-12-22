package youtube

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// AccountInfo describes the signed-in Google/YouTube account shown in GoFar's
// YouTube browse header.
type AccountInfo struct {
	SignedIn  bool
	Name      string
	Handle    string
	Email     string
	AvatarURL string
}

// DisplayLabel returns the best human-readable label for the signed-in badge.
func (a AccountInfo) DisplayLabel() string {
	switch {
	case a.Name != "" && a.Handle != "":
		return a.Name + " (" + a.Handle + ")"
	case a.Name != "" && a.Email != "":
		return a.Name + " (" + a.Email + ")"
	case a.Name != "":
		return a.Name
	case a.Handle != "":
		return a.Handle
	case a.Email != "":
		return a.Email
	case a.SignedIn:
		return "Signed in"
	default:
		return ""
	}
}

// SAPISIDHash computes YouTube InnerTube's standard SAPISIDHASH Authorization
// header value for origin (e.g. "https://www.youtube.com").
func SAPISIDHash(sapisid, origin string, now time.Time) string {
	ts := now.Unix()
	sum := sha1.Sum([]byte(fmt.Sprintf("%d %s %s", ts, sapisid, origin)))
	return fmt.Sprintf("SAPISIDHASH %d_%x", ts, sum)
}

// AccountMenuPayload returns the InnerTube JSON body for
// /youtubei/v1/account/account_menu.
func AccountMenuPayload() []byte {
	return []byte(`{"context":{"client":{"clientName":"WEB","clientVersion":"` + webClientVersion + `","hl":"en","gl":"US"}}}`)
}

// ParseAccountMenu extracts AccountInfo from a YouTube
// /youtubei/v1/account/account_menu JSON response (or ytInitialData).
func ParseAccountMenu(raw []byte) AccountInfo {
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return AccountInfo{}
	}
	var out AccountInfo
	walkAccountJSON(root, &out)
	if out.Name != "" || out.Handle != "" || out.Email != "" || out.AvatarURL != "" {
		out.SignedIn = true
	}
	return out
}

func walkAccountJSON(v any, out *AccountInfo) {
	switch x := v.(type) {
	case map[string]any:
		if hdr, ok := x["activeAccountHeaderRenderer"].(map[string]any); ok {
			if s := ytText(hdr["accountName"]); s != "" && out.Name == "" {
				out.Name = s
			}
			if s := ytText(hdr["channelHandle"]); s != "" && out.Handle == "" {
				out.Handle = s
			}
			if s := ytText(hdr["email"]); s != "" && out.Email == "" {
				out.Email = s
			}
			if u := ytThumbURL(hdr["accountPhoto"]); u != "" && out.AvatarURL == "" {
				out.AvatarURL = u
			}
		}
		if btn, ok := x["topbarMenuButtonRenderer"].(map[string]any); ok {
			if u := ytThumbURL(btn["avatar"]); u != "" && out.AvatarURL == "" {
				out.AvatarURL = u
			}
		}
		for _, child := range x {
			walkAccountJSON(child, out)
		}
	case []any:
		for _, child := range x {
			walkAccountJSON(child, out)
		}
	}
}

func ytText(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	if s, ok := m["simpleText"].(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	if runs, ok := m["runs"].([]any); ok {
		var sb strings.Builder
		for _, r := range runs {
			if rm, ok := r.(map[string]any); ok {
				if t, ok := rm["text"].(string); ok {
					sb.WriteString(t)
				}
			}
		}
		return strings.TrimSpace(sb.String())
	}
	return ""
}

func ytThumbURL(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	thumbs, ok := m["thumbnails"].([]any)
	if !ok || len(thumbs) == 0 {
		return ""
	}
	for _, t := range thumbs {
		if tm, ok := t.(map[string]any); ok {
			if u, ok := tm["url"].(string); ok && (strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://")) {
				return u
			}
		}
	}
	return ""
}

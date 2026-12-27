package devtools

import (
	"encoding/base64"
	"strings"

	"godeep/pkg/web/content"
)

// The part of Page that is about the web app manifest, for the Application panel
// (content/browser/devtools/protocol/page_handler.cc and
// chrome/browser/devtools/protocol/page_handler_desktop.cc).

func init() {
	Join("Page", func(s *Session) Part {
		m := &appManifest{s}
		none := func(*Call) (any, error) { return map[string]any{"subApps": []any{}}, nil }
		return Part{Commands: Commands{
			"getAppManifest":          m.get,
			"getInstallabilityErrors": m.installable,
			"getAppId":                m.id,
			"getManifestIcons":        m.icons,
			"getSubApps":              none, // apps are never installed
			"getSiblingSubApps":       none,
		}}
	})
}

type appManifest struct{ s *Session }

// ask runs fn with what became of the page's manifest.
func (m *appManifest) ask(c *Call, fn func(a *content.ManifestAnswer) (any, error)) (any, error) {
	if m.s.page == nil {
		return nil, &Error{Code: internalError, Message: "Internal error"}
	}
	reply := c.Later()
	m.s.page.AskManifest(func(a *content.ManifestAnswer) { reply(fn(a)) })
	return nil, nil
}

func (m *appManifest) get(c *Call) (any, error) {
	var in struct{ ManifestID *string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	return m.ask(c, func(a *content.ManifestAnswer) (any, error) {
		id := ""
		if a.Manifest != nil {
			id = a.Manifest.ID
		}
		if in.ManifestID != nil && *in.ManifestID != id {
			return nil, invalid("Page manifest id %s does not match the input %s", id, *in.ManifestID)
		}
		return a.Protocol(), nil
	})
}

func (m *appManifest) id(c *Call) (any, error) {
	return m.ask(c, func(a *content.ManifestAnswer) (any, error) {
		out := map[string]any{}
		if a.URL != "" && a.Manifest != nil {
			out["appId"] = a.Manifest.ID
			start, _, _ := strings.Cut(a.Manifest.StartURL, "#")
			_, start, _ = strings.Cut(start, "://")
			out["recommendedId"] = start[max(0, strings.IndexByte(start, '/')):]
		}
		return out, nil
	})
}

func (m *appManifest) installable(c *Call) (any, error) {
	if m.s.page == nil {
		return nil, &Error{Code: serverError, Message: "Unable to fetch errors for target"}
	}
	reply := c.Later()
	m.s.page.AskInstallable(func(ids []string) {
		l := []any{}
		for _, id := range ids {
			args := []any{}
			if id == "manifest-missing-suitable-icon" || id == "no-acceptable-icon" {
				args = append(args, map[string]any{"name": "minimum-icon-size-in-pixels", "value": "144"})
			}
			l = append(l, map[string]any{"errorId": id, "errorArguments": args})
		}
		reply(map[string]any{"installabilityErrors": l}, nil)
	})
	return nil, nil
}

func (m *appManifest) icons(c *Call) (any, error) {
	if m.s.page == nil {
		return nil, &Error{Code: serverError, Message: "Unable to fetch icons for target"}
	}
	reply := c.Later()
	m.s.page.AskIcon(func(png []byte) {
		out := map[string]any{}
		if len(png) > 0 {
			out["primaryIcon"] = base64.StdEncoding.EncodeToString(png)
		}
		reply(out, nil)
	})
	return nil, nil
}

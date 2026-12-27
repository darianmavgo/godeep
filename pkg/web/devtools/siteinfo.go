package devtools

import (
	"cmp"
	"net/url"
	"strings"

	"godeep/pkg/web/cookies"
)

// Small questions of the Application panel, from domains that have little else here:
// private state tokens, of which Gomium has none, the features that parts of the panel
// depend on, and which site an origin is of. Nor has Gomium sessions bound to the device,
// or a list of ads to know them by, so there are none of either, as in Chromium for a page
// without them.

func init() {
	Join("Storage", func(*Session) Part {
		return Part{Commands: Commands{
			"getTrustTokens": func(*Call) (any, error) { return map[string]any{"tokens": []any{}}, nil },
			"clearTrustTokens": func(c *Call) (any, error) {
				var in struct {
					Issuer string `json:"issuerOrigin"`
				}
				if err := c.Bind(&in); err != nil {
					return nil, err
				}
				if originOf(in.Issuer) == "" {
					return nil, invalid("%s is not a valid URL", in.Issuer)
				}
				return map[string]any{"didDeleteTokens": false}, nil
			},
		}}
	})
	Join("Network", func(s *Session) Part {
		return Part{Commands: Commands{
			"enableDeviceBoundSessions": func(c *Call) (any, error) {
				var in struct {
					Enable bool `json:"enable"`
				}
				if err := cmp.Or(need(c, "enable"), c.Bind(&in)); err != nil {
					return nil, err
				}
				if in.Enable {
					s.Event("Network.deviceBoundSessionsAdded", map[string]any{"sessions": []any{}})
				}
				return nil, nil
			},
			"deleteDeviceBoundSession": func(c *Call) (any, error) {
				var in struct {
					Key struct {
						Site string  `json:"site"`
						ID   *string `json:"id"`
					} `json:"key"`
				}
				if err := cmp.Or(need(c, "key"), c.Bind(&in)); err != nil {
					return nil, err
				}
				if in.Key.ID == nil {
					return nil, &Error{Code: invalidParams, Message: "Invalid parameters", Data: "Failed to deserialize params.key.id - BINDINGS: mandatory field missing"}
				}
				if originOf(in.Key.Site) == "" {
					return nil, invalid("Invalid site URL")
				}
				return nil, nil
			},
			"enableReportingApi": func(*Call) (any, error) { return nil, nil }, // Gomium sends no reports, so there are none to show
			"fetchSchemefulSite": func(c *Call) (any, error) {
				var in struct {
					Origin string `json:"origin"`
				}
				if err := c.Bind(&in); err != nil {
					return nil, err
				}
				return map[string]any{"schemefulSite": schemefulSite(in.Origin)}, nil
			},
		}}
	})
	Register("Ads", func(*Session) Part {
		return Part{Commands: Commands{
			"getAdMetrics": func(*Call) (any, error) {
				return map[string]any{"metrics": map[string]any{"viewportAdDensityByArea": 0, "averageViewportAdDensityByArea": 0, "viewportAdCount": 0, "averageViewportAdCount": 0,
					"totalAdCpuTime": 0, "totalAdNetworkBytes": 0, "updateAdFrames": []any{}, "removeAdFrames": []any{}}}, nil
			},
			"getAdScripts": func(*Call) (any, error) { return map[string]any{"newScripts": []any{}}, nil },
		}}
	})
	Join("Page", func(*Session) Part {
		on := false
		return Part{Commands: Commands{
			"enable":  func(*Call) (any, error) { on = true; return nil, nil },
			"disable": func(*Call) (any, error) { on = false; return nil, nil },
			"setAdBlockingEnabled": func(c *Call) (any, error) {
				if err := need(c, "enabled"); err != nil {
					return nil, err
				}
				if !on {
					return nil, &Error{Code: serverError, Message: "Page domain is disabled."}
				}
				return nil, nil
			},
			"getSpellCheckCustomDictionary": func(c *Call) (any, error) {
				if err := need(c, "frameId"); err != nil {
					return nil, err
				}
				return map[string]any{"words": []any{}}, nil
			},
		}}
	})
	Register("SystemInfo", func(*Session) Part {
		return Part{Commands: Commands{"getFeatureState": func(c *Call) (any, error) {
			var in struct {
				Feature string `json:"featureState"`
			}
			if err := c.Bind(&in); err != nil {
				return nil, err
			}
			if in.Feature != "DIPS" { // Chromium also knows features by their names in its own code
				return nil, invalid("Unknown feature")
			}
			return map[string]any{"featureEnabled": true}, nil
		}}}
	})
	Register("WebMCP", func(*Session) Part { // pages offer no tools
		none := func(*Call) (any, error) { return nil, nil }
		return Part{Commands: Commands{"enable": none, "disable": none}}
	})
}

// schemefulSite is net::SchemefulSite::Serialize of an address.
func schemefulSite(address string) string {
	origin := originOf(address)
	if origin == "" {
		return "null"
	}
	u, err := url.Parse(origin)
	if err != nil {
		return "null"
	}
	if u.Scheme == "file" {
		return origin
	}
	host := cookies.RegistrableDomain(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host
}

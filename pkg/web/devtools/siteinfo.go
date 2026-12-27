package devtools

import (
	"net/url"
	"strings"

	"godeep/pkg/web/cookies"
)

// Small questions of the Application panel, from domains that have little else here:
// private state tokens, of which Gomium has none, the features that parts of the panel
// depend on, and which site an origin is of.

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
	Join("Network", func(*Session) Part {
		return Part{Commands: Commands{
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

package devtools

import (
	"context"
	"net/url"
	"strings"

	"godeep/pkg/web/content"
)

// Storage is what a site keeps, all kinds together
// (content/browser/devtools/protocol/storage_handler.cc). Its commands for cookies
// are in cookies.go.

func init() { Register("Storage", newStorage) }

type storage struct {
	s   *Session
	set map[string]bool // the storage keys whose quota this session has set
}

func newStorage(s *Session) Part {
	t := &storage{s: s, set: map[string]bool{}}
	return Part{Commands: Commands{
		"getStorageKey":          t.key,
		"getStorageKeyForFrame":  t.key,
		"getUsageAndQuota":       t.usage,
		"overrideQuotaForOrigin": t.override,
		"clearDataForOrigin":     t.clear,
		"clearDataForStorageKey": t.clear,
	}, Close: func() {
		for key := range t.set {
			if s.page != nil {
				s.page.SetSiteQuota(key, -1) // it ends with who asked for it
			}
		}
	}}
}

type siteCall struct {
	Origin       string   `json:"origin"`
	StorageKey   *string  `json:"storageKey"`
	StorageTypes string   `json:"storageTypes"`
	QuotaSize    *float64 `json:"quotaSize"`
}

// site reads c and finds the storage key it is for: that in it, or that of its origin
// where it isn't in another site's page.
func (t *storage) site(c *Call) (in siteCall, key string, err error) {
	if err := c.Bind(&in); err != nil {
		return in, "", err
	}
	if in.QuotaSize != nil && *in.QuotaSize < 0 {
		return in, "", invalid("quotaSize must be non-negative")
	}
	if t.s.page == nil {
		return in, "", &Error{Code: internalError, Message: "Internal error"}
	}
	if in.StorageKey != nil {
		origin := content.OriginOf(*in.StorageKey)
		if own := originOf(origin); own == "" || own != origin || !strings.HasPrefix(*in.StorageKey, origin+"/") {
			return in, "", invalid("Unable to deserialize storage key")
		}
		return in, *in.StorageKey, nil
	}
	origin := originOf(in.Origin)
	if origin == "" {
		return in, "", invalid("%s is not a valid URL", in.Origin)
	}
	return in, content.SerializedKey(origin), nil
}

// originOf is the origin of a URL, or "" if it has none that keeps anything.
func originOf(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	host, port := strings.ToLower(u.Host), u.Port()
	if port == "80" && u.Scheme == "http" || port == "443" && u.Scheme == "https" {
		host = strings.TrimSuffix(host, ":"+port)
	}
	return u.Scheme + "://" + host
}

func (t *storage) usage(c *Call) (any, error) {
	_, key, err := t.site(c)
	if err != nil {
		return nil, err
	}
	type kind struct {
		StorageType string `json:"storageType"`
		Usage       int64  `json:"usage"`
	}
	u := t.s.page.SiteUsage(key)
	quota, set := t.s.page.SiteQuota(key)
	return map[string]any{
		"usage": u.Files + u.IDB + u.Caches + u.Workers, "quota": quota, "overrideActive": set,
		"usageBreakdown": []kind{{"file_systems", u.Files}, {"indexeddb", u.IDB}, {"cache_storage", u.Caches}, {"service_workers", u.Workers}},
	}, nil
}

func (t *storage) override(c *Call) (any, error) {
	in, key, err := t.site(c)
	if err != nil {
		return nil, err
	}
	n := int64(-1)
	if in.QuotaSize != nil {
		n = int64(*in.QuotaSize)
	}
	if t.s.page.SetSiteQuota(key, n); n >= 0 {
		t.set[key] = true
	} else {
		delete(t.set, key)
	}
	return nil, nil
}

// siteData are the kinds that clearing knows. Nothing keeps shaders here.
var siteData = map[string]content.SiteData{
	"cookies": 0, "shader_cache": 0, "file_systems": content.SiteFiles, "indexeddb": content.SiteDatabases,
	"local_storage": content.SiteLocalStorage, "service_workers": content.SiteWorkers, "cache_storage": content.SiteCaches,
	"all": content.SiteFiles | content.SiteDatabases | content.SiteLocalStorage | content.SiteWorkers | content.SiteCaches,
}

func (t *storage) clear(c *Call) (any, error) {
	in, key, err := t.site(c)
	if err != nil {
		return nil, err
	}
	var what content.SiteData
	known, jar := false, false
	for _, kind := range strings.Split(in.StorageTypes, ",") {
		kind = strings.TrimSpace(kind)
		if data, ok := siteData[kind]; ok {
			known, what = true, what|data
			jar = jar || kind == "cookies" || kind == "all"
		}
	}
	if !known {
		return nil, invalid("No valid storage type specified")
	}
	if u, err := url.Parse(content.OriginOf(key)); jar && err == nil {
		if err := t.s.page.CookieJar().DropHost(context.Background(), u.Hostname()); err != nil {
			return nil, err
		}
	}
	if what != 0 {
		t.s.page.ClearSite(key, what)
	}
	return nil, nil
}

// frame is the page in the frame with an id, or nil.
func (s *Session) pageOf(frame string) *content.Page {
	if s.page != nil && frame == s.FrameID() {
		return s.page
	}
	return nil
}

func (t *storage) key(c *Call) (any, error) {
	var in struct {
		FrameID *string `json:"frameId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.FrameID == nil {
		return nil, invalid("Target is not a supported worker type for storage inspection.")
	}
	p := t.s.pageOf(*in.FrameID)
	if p == nil {
		return nil, invalid("Frame tree node for given frame not found")
	}
	key := p.StorageKey()
	if key == "" {
		return nil, &Error{Code: serverError, Message: "Frame corresponds to an opaque origin and its storage key cannot be serialized"}
	}
	return map[string]any{"storageKey": key}, nil
}

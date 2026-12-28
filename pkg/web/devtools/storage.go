package devtools

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"godeep/pkg/web/content"
)

// Storage is what a site keeps, all kinds together
// (content/browser/devtools/protocol/storage_handler.cc). Its commands for cookies
// are in cookies.go.

func init() { Register("Storage", newStorage) }

type storage struct {
	s   *Session
	set map[string]bool // the storage keys whose quota this session has set

	mu      sync.Mutex
	tracked [3]map[string]bool // the storage keys of which this session wants events
	stop    func()
}

// The kinds of tracked.
const (
	trackBuckets = iota
	trackDatabases
	trackCaches
)

func newStorage(s *Session) Part {
	t := &storage{s: s, set: map[string]bool{}}
	return Part{Commands: Commands{
		"getStorageKey":          t.key,
		"getStorageKeyForFrame":  t.key,
		"getUsageAndQuota":       t.usage,
		"overrideQuotaForOrigin": t.override,
		"clearDataForOrigin":     t.clear,
		"clearDataForStorageKey": t.clear,

		"setStorageBucketTracking": t.buckets,
		"deleteStorageBucket":      t.deleteBucket,
		// Gomium deletes no data of sites that only lead elsewhere, so there are none.
		"runBounceTrackingMitigations":     func(*Call) (any, error) { return fields{"deletedSites": []string{}}, nil },
		"trackIndexedDBForOrigin":          t.track(trackDatabases, true),
		"trackIndexedDBForStorageKey":      t.track(trackDatabases, true),
		"untrackIndexedDBForOrigin":        t.track(trackDatabases, false),
		"untrackIndexedDBForStorageKey":    t.track(trackDatabases, false),
		"trackCacheStorageForOrigin":       t.track(trackCaches, true),
		"trackCacheStorageForStorageKey":   t.track(trackCaches, true),
		"untrackCacheStorageForOrigin":     t.track(trackCaches, false),
		"untrackCacheStorageForStorageKey": t.track(trackCaches, false),
	}, Page: func(p *content.Page) {
		if t.stop != nil && p != nil { // else nothing is wanted yet, or the next page is on its way
			t.watch(p)
		}
	}, Close: func() {
		t.watch(nil)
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
	Enable       bool     `json:"enable"`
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
		if !isKey(*in.StorageKey) {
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

// isKey reports whether s is a storage key as Chromium writes it.
func isKey(s string) bool {
	origin := content.OriginOf(s)
	return origin != "" && originOf(origin) == origin && strings.HasPrefix(s, origin+"/")
}

// originOf is the origin of a URL, or "" if it has none that keeps anything.
func originOf(s string) string {
	u, err := url.Parse(s)
	if err == nil && u.Scheme == "file" {
		return "file://"
	}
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

func (t *storage) key(c *Call) (any, error) {
	var in struct {
		FrameID *string `json:"frameId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.FrameID == nil {
		if w := t.s.worker(); w == nil || t.s.page == nil || w.Kind() == "worklet" {
			return nil, invalid("Target is not a supported worker type for storage inspection.")
		}
		key := t.s.page.StorageKey()
		if key == "" {
			return nil, &Error{Code: serverError, Message: "Target corresponds to an opaque origin and its storage key cannot be serialized"}
		}
		return map[string]any{"storageKey": key}, nil
	}
	if t.s.page == nil || t.s.worker() != nil {
		return nil, invalid("Frame host not found")
	}
	key, ok := t.s.page.FrameSite(*in.FrameID)
	if !ok && *in.FrameID == t.s.FrameID() {
		key, ok = t.s.page.StorageKey(), true
	}
	if !ok {
		return nil, invalid("Frame tree node for given frame not found")
	}
	if key == "" {
		return nil, &Error{Code: serverError, Message: "Frame corresponds to an opaque origin and its storage key cannot be serialized"}
	}
	return map[string]any{"storageKey": key}, nil
}

// watch has the session told of what becomes of the sites in p's profile.
func (t *storage) watch(p *content.Page) {
	if t.stop != nil {
		t.stop()
		t.stop = nil
	}
	if p != nil {
		t.stop = p.WatchSites(t.changed)
	}
}

// want notes whether events of a kind are wanted of a site, and reports whether that is new.
func (t *storage) want(kind int, key string, on bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tracked[kind] == nil {
		t.tracked[kind] = map[string]bool{}
	}
	was := t.tracked[kind][key]
	if on {
		t.tracked[kind][key] = true
	} else {
		delete(t.tracked[kind], key)
	}
	return on && !was
}

func (t *storage) track(kind int, on bool) Command {
	return func(c *Call) (any, error) {
		_, key, err := t.site(c)
		if err != nil {
			return nil, err
		}
		if t.stop == nil {
			t.watch(t.s.page)
		}
		t.want(kind, key, on)
		return nil, nil
	}
}

func (t *storage) buckets(c *Call) (any, error) {
	in, key, err := t.site(c)
	if err != nil {
		return nil, err
	}
	if t.stop == nil {
		t.watch(t.s.page)
	}
	id := t.s.page.SiteBucket(key)
	if t.want(trackBuckets, key, in.Enable) {
		if id != 0 {
			t.made(key, content.BucketInfo{ID: id})
		}
		for _, b := range t.s.page.SiteBuckets(key) {
			t.made(key, b)
		}
	}
	return nil, nil
}

// made tells of a bucket. The one that each site has is without a name.
func (t *storage) made(key string, b content.BucketInfo) {
	of := map[string]any{"storageKey": key}
	if b.Name != "" {
		of["name"] = b.Name
	}
	t.s.Event("Storage.storageBucketCreatedOrUpdated", map[string]any{"bucketInfo": map[string]any{
		"bucket": of, "id": strconv.Itoa(b.ID), "expiration": b.Expires / 1000, "quota": b.Quota, "persistent": b.Persisted, "durability": "relaxed",
	}})
}

func (t *storage) deleteBucket(c *Call) (any, error) {
	var in struct {
		Bucket struct {
			StorageKey string  `json:"storageKey"`
			Name       *string `json:"name"`
		} `json:"bucket"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if t.s.page == nil {
		return nil, &Error{Code: internalError, Message: "Internal error"}
	}
	if !isKey(in.Bucket.StorageKey) {
		return nil, invalid("Unable to deserialize storage key")
	}
	if in.Bucket.Name == nil {
		return nil, invalid("Can't delete the default bucket.")
	}
	t.s.page.DropBucket(in.Bucket.StorageKey, *in.Bucket.Name)
	return nil, nil
}

// changed comes from any goroutine.
func (t *storage) changed(c content.SiteChange) {
	kind := trackDatabases
	switch c.What {
	case content.SiteBucketMade, content.SiteBucketGone:
		kind = trackBuckets
	case content.SiteCacheList, content.SiteCacheEntries:
		kind = trackCaches
	}
	t.mu.Lock()
	wanted := t.tracked[kind][c.Key]
	t.mu.Unlock()
	if !wanted {
		return
	}
	of := map[string]any{"origin": content.OriginOf(c.Key), "storageKey": c.Key, "bucketId": strconv.Itoa(c.Bucket)}
	switch c.What {
	case content.SiteBucketMade:
		t.made(c.Key, c.Info)
	case content.SiteBucketGone:
		t.s.Event("Storage.storageBucketDeleted", map[string]any{"bucketId": strconv.Itoa(c.Bucket)})
	case content.SiteDatabaseList:
		t.s.Event("Storage.indexedDBListUpdated", of)
	case content.SiteDatabaseStore:
		of["databaseName"], of["objectStoreName"] = c.Database, c.Store
		t.s.Event("Storage.indexedDBContentUpdated", of)
	case content.SiteCacheList:
		t.s.Event("Storage.cacheStorageListUpdated", of)
	case content.SiteCacheEntries:
		of["cacheName"] = c.Cache
		t.s.Event("Storage.cacheStorageContentUpdated", of)
	}
}

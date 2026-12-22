package webref

import (
	"context"
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestFormatBrowserStateSQLRoundTrip(t *testing.T) {
	now := time.Now().UnixMilli()
	state := BrowserState{
		URL:    "https://example.test/app",
		Origin: "https://example.test",
		Cookies: []settings.WebCookie{{
			Domain:    "example.test",
			Path:      "/",
			Name:      "sid",
			Value:     "abc'123",
			Secure:    true,
			HttpOnly:  true,
			ExpiresMS: now + 3600_000,
			CreatedMS: now,
		}},
		LocalStorage: map[string]string{
			"theme": "dark",
			"quote": "it's ok",
		},
		IDBStores: []IDBStoreDump{{
			Origin:    "https://example.test",
			DBName:    "appdb",
			StoreName: "items",
			KeyPath:   "id",
			Version:   2,
		}},
		IDBRecords: []IDBRecordDump{{
			Origin:    "https://example.test",
			DBName:    "appdb",
			StoreName: "items",
			Key:       "k1",
			Value:     `{"id":"k1","ok":true}`,
		}},
		CacheEntries: []HTTPCacheDump{{
			URL:         "https://example.test/app.js",
			ContentType: "application/javascript",
			ETag:        `"v1"`,
			Body:        []byte("console.log('hi');"),
			BodyBytes:   18,
		}},
	}

	sqlText := FormatBrowserStateSQL(state)
	for _, want := range []string{
		"INSERT OR REPLACE INTO web_cookies",
		"INSERT OR REPLACE INTO web_local_storage",
		"INSERT OR REPLACE INTO web_idb_stores",
		"INSERT OR REPLACE INTO web_idb_records",
		"INSERT INTO hash",
	} {
		if !strings.Contains(sqlText, want) {
			t.Fatalf("FormatBrowserStateSQL missing %q:\n%s", want, sqlText)
		}
	}

	// Execute against a real SQLite settings.Store to verify every table & column matches godeep.db.
	ctx := context.Background()
	st := settings.Open(memfs.New("TEST"))
	if _, err := st.Query(ctx, sqlText, true); err != nil {
		t.Fatalf("execute state SQL against real SQLite store: %v", err)
	}

	cookies, err := st.WebCookiesLoad(ctx, now)
	if err != nil || len(cookies) != 1 || cookies[0].Name != "sid" || cookies[0].Value != "abc'123" {
		t.Fatalf("cookies round-trip: %+v, err=%v", cookies, err)
	}
	ls, err := st.WebStorageList(ctx, "https://example.test")
	if err != nil || ls["theme"] != "dark" || ls["quote"] != "it's ok" {
		t.Fatalf("localStorage round-trip: %+v, err=%v", ls, err)
	}
	idbVal, idbOK, err := st.WebIDBGet(ctx, "https://example.test", "appdb", "items", "k1")
	if err != nil || !idbOK || idbVal != `{"id":"k1","ok":true}` {
		t.Fatalf("IDB round-trip: ok=%v val=%q err=%v", idbOK, idbVal, err)
	}
	entry, ok, err := st.Hash().Get(ctx, "https://example.test/app.js")
	if err != nil || !ok || string(entry.Value) != "console.log('hi');" {
		t.Fatalf("hash cache round-trip: ok=%v val=%q err=%v", ok, string(entry.Value), err)
	}
}

func TestRenderSideBySide(t *testing.T) {
	a := image.NewNRGBA(image.Rect(0, 0, 10, 8))
	b := image.NewNRGBA(image.Rect(0, 0, 12, 6))
	a.SetNRGBA(1, 1, color.NRGBA{255, 0, 0, 255})
	b.SetNRGBA(1, 1, color.NRGBA{0, 255, 0, 255})
	out := RenderSideBySide(a, b)
	if out.Bounds().Dx() != 26 || out.Bounds().Dy() != 8 {
		t.Fatalf("sidebyside bounds = %v, want 26x8", out.Bounds())
	}
	if c := out.NRGBAAt(1, 1); c.R != 255 || c.G != 0 {
		t.Fatalf("left pixel = %+v, want red", c)
	}
	if c := out.NRGBAAt(15, 1); c.G != 255 || c.R != 0 {
		t.Fatalf("right pixel = %+v, want green", c)
	}
}

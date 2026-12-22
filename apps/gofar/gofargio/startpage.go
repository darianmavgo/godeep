package gofargio

import (
	"context"
	"strings"

	"godeep/pkg/settings"
	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// HomeURL is GoFar's built-in fast start page.
const HomeURL = "godeep://home"

// isBuiltInURL reports whether target is a built-in godeep:// page.
func isBuiltInURL(target string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(target)), "godeep://")
}

// loadBuiltInPage builds a content.Page for built-in godeep:// URLs without
// hitting the network.
func loadBuiltInPage(ctx context.Context, target string, vw, vh float64, f *fetch.Fetcher, st *settings.Store, fallbackBM []settings.WebBookmark, fallbackHist []settings.WebHistoryEntry) (*content.Page, int, error) {
	pageURL := strings.TrimSpace(target)
	if pageURL == "" {
		pageURL = HomeURL
	}
	norm := strings.ToLower(strings.TrimRight(pageURL, "/"))
	var markup string
	switch norm {
	case BookmarksURL:
		items := fallbackBM
		if st != nil {
			if bms, err := st.WebBookmarks(ctx); err == nil {
				items = bms
			}
		}
		markup = bookmarksPageHTML(items)
	case HistoryURL:
		items := fallbackHist
		if st != nil {
			if hist, err := st.WebHistoryList(ctx, 200); err == nil {
				items = hist
			}
		}
		markup = historyPageHTML(items)
	default:
		markup = startPageHTML()
	}
	page, err := content.LoadHTMLWithOptions(ctx, pageURL, markup, content.Options{
		ViewportWidth:  vw,
		ViewportHeight: vh,
		Fetcher:        f,
		Store:          st,
		WallClock:      true,
		DarkMode:       true,
	})
	if err != nil {
		return nil, 0, err
	}
	page.PrependNetwork(content.NetworkEntry{
		Kind:   "document",
		Method: "GET",
		URL:    pageURL,
		Status: 200,
		Bytes:  len(markup),
	})
	return page, len(markup), nil
}

func startPageHTML() string {
	return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>GoFar — Start Page</title>
<style>
  * { box-sizing: border-box; }
  html, body {
    margin: 0;
    padding: 0;
    background: #181a1f;
    color: #e6e9ef;
    font-family: sans-serif;
  }
  .wrap {
    max-width: 920px;
    margin: 0 auto;
    padding: 40px 28px 56px 28px;
  }
  .hero {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 28px;
    padding-bottom: 20px;
    border-bottom: 1px solid #2b2f3a;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 14px;
  }
  .brand-title {
    margin: 0;
    font-size: 28px;
    font-weight: bold;
    color: #f4f7fb;
  }
  .brand-sub {
    margin: 4px 0 0 0;
    font-size: 13px;
    color: #9aa3b2;
  }
  .badge {
    display: inline-block;
    padding: 5px 10px;
    border-radius: 6px;
    background: #222630;
    border: 1px solid #303644;
    color: #00bcd7;
    font-size: 12px;
  }
  .search-form {
    display: flex;
    gap: 10px;
    margin-bottom: 30px;
  }
  .search-input {
    flex: 1;
    height: 40px;
    padding: 8px 14px;
    border-radius: 8px;
    border: 1px solid #343b4a;
    background: #111318;
    color: #eef1f6;
    font-size: 14px;
  }
  .search-btn {
    height: 40px;
    padding: 0 18px;
    border-radius: 8px;
    border: 1px solid #00a3bc;
    background: #00bcd7;
    color: #0d1117;
    font-size: 13px;
    font-weight: bold;
  }
  .section-title {
    margin: 0 0 14px 0;
    font-size: 12px;
    font-weight: bold;
    color: #8b95a7;
    letter-spacing: 1px;
  }
  .cards {
    display: flex;
    gap: 14px;
    margin-bottom: 14px;
  }
  .cards-last {
    margin-bottom: 24px;
  }
  .card {
    flex: 1;
    display: block;
    padding: 16px;
    border-radius: 10px;
    background: #20232b;
    border: 1px solid #2e3442;
    text-decoration: none;
    color: #eef1f6;
  }
  .card-head {
    display: flex;
    align-items: center;
    gap: 10px;
    margin-bottom: 8px;
  }
  .card-name {
    font-size: 15px;
    font-weight: bold;
    color: #ffffff;
  }
  .card-url {
    font-size: 11px;
    color: #00bcd7;
    margin-bottom: 5px;
  }
  .card-desc {
    font-size: 12px;
    color: #9aa3b2;
    line-height: 1.4;
  }
  .local-card {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 12px 16px;
    border-radius: 10px;
    background: #20232b;
    border: 1px solid #2e3442;
    text-decoration: none;
    color: #eef1f6;
    margin-bottom: 24px;
  }
  .local-meta {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .local-tag {
    font-size: 11px;
    color: #00bcd7;
    padding: 3px 8px;
    border-radius: 5px;
    background: #161920;
    border: 1px solid #2e3442;
  }
  .keys {
    padding: 16px 18px;
    border-radius: 10px;
    background: #1d2027;
    border: 1px solid #2a2f3b;
  }
  .keys-grid {
    display: flex;
    flex-wrap: wrap;
    gap: 14px;
    margin-top: 10px;
    font-size: 12px;
    color: #aeb7c6;
  }
  .kbd {
    display: inline-block;
    padding: 2px 6px;
    border-radius: 4px;
    background: #2a2f3c;
    color: #f0f4fa;
    border: 1px solid #3c4354;
    font-size: 11px;
  }
</style>
</head>
<body>
  <div class="wrap">
    <div class="hero">
      <div class="brand">
        <svg width="36" height="36" viewBox="0 0 36 36">
          <rect x="2" y="2" width="32" height="32" rx="8" fill="#00bcd7"/>
          <circle cx="18" cy="18" r="9" fill="#181a1f"/>
          <circle cx="18" cy="18" r="4" fill="#00bcd7"/>
        </svg>
        <div>
          <h1 class="brand-title">GoFar</h1>
          <p class="brand-sub">GoDeep Pure-Go Browser · Blink DOM/CSS + QuickJS ES2023</p>
        </div>
      </div>
      <span class="badge">godeep://home</span>
    </div>

    <div class="cards" style="margin-bottom: 18px;">
      <a class="local-card" id="link-bookmarks" href="godeep://bookmarks" style="flex: 1; margin-bottom: 0;">
        <div class="local-meta">
          <span class="card-name">★ Bookmarks</span>
          <span class="card-desc"> · Saved pages (Cmd+D)</span>
        </div>
        <span class="local-tag">godeep://bookmarks</span>
      </a>
      <a class="local-card" id="link-history" href="godeep://history" style="flex: 1; margin-bottom: 0;">
        <div class="local-meta">
          <span class="card-name">History</span>
          <span class="card-desc"> · Recently visited (Cmd+Y)</span>
        </div>
        <span class="local-tag">godeep://history</span>
      </a>
    </div>

    <form class="search-form" action="https://duckduckgo.com/" method="GET">
      <input class="search-input" type="text" name="q" placeholder="Search the web or press Cmd+L for URL / Banquet query...">
      <button class="search-btn" type="submit">Search</button>
    </form>

    <h2 class="section-title">QUICK LAUNCH</h2>
    <div class="cards">
      <a class="card" id="link-youtube" href="https://www.youtube.com">
        <div class="card-head">
          <svg width="26" height="26" viewBox="0 0 26 26">
            <rect x="1" y="4" width="24" height="18" rx="5" fill="#ff0033"/>
            <polygon points="10,9 10,17 18,13" fill="#ffffff"/>
          </svg>
          <span class="card-name">YouTube</span>
        </div>
        <div class="card-url">youtube.com</div>
        <div class="card-desc">Watch videos &amp; channels with hardware AVD playback.</div>
      </a>

      <a class="card" id="link-github" href="https://github.com">
        <div class="card-head">
          <svg width="26" height="26" viewBox="0 0 26 26">
            <circle cx="13" cy="13" r="11" fill="#f0f6fc"/>
            <circle cx="13" cy="12" r="5" fill="#181a1f"/>
            <rect x="9" y="16" width="8" height="6" rx="2" fill="#181a1f"/>
          </svg>
          <span class="card-name">GitHub</span>
        </div>
        <div class="card-url">github.com</div>
        <div class="card-desc">Repositories, pull requests, issues, and code review.</div>
      </a>

      <a class="card" id="link-hn" href="https://news.ycombinator.com">
        <div class="card-head">
          <svg width="26" height="26" viewBox="0 0 26 26">
            <rect x="2" y="2" width="22" height="22" rx="5" fill="#ff6600"/>
            <polygon points="8,7 11,7 13,12 15,7 18,7 14,14 14,19 12,19 12,14" fill="#ffffff"/>
          </svg>
          <span class="card-name">Hacker News</span>
        </div>
        <div class="card-url">news.ycombinator.com</div>
        <div class="card-desc">Engineering news, Show HN, and deep discussions.</div>
      </a>
    </div>

    <div class="cards cards-last">
      <a class="card" id="link-wikipedia" href="https://en.wikipedia.org">
        <div class="card-head">
          <svg width="26" height="26" viewBox="0 0 26 26">
            <circle cx="13" cy="13" r="11" fill="#e6e9ef"/>
            <polygon points="6,8 9,8 11,16 13,10 15,16 17,8 20,8 16,19 14,19 13,14 12,19 10,19" fill="#181a1f"/>
          </svg>
          <span class="card-name">Wikipedia</span>
        </div>
        <div class="card-url">en.wikipedia.org</div>
        <div class="card-desc">Fast reference articles and the free encyclopedia.</div>
      </a>

      <a class="card" id="link-google" href="https://www.google.com">
        <div class="card-head">
          <svg width="26" height="26" viewBox="0 0 26 26">
            <circle cx="13" cy="13" r="11" fill="#4285f4"/>
            <circle cx="13" cy="13" r="6" fill="#181a1f"/>
            <rect x="13" y="11" width="9" height="4" rx="1" fill="#4285f4"/>
          </svg>
          <span class="card-name">Google</span>
        </div>
        <div class="card-url">google.com</div>
        <div class="card-desc">Web search, maps, images, and quick answers.</div>
      </a>

      <a class="card" id="link-godocs" href="https://pkg.go.dev">
        <div class="card-head">
          <svg width="26" height="26" viewBox="0 0 26 26">
            <rect x="2" y="2" width="22" height="22" rx="5" fill="#00add8"/>
            <circle cx="10" cy="13" r="4" fill="#181a1f"/>
            <circle cx="17" cy="13" r="4" fill="#181a1f"/>
            <circle cx="10" cy="13" r="1.5" fill="#ffffff"/>
            <circle cx="17" cy="13" r="1.5" fill="#ffffff"/>
          </svg>
          <span class="card-name">Go Docs</span>
        </div>
        <div class="card-url">pkg.go.dev</div>
        <div class="card-desc">Go standard library, packages, and API documentation.</div>
      </a>
    </div>

    <a class="local-card" id="link-banquet" href="godeep.db">
      <div class="local-meta">
        <svg width="24" height="24" viewBox="0 0 26 26">
          <rect x="2" y="3" width="22" height="20" rx="4" fill="#00bcd7"/>
          <rect x="5" y="7" width="16" height="3" fill="#181a1f"/>
          <rect x="5" y="12" width="16" height="3" fill="#181a1f"/>
          <rect x="5" y="17" width="16" height="3" fill="#181a1f"/>
        </svg>
        <div>
          <span class="card-name">Banquet SQLite</span>
          <span class="card-desc"> · Inspect godeep.db tables, queries, and system state</span>
        </div>
      </div>
      <span class="local-tag">godeep.db</span>
    </a>

    <div class="keys">
      <div class="section-title">SHORTCUTS</div>
      <div class="keys-grid">
        <span><span class="kbd">Cmd+L</span> Address / Search</span>
        <span><span class="kbd">Cmd+T</span> New Tab</span>
        <span><span class="kbd">Cmd+W</span> Close Tab</span>
        <span><span class="kbd">Cmd+R</span> Reload</span>
        <span><span class="kbd">Cmd+[</span> / <span class="kbd">Cmd+]</span> Back / Forward</span>
        <span><span class="kbd">Cmd+=</span> / <span class="kbd">-</span> / <span class="kbd">0</span> Zoom</span>
        <span><span class="kbd">Space</span> / <span class="kbd">Cmd+↑↓</span> Scroll</span>
        <span><span class="kbd">Cmd+D</span> Bookmark</span>
        <span><span class="kbd">Cmd+Y</span> History</span>
        <span><span class="kbd">F12</span> / <span class="kbd">Cmd+Shift+I</span> DevTools</span>
        <span><span class="kbd">Cmd+\</span> Navigator</span>
      </div>
    </div>
  </div>
</body>
</html>`
}

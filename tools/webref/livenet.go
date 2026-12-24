package webref

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// LiveNetEntry is a normalized network request/response record captured from
// either Win11 Chromium (CDP Network.*) or live GoDeep Gomium (webterm --json).
type LiveNetEntry struct {
	URL        string `json:"url"`
	Method     string `json:"method"`
	Kind       string `json:"kind"` // document, stylesheet, script, image, fetch, font, media, other
	Status     int    `json:"status"`
	Protocol   string `json:"protocol,omitempty"` // h3, h2, http/1.1
	MimeType   string `json:"mime_type,omitempty"`
	Bytes      int    `json:"bytes"`
	DurationMS int64  `json:"duration_ms"`
	FromCache  bool   `json:"from_cache,omitempty"`
	Origin     string `json:"origin,omitempty"`
	Referer    string `json:"referer,omitempty"`
	Error      string `json:"error,omitempty"`
}

// LiveNetSummary aggregates request/byte/error/protocol totals for one browser.
type LiveNetSummary struct {
	Requests    int            `json:"requests"`
	TotalBytes  int64          `json:"total_bytes"`
	TotalMS     int64          `json:"total_ms"`
	Errors      int            `json:"errors"`
	CacheHits   int            `json:"cache_hits"`
	ByKind      map[string]int `json:"by_kind"`
	ByProtocol  map[string]int `json:"by_protocol,omitempty"`
	ByStatusCls map[string]int `json:"by_status_class"`
}

// LiveNetMatchDiff records a divergence on a URL fetched by both Chromium and Gomium.
type LiveNetMatchDiff struct {
	URL            string   `json:"url"`
	Kind           string   `json:"kind"`
	ChromeStatus   int      `json:"chrome_status"`
	GoDeepStatus   int      `json:"godeep_status"`
	ChromeBytes    int      `json:"chrome_bytes"`
	GoDeepBytes    int      `json:"godeep_bytes"`
	ChromeMS       int64    `json:"chrome_ms"`
	GoDeepMS       int64    `json:"godeep_ms"`
	ChromeProtocol string   `json:"chrome_protocol,omitempty"`
	ChromeReferer  string   `json:"chrome_referer,omitempty"`
	GoDeepReferer  string   `json:"godeep_referer,omitempty"`
	ChromeOrigin   string   `json:"chrome_origin,omitempty"`
	GoDeepOrigin   string   `json:"godeep_origin,omitempty"`
	Issues         []string `json:"issues"`
}

// LiveNetDiffReport is the structured differential network I/O comparison
// between Win11 Chromium and live GoDeep Gomium.
type LiveNetDiffReport struct {
	Chrome          LiveNetSummary     `json:"chrome"`
	GoDeep          LiveNetSummary     `json:"godeep"`
	MatchedCount    int                `json:"matched_count"`
	MissingInGoDeep []LiveNetEntry     `json:"missing_in_godeep,omitempty"`
	ExtraInGoDeep   []LiveNetEntry     `json:"extra_in_godeep,omitempty"`
	MissingByKind   map[string]int     `json:"missing_by_kind,omitempty"`
	MatchedDiffs    []LiveNetMatchDiff `json:"matched_diffs,omitempty"`
	GoDeepErrors    []LiveNetEntry     `json:"godeep_errors,omitempty"`
	SlowestInGoDeep []LiveNetEntry     `json:"slowest_in_godeep,omitempty"`
}

// NormalizeNetKind maps CDP resourceType or Gomium NetworkEntry.Kind into a
// canonical kind bucket.
func NormalizeNetKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "document":
		return "document"
	case "stylesheet", "css":
		return "stylesheet"
	case "script":
		return "script"
	case "image", "img":
		return "image"
	case "xhr", "fetch", "eventsource", "websocket":
		return "fetch"
	case "font":
		return "font"
	case "media", "video", "audio":
		return "media"
	case "iframe", "subdocument":
		return "iframe"
	default:
		return "other"
	}
}

func summarizeLiveNet(entries []LiveNetEntry) LiveNetSummary {
	s := LiveNetSummary{
		Requests:    len(entries),
		ByKind:      make(map[string]int),
		ByProtocol:  make(map[string]int),
		ByStatusCls: make(map[string]int),
	}
	for _, e := range entries {
		s.TotalBytes += int64(e.Bytes)
		s.TotalMS += e.DurationMS
		if e.FromCache {
			s.CacheHits++
		}
		k := NormalizeNetKind(e.Kind)
		s.ByKind[k]++
		if e.Protocol != "" {
			s.ByProtocol[strings.ToLower(e.Protocol)]++
		}
		if e.Error != "" || e.Status >= 400 || e.Status == 0 {
			s.Errors++
		}
		switch {
		case e.Status >= 200 && e.Status < 300:
			s.ByStatusCls["2xx"]++
		case e.Status >= 300 && e.Status < 400:
			s.ByStatusCls["3xx"]++
		case e.Status >= 400 && e.Status < 500:
			s.ByStatusCls["4xx"]++
		case e.Status >= 500:
			s.ByStatusCls["5xx"]++
		default:
			s.ByStatusCls["err"]++
		}
	}
	return s
}

func netMatchKey(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return rawURL
	}
	u.Fragment = ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

// DiffLiveNetwork compares Win11 Chromium and live GoDeep Gomium network I/O
// waterfalls, identifying missing subresources, status/header/size/latency
// divergences, and Gomium errors.
func DiffLiveNetwork(chrome, godeep []LiveNetEntry) LiveNetDiffReport {
	rep := LiveNetDiffReport{
		Chrome:        summarizeLiveNet(chrome),
		GoDeep:        summarizeLiveNet(godeep),
		MissingByKind: make(map[string]int),
	}

	cMap := make(map[string]LiveNetEntry, len(chrome))
	cOrder := make([]string, 0, len(chrome))
	for _, e := range chrome {
		if !strings.HasPrefix(e.URL, "http://") && !strings.HasPrefix(e.URL, "https://") {
			continue
		}
		e.Kind = NormalizeNetKind(e.Kind)
		k := netMatchKey(e.URL)
		if _, exists := cMap[k]; !exists {
			cOrder = append(cOrder, k)
		}
		cMap[k] = e
	}

	gMap := make(map[string]LiveNetEntry, len(godeep))
	gOrder := make([]string, 0, len(godeep))
	for _, e := range godeep {
		if !strings.HasPrefix(e.URL, "http://") && !strings.HasPrefix(e.URL, "https://") {
			continue
		}
		e.Kind = NormalizeNetKind(e.Kind)
		if e.Error != "" || e.Status >= 400 || e.Status == 0 {
			rep.GoDeepErrors = append(rep.GoDeepErrors, e)
		}
		k := netMatchKey(e.URL)
		if _, exists := gMap[k]; !exists {
			gOrder = append(gOrder, k)
		}
		gMap[k] = e
	}

	for _, k := range cOrder {
		ce := cMap[k]
		ge, ok := gMap[k]
		if !ok {
			rep.MissingInGoDeep = append(rep.MissingInGoDeep, ce)
			rep.MissingByKind[ce.Kind]++
			continue
		}
		rep.MatchedCount++
		var issues []string
		if ce.Status != ge.Status {
			issues = append(issues, fmt.Sprintf("status chrome=%d godeep=%d", ce.Status, ge.Status))
		}
		if ce.Referer != "" && ge.Referer != ce.Referer {
			issues = append(issues, fmt.Sprintf("referer chrome=%q godeep=%q", ce.Referer, ge.Referer))
		}
		if ce.Origin != "" && ge.Origin != ce.Origin {
			issues = append(issues, fmt.Sprintf("origin chrome=%q godeep=%q", ce.Origin, ge.Origin))
		}
		if ce.Bytes > 512 && ge.Bytes == 0 && !ge.FromCache {
			issues = append(issues, fmt.Sprintf("empty body in godeep (chrome=%d B)", ce.Bytes))
		}
		if ge.DurationMS > 500 && ce.DurationMS > 0 && ge.DurationMS > ce.DurationMS*3 {
			issues = append(issues, fmt.Sprintf("slow in godeep (%dms vs chrome %dms)", ge.DurationMS, ce.DurationMS))
		}
		if len(issues) > 0 {
			rep.MatchedDiffs = append(rep.MatchedDiffs, LiveNetMatchDiff{
				URL:            ce.URL,
				Kind:           ce.Kind,
				ChromeStatus:   ce.Status,
				GoDeepStatus:   ge.Status,
				ChromeBytes:    ce.Bytes,
				GoDeepBytes:    ge.Bytes,
				ChromeMS:       ce.DurationMS,
				GoDeepMS:       ge.DurationMS,
				ChromeProtocol: ce.Protocol,
				ChromeReferer:  ce.Referer,
				GoDeepReferer:  ge.Referer,
				ChromeOrigin:   ce.Origin,
				GoDeepOrigin:   ge.Origin,
				Issues:         issues,
			})
		}
	}

	for _, k := range gOrder {
		if _, ok := cMap[k]; !ok {
			rep.ExtraInGoDeep = append(rep.ExtraInGoDeep, gMap[k])
		}
	}

	// Record top 5 slowest GoDeep requests for quick latency triage.
	slow := append([]LiveNetEntry(nil), godeep...)
	sort.Slice(slow, func(i, j int) bool { return slow[i].DurationMS > slow[j].DurationMS })
	if len(slow) > 5 {
		slow = slow[:5]
	}
	rep.SlowestInGoDeep = slow

	return rep
}

// FormatLiveNetMarkdown formats a human-readable Markdown network I/O diff report.
func FormatLiveNetMarkdown(targetURL, targetAddr string, rep LiveNetDiffReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Live Network I/O Diff: %s\n\n", targetURL)
	fmt.Fprintf(&b, "Target: `%s`\n\n", targetAddr)
	fmt.Fprintf(&b, "| Metric | Win11 Chromium | GoDeep Gomium |\n|---|---:|---:|\n")
	fmt.Fprintf(&b, "| Requests | %d | %d |\n", rep.Chrome.Requests, rep.GoDeep.Requests)
	fmt.Fprintf(&b, "| Total Bytes | %d | %d |\n", rep.Chrome.TotalBytes, rep.GoDeep.TotalBytes)
	fmt.Fprintf(&b, "| Errors (4xx/5xx/err) | %d | %d |\n", rep.Chrome.Errors, rep.GoDeep.Errors)
	fmt.Fprintf(&b, "| Cache Hits | %d | %d |\n", rep.Chrome.CacheHits, rep.GoDeep.CacheHits)
	fmt.Fprintf(&b, "| Matched URLs | %d | %d |\n\n", rep.MatchedCount, rep.MatchedCount)

	if len(rep.MissingByKind) > 0 {
		b.WriteString("## Missing in Gomium (by resource kind)\n")
		kinds := make([]string, 0, len(rep.MissingByKind))
		for k := range rep.MissingByKind {
			kinds = append(kinds, k)
		}
		sort.Strings(kinds)
		for _, k := range kinds {
			fmt.Fprintf(&b, "- **%s**: %d\n", k, rep.MissingByKind[k])
		}
		b.WriteByte('\n')
	}

	if len(rep.MatchedDiffs) > 0 {
		b.WriteString("## Matched URL Divergences\n")
		for _, d := range rep.MatchedDiffs {
			fmt.Fprintf(&b, "- `[%s]` %s — %s\n", d.Kind, d.URL, strings.Join(d.Issues, "; "))
		}
		b.WriteByte('\n')
	}

	if len(rep.GoDeepErrors) > 0 {
		b.WriteString("## Gomium Network Errors\n")
		for _, e := range rep.GoDeepErrors {
			fmt.Fprintf(&b, "- `[%s]` %s (status=%d err=%q)\n", e.Kind, e.URL, e.Status, e.Error)
		}
		b.WriteByte('\n')
	}

	if len(rep.MissingInGoDeep) > 0 {
		b.WriteString("## Sample Missing Requests (Chromium fetched, Gomium did not)\n")
		limit := min(len(rep.MissingInGoDeep), 25)
		for _, e := range rep.MissingInGoDeep[:limit] {
			fmt.Fprintf(&b, "- `[%s]` %s (status=%d bytes=%d proto=%s)\n", e.Kind, e.URL, e.Status, e.Bytes, e.Protocol)
		}
		b.WriteByte('\n')
	}

	if len(rep.SlowestInGoDeep) > 0 {
		b.WriteString("## Slowest Requests in Gomium\n")
		for _, e := range rep.SlowestInGoDeep {
			fmt.Fprintf(&b, "- `%dms` `[%s]` %s (status=%d bytes=%d)\n", e.DurationMS, e.Kind, e.URL, e.Status, e.Bytes)
		}
	}
	return b.String()
}

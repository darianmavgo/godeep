package main

import (
	"cmp"
	"context"
	"crypto/x509"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/apps/gomium"
	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/mode"
)

// effect is what a changed value of a setting does: a fact of measure whose
// name has in contains want. Where in is "", another test looks at it, which
// want names.
type effect struct{ value, in, want string }

const (
	inJS  = "https script "
	inReq = "https request GET "
)

var effects = map[string]effect{
	"compared_with.source": {"", "", "tools/webref: FindFor"},
	"compared_with.binary": {"", "", "tools/webref: FindFor"},

	"browser_identity.version":               {"163.4.5.6", inJS + "navigator.userAgentData.high", "163.4.5.6"},
	"browser_identity.brand":                 {"Row Brand", inJS + "navigator.userAgentData", "Row Brand"},
	"browser_identity.user_agent":            {"Mozilla/5.0 ({os}) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/{major}.0.0.0 Safari/537.36 Row", inJS + "navigator.userAgent", "Chrome/163.0.0.0 Safari/537.36 Row"},
	"browser_identity.os":                    {"Row OS", inJS + "navigator.userAgent", "Row OS"},
	"navigator.platform":                     {"RowPlatform", inJS + "navigator.platform", "RowPlatform"},
	"navigator.device_memory":                {"4", inJS + "navigator.deviceMemory", "4"},
	"navigator.global_privacy_control":       {"false", inJS + "navigator.globalPrivacyControl", "undefined"},
	"client_hints.platform":                  {"RowOS", inJS + "navigator.userAgentData", "RowOS"},
	"client_hints.platform_version":          {"9.8.7", inJS + "navigator.userAgentData.high", "9.8.7"},
	"client_hints.arch":                      {"rowarch", inJS + "navigator.userAgentData.high", "rowarch"},
	"client_hints.bitness":                   {"128", inJS + "navigator.userAgentData.high", "128"},
	"request.accept_language":                {"xx-YY,xx;q=0.9", inReq + "/index.html accept-language", "xx-YY"},
	"request.accept_encoding":                {"gzip, row", inReq + "/index.html accept-encoding", "row"},
	"request.accept.document":                {"text/html,row/document", inReq + "/index.html accept", "row/document"},
	"request.accept.image":                   {"image/row", inReq + "/image.png accept", "image/row"},
	"request.accept.prefetch":                {"text/row", inReq + "/ahead.html accept", "text/row"},
	"request.accept.prefetch_cors":           {"cors/row", inReq + "/ahead-cors.js accept", "cors/row"},
	"request.accept.speculation":             {"rule/row", inReq + "/rule.html accept", "rule/row"},
	"request.priority.rules_file":            {"u=4, x-rules", inReq + "/rules.json priority", "x-rules"},
	"request.priority.speculation_immediate": {"u=4, x-rule", inReq + "/rule.html priority", "x-rule"},
	"speculation.rules":                      {"", "", "pkg/web/content: TestSpeculation"},
	"request.priority.prefetch":              {"u=4, x-prefetch", inReq + "/ahead.html priority", "x-prefetch"},
	"request.priority.document":              {"u=0, x-document", inReq + "/index.html priority", "x-document"},
	"request.priority.iframe":                {"u=0, x-iframe", inReq + "/frame.html priority", "x-iframe"},
	"request.priority.style":                 {"u=0, x-style", inReq + "/style.css priority", "x-style"},
	"request.priority.font":                  {"u=0, x-font", inReq + "/font.woff2 priority", "x-font"},
	"request.priority.script":                {"u=0, x-script", inReq + "/script.js priority", "x-script"},
	"request.priority.image":                 {"x-image", inReq + "/more/low.png priority", "x-image"},
	"request.priority.media":                 {"x-media", inReq + "/more/a.webm priority", "x-media"},
	"request.priority.worker":                {"u=4, x-worker", inReq + "/worker.js priority", "x-worker"},
	"request.priority.fetch":                 {"u=1, x-fetch", inReq + "/api/cached priority", "x-fetch"},
	"request.priority.script_late":           {"x-late", inReq + "/more/late.js priority", "x-late"},
	"request.priority.script_deferred":       {"x-deferred", inReq + "/deferred.js priority", "x-deferred"},
	"request.priority.style_late":            {"x-style-late", inReq + "/more/late.css priority", "x-style-late"},
	"request.priority.style_low":             {"x-style-low", inReq + "/more/low.css priority", "x-style-low"},
	"request.priority.style_unused":          {"x-style-unused", inReq + "/more/unused.css priority", "x-style-unused"},
	"request.priority.font_preload":          {"x-preload", inReq + "/more/a.woff2 priority", "x-preload"},
	"request.priority.image_early":           {"x-early", inReq + "/more/1.png priority", "x-early"},
	"request.priority.image_seen":            {"x-seen", inReq + "/more/high.png priority", "x-seen"},
	"request.priority.low":                   {"x-low", inReq + "/more/unimportant priority", "x-low"},
	"request.priority.beacon":                {"x-beacon", "https request POST /api/beacon priority", "x-beacon"},
	"request.priority.preflight":             {"x-preflight", "https request OPTIONS /api/cors?preflight priority", "x-preflight"},
	"request.search_capabilities":            {"", "", "pkg/web/fetch: TestRowsOfTheNetwork"},
	"request.max_redirects":                  {"2", inJS + "more.hops", "throws"},

	"connection.sender":        {"go", inReq + "/index.html (order)", ":authority :method :path :scheme"},
	"connection.per_host":      {"", "", "pkg/web/fetch: TestRowsOfTheNetwork"},
	"connection.idle_seconds":  {"", "", "pkg/web/fetch: TestRowsOfTheNetwork"},
	"dns.cache_seconds":        {"", "", "pkg/web/fetch: TestRowsOfTheNetwork"},
	"http3.allowed":            {"", "", "pkg/web/fetch: TestHTTP3GoesOverDial"},
	"http3.stream_window":      {"", "", "pkg/web/fetch: TestQUICConfig"},
	"http3.connection_window":  {"", "", "pkg/web/fetch: TestQUICConfig"},
	"http3.server_streams":     {"", "", "pkg/web/fetch: TestQUICConfig"},
	"http3.idle_seconds":       {"", "", "pkg/web/fetch: TestQUICConfig"},
	"http3.max_header_list":    {"", "", "pkg/web/fetch: TestHTTP3GoesOverDial"},
	"http3.early_data":         {"", "", "pkg/web/fetch: TestHTTP3Early"},
	"http3.table_bytes":        {"", "", "pkg/web/fetch: TestHTTP3Style"},
	"http3.table_streams":      {"", "", "pkg/web/fetch: TestHTTP3Style"},
	"http3.reserved":           {"", "", "pkg/web/fetch: TestHTTP3Style"},
	"http3.priority_frames":    {"", "", "pkg/web/fetch: TestHTTP3Style"},
	"http3.hello_extensions":   {"", "", "pkg/web/wire: TestQUICHello"},
	"http3.broken_seconds":     {"", "", "pkg/web/fetch: TestRowsOfTheNetwork"},
	"http2.settings":           {"HEADER_TABLE_SIZE=65536 ENABLE_PUSH=0 INITIAL_WINDOW_SIZE=7654321 MAX_HEADER_LIST_SIZE=262144", "http2 start", "7654321"},
	"http2.connection_window":  {"8765432", "http2 start", "8765432"},
	"http2.pseudo_headers":     {":method :path :authority :scheme", inReq + "/index.html (order)", ":method :path :authority :scheme"},
	"tls.hello":                {"Go", "tls extensions", "supported_versions"},
	"tls.ciphers":              {"", "", "pkg/web/wire: TestRowsOfTheHello"},
	"tls.groups":               {"", "", "pkg/web/wire: TestRowsOfTheHello"},
	"tls.key_shares":           {"", "", "pkg/web/wire: TestRowsOfTheHello"},
	"tls.signature_algorithms": {"", "", "pkg/web/wire: TestRowsOfTheHello"},
	"tls.extensions":           {"", "", "pkg/web/wire: TestRowsOfTheHello"},
	"tls.resumption":           {"", "", "pkg/web/wire: TestSessions"},
	"tls.trust_anchors":        {"", "", "pkg/web/wire: TestRowsOfTheHello"},

	"cookies.per_domain":                      {"60", inJS + "document.cookie_per_domain", ""},
	"cookies.purged_per_domain":               {"25", inJS + "document.cookie_per_domain", ""},
	"cookies.total":                           {"", "", "pkg/web/cookies: TestRowsOfCookies"},
	"cookies.purged_total":                    {"", "", "pkg/web/cookies: TestRowsOfCookies"},
	"cookies.longest_days":                    {"", "", "pkg/web/cookies: TestRowsOfCookies"},
	"preference.profile.cookie_controls_mode": {"", "", "pkg/web/cookies: TestThirdPartyCookies"},
	"cookies.lax_post_seconds":                {"", "", "pkg/web/cookies: TestRowsOfCookies"},

	"cache.kept":                          {"false", inReq + "/api/cached #2 accept", "*/*"},
	"cache.megabytes":                     {"", "", "apps/gomium: TestRowOfCache"},
	"history.days":                        {"", "", "apps/gomium/gomiumgio: TestHistoryExpires"},
	"search.engine":                       {"", "", "apps/gomium/gomiumgio: TestRowsOfTheNewTab"},
	"newtab.shortcuts":                    {"", "", "apps/gomium/gomiumgio: TestRowsOfTheNewTab"},
	"newtab.most_visited":                 {"", "", "apps/gomium/gomiumgio: TestRowsOfTheNewTab"},
	"zoom.steps":                          {"", "", "apps/gomium/gomiumgio: TestOwnSettingsFromTable"},
	"suggestions.most":                    {"", "", "apps/gomium/gomiumgio: TestOwnSettingsFromTable"},
	"preference.browser.show_home_button": {"", "", "apps/gomium/gomiumgio: TestSettingsPage"},
	"preference.bookmark_bar.visibility_state":           {"", "", "apps/gomium/gomiumgio: TestBookmarkBar"},
	"preference.browser.show_forward_button":             {"", "", "apps/gomium/gomiumgio: TestSettingsPage"},
	"preference.browser.ctrl_tab_mru":                    {"", "", "apps/gomium/gomiumgio: TestSettingsPage"},
	"preference.browser.clear_data.browsing_history":     {"", "", "apps/gomium/gomiumgio: TestClearData"},
	"preference.browser.clear_data.cookies":              {"", "", "apps/gomium/gomiumgio: TestClearData"},
	"preference.browser.clear_data.cache":                {"", "", "apps/gomium/gomiumgio: TestClearData"},
	"preference.browser.clear_data.download_history":     {"", "", "apps/gomium/gomiumgio: TestClearData"},
	"preference.browser.clear_data.site_settings":        {"", "", "apps/gomium/gomiumgio: TestClearData"},
	"preference.browser.clear_data.time_period":          {"", "", "apps/gomium/gomiumgio: TestClearData"},
	"preference.homepage":                                {"", "", "apps/gomium/gomiumgio: TestSettingsPage"},
	"preference.homepage_is_newtabpage":                  {"", "", "apps/gomium/gomiumgio: TestSettingsPage"},
	"preference.webkit.webprefs.default_font_size":       {"", "", "apps/gomium/gomiumgio: TestSettingsPage"},
	"preference.webkit.webprefs.default_fixed_font_size": {"", "", "apps/gomium/gomiumgio: TestSettingsPage"},
	"preference.session.restore_on_startup":              {"", "", "apps/gomium/gomiumgio: TestStartup"},
	"preference.session.startup_urls":                    {"", "", "apps/gomium/gomiumgio: TestStartup"},
	"site_permission.media-stream-mic":                   {"", "", "apps/gomium/gomiumgio: TestRowsOfPermissions"},
	"site_permission.media-stream-camera":                {"", "", "apps/gomium/gomiumgio: TestRowsOfPermissions"},
	"site_permission.automatic-downloads":                {"", "", "apps/gomium/gomiumgio: TestRowsOfPermissions"},
	"site_permission.javascript":                         {"", "", "apps/gomium/gomiumgio: TestRowsOfPermissions"},
	"site_permission.popups":                             {"", "", "apps/gomium/gomiumgio: TestRowsOfPermissions"},
	"site_permission.clipboard":                          {"", "", "apps/gomium/gomiumgio: TestRowsOfPermissions"},
	"site_permission.local-network":                      {"", "", "apps/gomium/gomiumgio: TestRowsOfPermissions"},
	"site_permission.sound":                              {"", "", "apps/gomium/gomiumgio: TestRowsOfPermissions"},
	"site_permission.loopback-network":                   {"", "", "apps/gomium/gomiumgio: TestRowsOfPermissions"},
	"preference.search.suggest_enabled":                  {"", "", "apps/gomium/gomiumgio: TestSuggestions"},
	"suggestions.delay_ms":                               {"", "", "apps/gomium/gomiumgio: TestSuggestions"},
	"search.warmup":                                      {"", "", "apps/gomium/gomiumgio: TestSuggestions"},
	"preference.credentials_enable_service":              {"", "", "apps/gomium/gomiumgio: TestPasswordsAreSaved"},
	"preference.credentials_enable_autosignin":           {"", "", "apps/gomium/gomiumgio: TestAutomaticSignInOff"},
	"search.ahead":                                       {"", "", "apps/gomium/gomiumgio: TestSearchAhead"},
	"search.ahead_keep_ms":                               {"", "", "apps/gomium/gomiumgio: TestSearchAhead"},
	"search.ahead_most":                                  {"", "", "apps/gomium/gomiumgio: TestSearchAhead"},
	"search.ahead_pause_ms":                              {"", "", "apps/gomium/gomiumgio: TestSearchAhead"},
	"request.priority.search_ahead":                      {"", "", "apps/gomium/gomiumgio: TestSearchAhead"},
	"request.priority.search_pressed":                    {"", "", "apps/gomium/gomiumgio: TestSearchAhead"},
	"preference.net.network_prediction_options":          {"", "", "apps/gomium/gomiumgio: TestSearchAhead"},
	"request.priority.suggest_typed":                     {"", "", "apps/gomium/gomiumgio: TestSuggestions"},
	"request.priority.suggest_ahead":                     {"", "", "apps/gomium/gomiumgio: TestSuggestions"},
	"limits.site_files_megabytes":                        {"", "", "pkg/web/content: TestRowsOfSiteStorage"},
	"limits.cache_storage_megabytes":                     {"", "", "pkg/web/content: TestRowsOfSiteStorage"},
	"limits.frames":                                      {"", "", "pkg/web/content: TestRowsOfLimits"},
	"limits.answer_megabytes":                            {"", "", "pkg/web/content: TestRowsOfLimits"},
	"back_forward.pages":                                 {"", "", "apps/gomium/gomiumgio: TestKeptAtMost"},
	"back_forward.seconds":                               {"", "", "pkg/web/content: TestKeeping"},
	"back_forward.no_store_seconds":                      {"", "", "pkg/web/content: TestKeeping"},
	"limits.socket_message_megabytes":                    {"", "", "pkg/web/content: TestRowOfSocketMessages"},
	"limits.script_memory_megabytes":                     {"", "", "apps/gomium/gomiumgio: TestRowOfScriptMemory"},
	"limits.audio_buffer_megabytes":                      {"", "", "pkg/web/content: TestRowsOfMediaBuffers"},
	"limits.video_buffer_megabytes":                      {"", "", "pkg/web/content: TestRowsOfMediaBuffers"},
	"storage.local_megabytes":                            {"4", inJS + "localStorage.quota", "1 QuotaExceededError"},
	"storage.quota_bytes":                                {"123456789", inJS + "more.quota", "123456789"},
	"window.chrome.runtime":                              {"*://*/*", inJS + "window.chrome", "runtime"},

	"network_quality.effective_type": {"3g", inJS + "navigator.connection", "3g"},
	"network_quality.downlink":       {"7.25", inJS + "more.connection", "7.25"},
	"network_quality.rtt":            {"175", inJS + "more.connection", "175"},

	"graphics.vendor":                {"Row Vendor", inJS + "more.webgl", "Row Vendor"},
	"graphics.renderer":              {"Row Renderer", inJS + "more.webgl", "Row Renderer"},
	"graphics.max_texture":           {"1111", inJS + "more.webgl", "1111"},
	"graphics.max_viewport":          {"2222", inJS + "more.webgl", "2222"},
	"graphics.max_point":             {"333", inJS + "more.webgl", "333"},
	"graphics.max_vertex_uniforms":   {"444", inJS + "more.webgl", "444"},
	"graphics.max_fragment_uniforms": {"555", inJS + "more.webgl", "555"},
	"graphics.max_varyings":          {"66", inJS + "more.webgl", "66"},

	"media.h264": {"true", inJS + "media.canPlayType", `avc1.42E01E\"":"maybe`},
	"media.aac":  {"true", inJS + "media.canPlayType", `mp4a.40.2\"":"probably`},

	"preference.enable_do_not_track":                     {"true", inJS + "navigator.doNotTrack", "1"},
	"preference.universal_optout.enabled":                {"true", inReq + "/index.html sec-gpc", "1"},
	"preference.webkit.webprefs.minimum_font_size":       {"", "", "pkg/web/content: TestPrivacyAndMinFontModePrefs"},
	"preference.webkit.webprefs.encrypted_media_enabled": {"", "", "pkg/web/content: TestEncryptedMediaEnabledPref"},
	"preference.https_only_mode_enabled":                 {"", "", "apps/gomium/gomiumgio: TestHTTPSOnlyMode"},
	"preference.ntp.shortcust_visible":                   {"", "", "apps/gomium/gomiumgio: TestSettingsPage"},

	"site_permission.cookies":                {"", "", "pkg/web/content: TestSitePermissionCookies"},
	"site_permission.images":                 {"", "", "pkg/web/content: TestSitePermissionImages"},
	"site_permission.notifications":          {"", "", "pkg/web/content: TestSitePermissionNotifications"},
	"site_permission.durable-storage":        {"", "", "pkg/web/content: TestSitePermissionDurableStorage"},
	"site_permission.autoplay":               {"", "", "pkg/web/content: TestSitePermissionAutoplay"},
	"site_permission.mixed-script":           {"", "", "pkg/web/content: TestSitePermissionMixedScript"},
	"site_permission.storage-access":         {"", "", "pkg/web/content: TestSitePermissionStorageAccess"},
	"site_permission.window-placement":       {"", "", "pkg/web/content: TestSitePermissionWindowPlacement"},
	"site_permission.local-fonts":            {"", "", "pkg/web/content: TestSitePermissionLocalFonts"},
	"site_permission.idle-detection":         {"", "", "pkg/web/content: TestSitePermissionIdleDetection"},
	"site_permission.auto-picture-in-picture": {"", "", "pkg/web/content: TestSitePermissionAutoPictureInPicture"},
	"site_permission.automatic-fullscreen":   {"", "", "pkg/web/content: TestSitePermissionAutomaticFullscreen"},
	"site_permission.speaker-selection":      {"", "", "pkg/web/content: TestSitePermissionSpeakerSelection"},
	"site_permission.keyboard-lock":          {"", "", "pkg/web/content: TestSitePermissionKeyboardLock"},
	"site_permission.pointer-lock":           {"", "", "pkg/web/content: TestSitePermissionPointerLock"},
}

const moreTags = `<link rel=stylesheet href=/more/low.css fetchpriority=low><link rel=stylesheet href=/more/unused.css media=print>
<link rel=preload as=font href=/more/a.woff2 crossorigin></head>`

const moreBody = `<img src=/more/1.png><img src=/more/low.png fetchpriority=low><img src=/more/high.png fetchpriority=high><script src=/more/late.js></script>
<link rel=stylesheet href=/more/late.css><video src=/more/a.webm preload=auto muted></video><script src=/probe.js>`

const moreJS = `
  await put("more.hops", async () => (await fetch("/more/hop3")).status);
  await fetch("/more/unimportant", { priority: "low" });
  await put("more.quota", async () => (await n.storage.estimate()).quota);
  await put("more.connection", () => [n.connection.downlink, n.connection.rtt]);
  await put("more.webgl", () => { const g = document.createElement("canvas").getContext("webgl"), e = g.getExtension("WEBGL_debug_renderer_info");
    return [e.UNMASKED_VENDOR_WEBGL, e.UNMASKED_RENDERER_WEBGL, g.MAX_TEXTURE_SIZE, g.MAX_VIEWPORT_DIMS, g.ALIASED_POINT_SIZE_RANGE, g.MAX_VERTEX_UNIFORM_VECTORS, g.MAX_FRAGMENT_UNIFORM_VECTORS, g.MAX_VARYING_VECTORS].map((p) => String(g.getParameter(p))); });
  await fetch("/report"`

// TestEveryRow changes every row of browser_settings and looks for what that
// does to the browser that starts from it. A row that is there and says that it
// is used has to be here.
func TestEveryRow(t *testing.T) {
	if testing.Short() {
		t.Skip("some seconds")
	}
	for _, k := range []string{"speculation.most_immediate", "speculation.most_pointed", "speculation.keep_seconds", "speculation.within_ms", "speculation.wait_ms", "speculation.most_kilobytes",
		"speculation.eager_hover_ms", "speculation.moderate_hover_ms", "request.priority.speculation_eager", "request.priority.speculation_moderate", "request.priority.speculation_conservative"} {
		effects[k] = effect{"", "", "pkg/web/content: TestSpeculationRows"}
	}
	for _, k := range mode.Builtin().Keys {
		if strings.HasPrefix(k.Name, "permission_answer.") {
			other := "denied"
			if m, err := mode.Builtin().Mode(mode.Default, "any"); err == nil && m.Get(k.Name) == other {
				other = "prompt"
			}
			effects[k.Name] = effect{other, inJS + "more." + k.Name, other}
		}
		if kind, ok := strings.CutPrefix(k.Name, "request.header_order."); ok {
			effects[k.Name] = effect{"", "", "pkg/web/wire: TestRowsOfOrder " + kind}
		}
		_, here := effects[k.Name]
		if said := k.Used == "used" || k.Used == "partly"; said != here {
			t.Errorf("%s is marked %q; there is a test of its effect: %v", k.Name, k.Used, here)
		}
	}
	for k := range effects {
		if _, ok := mode.Builtin().Key(k); !ok {
			t.Errorf("no setting %s", k)
		}
	}

	cert, err := theCert()
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert.Leaf)
	x509.SetFallbackRoots(pool)
	probe := moreJS
	for k, e := range effects {
		if name, ok := strings.CutPrefix(k, "permission_answer."); ok && e.in != "" {
			probe = fmt.Sprintf("\n  await put(%q, async () => (await n.permissions.query({ name: %q })).state);", "more."+k, name) + probe
		}
	}
	more := func(q *Seen) (Answer, bool) {
		html := Header{"Content-Type", "text/html"}
		switch q.Path {
		case "/index.html":
			return Answer{200, []Header{html, {"Accept-CH", "Device-Memory"}, {"Speculation-Rules", `"/rules.json"`}}, strings.NewReplacer("</head>", moreTags, "<script src=/probe.js>", moreBody, "{other}", otherSite(q)).Replace(index)}, true
		case "/probe.js":
			return Answer{200, []Header{{"Content-Type", "text/javascript"}}, strings.ReplaceAll(strings.Replace(probeJS, `await fetch("/report"`, probe, 1), "{other}", otherSite(q))}, true
		case "/more/hop3", "/more/hop2", "/more/hop1":
			return Answer{302, []Header{{"Location", "/more/hop" + string(q.Path[len(q.Path)-1]-1)}}, ""}, true
		case "/more/1.png", "/more/low.png", "/more/high.png":
			return Answer{200, []Header{{"Content-Type", "image/png"}}, png}, true
		case "/more/hop0", "/more/unimportant":
			return Answer{200, []Header{{"Content-Type", "text/plain"}}, "x"}, true
		}
		if strings.HasPrefix(q.Path, "/more/") {
			kind := "text/javascript"
			if strings.HasSuffix(q.Path, ".css") {
				kind = "text/css"
			}
			return Answer{200, []Header{{"Content-Type", kind}}, ""}, true
		}
		return Answer{}, false
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	run := func(in string, change map[string]string, onDesk bool) map[string]string {
		st := settings.Open(memfs.New("GODEEPDATA"))
		if _, err := st.BrowserModes(ctx); err != nil {
			t.Fatal(err)
		}
		if in == mode.Today {
			if _, err := st.Query(ctx, `UPDATE browser_settings SET value = (SELECT value FROM browser_settings c WHERE c.mode = 'chromium162' AND c.setting = browser_settings.setting AND c.platform IN (browser_settings.platform, 'any')) WHERE mode = 'gomium162' AND area IN ('browser_identity', 'media', 'permission_answer')`, true); err != nil {
				t.Fatal(err)
			}
		}
		for k, v := range change {
			if _, err := st.Query(ctx, fmt.Sprintf(`UPDATE browser_settings SET value = '%s' WHERE mode = 'chromium162' AND setting = '%s'`, v, k), true); err != nil {
				t.Fatal(err)
			}
		}
		at, env := here, gomium.WebTermEnv{Store: st}
		if onDesk {
			at, env = away, deskEnv(st)
		}
		return measure(ctx, true, at, more, func(url string, done <-chan struct{}) { ours(ctx, url, in, env, done) })
	}
	before := run(mode.Default, nil, false)
	// The mode of what Gomium does today is what it does in the default one, but for the name and the formats.
	now := run(mode.Today, nil, false)
	for _, k := range slices.Sorted(maps.Keys(before)) {
		if a, b := before[k], now[k]; a != b && !strings.Contains(k, "(order)") && !byChance(k) { // the order is by chance over HTTP/2, and how many cookies the script has set by then
			t.Errorf("%s: %q, and in %s %q", k, a, mode.Today, b)
		}
	}
	// GoDeep's desktop has a clock and a dialer of its own, and a public site has
	// connections of its own: what is sent is the same there.
	desk := run(mode.Default, nil, true)
	if _, ok := desk[inReq+"/favicon.ico :path"]; !ok { // on a busy PC the page may be left before it asks for its icon
		desk = run(mode.Default, nil, true)
	}
	for _, k := range slices.Sorted(maps.Keys(before)) {
		if a, b := before[k], desk[k]; a != b && !byChance(k) && !strings.HasPrefix(k, inReq+"/icon.png") { // it has the cookies of its moment
			t.Errorf("%s: %q, and on GoDeep's desktop %q", k, a, b)
		}
	}
	// Those that hide what others do go in a round of their own.
	rounds := []map[string]string{{}, {"connection.sender": "go"}, {"cookies.per_domain": "60"}, {"cookies.purged_per_domain": "25"}}
	for k, e := range effects {
		if e.in != "" && !slices.ContainsFunc(rounds[1:], func(r map[string]string) bool { _, ok := r[k]; return ok }) {
			rounds[0][k] = e.value
		}
	}
	for _, round := range rounds {
		after := run(mode.Default, round, false)
		for _, k := range slices.Sorted(maps.Keys(round)) {
			e := effects[k]
			if a, b := before[e.in], after[e.in]; a == b || !strings.Contains(b, e.want) {
				t.Errorf("%s = %q: %s was %q and is %q, want %q in it", k, e.value, e.in, a, b, e.want)
			}
		}
	}
}

// byChance reports whether k is about the cookies of a request that comes before or
// after the script sets some, or the order of its headers, in which each cookie counts.
func byChance(k string) bool {
	path, what, _ := strings.Cut(strings.TrimPrefix(k, inReq), " ")
	return (what == "cookie" || what == "(order):" || what == "(order)") && (path == "/icon.png" || path == "/rules.json" || strings.HasPrefix(path, "/more/") || strings.HasPrefix(path, "/rule-") || path == "/rule.html")
}

// otherSite is where the other site is for who asked q.
func otherSite(q *Seen) string {
	at := cmp.Or(q.get(":authority"), q.get("Host"))
	if strings.HasPrefix(at, away.site) {
		return "https://" + away.other + ":" + port(at)
	}
	return "https://" + here.other + ":" + port(at)
}

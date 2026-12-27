package gomium

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/settings"
)

// What a person chooses at chrome://settings becomes the value in browser_settings,
// in the row of the mode that runs. The row's default_value stays Chromium's.

// choices are the settings a person can change, with what each may be.
var choices = map[string]func(string) bool{
	"preference.bookmark_bar.visibility_state":           oneOf("0", "1", "2"),
	"preference.browser.show_home_button":                onOff,
	"preference.browser.show_forward_button":             onOff,
	"preference.browser.ctrl_tab_mru":                    onOff,
	"preference.credentials_enable_service":              onOff,
	"preference.credentials_enable_autosignin":           onOff,
	"preference.browser.clear_data.browsing_history":     onOff,
	"preference.browser.clear_data.cookies":              onOff,
	"preference.browser.clear_data.cache":                onOff,
	"preference.browser.clear_data.download_history":     onOff,
	"preference.browser.clear_data.site_settings":        onOff,
	"preference.browser.clear_data.time_period":          oneOf("0", "1", "2", "3", "4", "6"),
	"preference.homepage_is_newtabpage":                  onOff,
	"preference.homepage":                                func(s string) bool { return s == "" || isPage(s) },
	"preference.session.restore_on_startup":              oneOf("1", "4", "5"),
	"preference.session.startup_urls":                    func(s string) bool { return !slices.ContainsFunc(strings.Fields(s), notPage) },
	"preference.search.suggest_enabled":                  onOff,
	"preference.profile.cookie_controls_mode":            oneOf("0", "1", "2"),
	"preference.enable_do_not_track":                     onOff,
	"preference.universal_optout.enabled":                onOff,
	"preference.https_only_mode_enabled":                 onOff,
	"preference.webkit.webprefs.encrypted_media_enabled": onOff,
	"preference.ntp.shortcust_visible":                   onOff,
	"preference.webkit.webprefs.default_font_size":       fontSize,
	"preference.webkit.webprefs.minimum_font_size":       minFontSize,
	"site_permission.media-stream-mic":                   oneOf("ask", "block"),
	"site_permission.media-stream-camera":                oneOf("ask", "block"),
	"site_permission.notifications":                      oneOf("ask", "block"),
	"site_permission.automatic-downloads":                oneOf("ask", "block"),
	"site_permission.clipboard":                          oneOf("ask", "block"),
	"site_permission.local-network":                      oneOf("ask", "block"),
	"site_permission.loopback-network":                   oneOf("ask", "block"),
	"site_permission.javascript":                         oneOf("allow", "block"),
	"site_permission.images":                             oneOf("allow", "block"),
	"site_permission.popups":                             oneOf("allow", "block"),
	"site_permission.sound":                              oneOf("allow", "block"),
	"site_permission.mixed-script":                       oneOf("allow", "block"),
	"site_permission.autoplay":                           oneOf("allow", "block"),
	"site_permission.cookies":                            oneOf("allow", "block"),
	"site_permission.automatic-fullscreen":               oneOf("allow", "block"),
	"site_permission.auto-picture-in-picture":            oneOf("ask", "block"),
	"site_permission.durable-storage":                    oneOf("ask", "block"),
	"site_permission.storage-access":                     oneOf("ask", "block"),
	"site_permission.window-placement":                   oneOf("ask", "block"),
	"site_permission.speaker-selection":                  oneOf("ask", "block"),
	"site_permission.local-fonts":                        oneOf("ask", "block"),
	"site_permission.idle-detection":                     oneOf("ask", "block"),
	"site_permission.keyboard-lock":                      oneOf("allow", "block"),
	"site_permission.pointer-lock":                       oneOf("allow", "block"),
	"preference.webkit.webprefs.default_fixed_font_size": fontSize,
}

func onOff(s string) bool { return s == "true" || s == "false" }

func oneOf(all ...string) func(string) bool {
	return func(s string) bool { return slices.Contains(all, s) }
}

func fontSize(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n >= 6 && n <= 72 // WebKitPrefs' own bounds of the slider and more
}

func minFontSize(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n >= 0 && n <= 24 // Chromium's minimum font size slider (0..24)
}

func isPage(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "chrome") && u.Host != "" && !strings.ContainsAny(s, " \t\n")
}

func notPage(s string) bool { return !isPage(s) }

// Choose keeps the person's value of a setting in the mode called name.
func Choose(ctx context.Context, st *settings.Store, name, key, value string) error {
	if ok := choices[key]; ok == nil || !ok(value) {
		return fmt.Errorf("%s can't be %q", key, value)
	}
	if st == nil {
		return nil
	}
	return st.SetBrowserSetting(ctx, name, key, value)
}

package devtools

import (
	"context"
	"log"
	"strings"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/mode"
)

// experiments are those in the settings of the developer tools: Chromium's name of the
// flag, its part of the host's configuration, and whether Chromium 162 has it on.
var experiments = []struct {
	name, config string
	on           bool
}{
	{"devtools-protocol-monitor", "devToolsProtocolMonitor", false},
	{"devtools-instrumentation-breakpoints", "devToolsInstrumentationBreakpoints", false},
	{"devtools-enable-durable-messages", "devToolsEnableDurableMessages", true},
	{"devtools-plus-button", "devToolsPlusButton", false},
	{"devtools-source-map-scopes-in-sources-panel", "devToolsSourceMapScopesInSourcesPanel", true},
}

// flagJXL is that of JPEG XL. The browser reads it only when it starts, and the tools show
// what it has read.
const flagJXL = "enable-jxl-image-format"

func keptFlags(st *settings.Store) settings.Table[string] {
	return settings.ForPackage[string](st, "godeep/pkg/web/devtools/flags")
}

// Flagged is m for a browser that starts: with what the person has switched off. Without JPEG
// XL no request asks for it, and so pages don't show it (content.Page).
func Flagged(ctx context.Context, st *settings.Store, m *mode.Mode) *mode.Mode {
	if st == nil {
		return m
	}
	v, _, err := keptFlags(st).Get(ctx, flagJXL)
	if err != nil {
		log.Printf("devtools: flags: %v", err)
	}
	if v != "2" {
		return m
	}
	for key, value := range m.Under("request.accept.") {
		if without := strings.Replace(value, "image/jxl,", "", 1); without != value {
			m = m.With("request.accept."+key, without)
		}
	}
	return m
}

func showsJXL(m *mode.Mode) bool { return strings.Contains(m.Get("request.accept.image"), "image/jxl") }

// setFlag keeps that the person switched a flag on or off, as "1" or "2" (Chromium's words
// for it). The tools have it when they load again.
func (f *Frontend) setFlag(name string, on bool) {
	known := name == flagJXL
	for _, g := range experiments {
		known = known || g.name == name
	}
	if !known || f.store == nil {
		return
	}
	v := "2"
	if on {
		v = "1"
	}
	if err := keptFlags(f.store).Put(context.Background(), name, v); err != nil {
		log.Printf("devtools: the flag %s: %v", name, err)
	}
}

// putFlags adds the state of the flags to the host's configuration.
func (f *Frontend) putFlags(config map[string]any) {
	var kept map[string]string
	if f.store != nil {
		var err error
		if kept, err = keptFlags(f.store).Map(context.Background()); err != nil {
			log.Printf("devtools: flags: %v", err)
		}
	}
	for _, g := range experiments {
		on := g.on
		if v := kept[g.name]; v != "" {
			on = v == "1"
		}
		config[g.config] = map[string]any{"enabled": on}
	}
}

package devtools

import (
	"context"
	"log"

	"godeep/pkg/settings"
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

func (f *Frontend) keptFlags() settings.Table[string] {
	return settings.ForPackage[string](f.store, "godeep/pkg/web/devtools/flags")
}

// setFlag keeps that the person switched a flag on or off, as "1" or "2" (Chromium's words
// for it). The tools have it when they load again.
func (f *Frontend) setFlag(name string, on bool) {
	for _, g := range experiments {
		if g.name != name || f.store == nil {
			continue
		}
		v := "2"
		if on {
			v = "1"
		}
		if err := f.keptFlags().Put(context.Background(), name, v); err != nil {
			log.Printf("devtools: the flag %s: %v", name, err)
		}
	}
}

// putFlags adds the state of the flags to the host's configuration.
func (f *Frontend) putFlags(config map[string]any) {
	var kept map[string]string
	if f.store != nil {
		var err error
		if kept, err = f.keptFlags().Map(context.Background()); err != nil {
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

// Package uidsl compiles a concise shell DSL into SwiftUI markup and holds
// the live document streamed to native UIs over the "live" ui.view.
package uidsl

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
)

var (
	mu      sync.Mutex
	doc     = defaultDoc
	seq     int
	kicks   = map[chan struct{}]bool{}
	lastEvt string
)

const defaultDoc = `VStack(alignment: .leading, spacing: 8) {
  Label("GoDeep Live UI", systemImage: "terminal")
    .font(.title2).bold()
  Text("Run ` + "`ui`" + ` in godeep's shell to render SwiftUI widgets here.")
    .font(.caption).foregroundStyle(.secondary)
}.padding(16)`

// Set replaces the live SwiftUI document and wakes all watchers.
func Set(markup string) {
	mu.Lock()
	doc = markup
	seq++
	for k := range kicks {
		select {
		case k <- struct{}{}:
		default:
		}
	}
	mu.Unlock()
}

// Get returns the current live SwiftUI document.
func Get() string {
	mu.Lock()
	defer mu.Unlock()
	return doc
}

// RecordEvent records the last ui.input event from the live view.
func RecordEvent(id, event, value string) string {
	mu.Lock()
	lastEvt = fmt.Sprintf("%s (%s) = %s", id, event, value)
	ev := lastEvt
	mu.Unlock()
	return ev
}

// Watch returns a channel signalled whenever Set is called.
func Watch() (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	mu.Lock()
	kicks[ch] = true
	mu.Unlock()
	return ch, func() {
		mu.Lock()
		delete(kicks, ch)
		mu.Unlock()
	}
}

// Expand compiles concise shell DSL lines (or ";"-separated commands) into
// SwiftUI markup. If src already starts with an uppercase SwiftUI view/scene
// name (e.g. "VStack", "Window", "Panel", "App"), it is returned as-is.
func Expand(src string) string {
	trimmed := strings.TrimSpace(src)
	if trimmed == "" || trimmed == "clear" {
		return defaultDoc
	}
	if trimmed[0] >= 'A' && trimmed[0] <= 'Z' {
		return trimmed
	}

	var lines []string
	for _, raw := range strings.Split(trimmed, "\n") {
		for _, part := range splitSemicolons(raw) {
			if p := strings.TrimSpace(part); p != "" && !strings.HasPrefix(p, "#") {
				lines = append(lines, p)
			}
		}
	}

	var inline []string
	var scenes []string
	var containerKind, containerHeader string
	var containerBody []string

	flushContainer := func() {
		if containerKind == "" {
			return
		}
		scenes = append(scenes, fmt.Sprintf("%s {\n  %s\n}.id(%q)",
			containerHeader, strings.Join(containerBody, "\n  "), "dsl_"+strings.ToLower(containerKind)))
		containerKind = ""
		containerHeader = ""
		containerBody = nil
	}

	addWidget := func(w string) {
		if containerKind != "" {
			containerBody = append(containerBody, w)
		} else {
			inline = append(inline, w)
		}
	}

	for i, line := range lines {
		toks := splitTokens(line)
		if len(toks) == 0 {
			continue
		}
		cmd := strings.ToLower(toks[0])
		args := toks[1:]
		id := fmt.Sprintf("w_%d", i)

		switch cmd {
		case "win", "window":
			flushContainer()
			title := argOr(args, 0, "Window")
			w, h := parseSize(argOr(args, 1, "420x260"))
			containerKind = "Window"
			containerHeader = fmt.Sprintf("Window(%q, width: %d, height: %d)", title, w, h)
		case "panel", "hud":
			flushContainer()
			title := argOr(args, 0, "Panel")
			w, h := parseSize(argOr(args, 1, "300x180"))
			containerKind = "Panel"
			containerHeader = fmt.Sprintf("Panel(%q, width: %d, height: %d, floating: true)", title, w, h)
		case "menubar", "tray":
			flushContainer()
			title := argOr(args, 0, "Go")
			icon := argOr(args, 1, "sparkles")
			containerKind = "MenuBarExtra"
			containerHeader = fmt.Sprintf("MenuBarExtra(%q, systemImage: %q)", title, icon)
		case "end":
			flushContainer()
		case "alert":
			title := argOr(args, 0, "Alert")
			msg := argOr(args, 1, "")
			scenes = append(scenes, fmt.Sprintf("Alert(%q, message: %q) {\n  Button(\"OK\").id(\"alert_ok\")\n}.id(%q)", title, msg, fmt.Sprintf("alert_%d_%d", seq+1, i)))
		case "badge":
			scenes = append(scenes, fmt.Sprintf("DockBadge(%q).id(\"dsl_badge\")", argOr(args, 0, "")))
		case "h1", "title":
			addWidget(fmt.Sprintf("Text(%q).font(.title2).bold()", strings.Join(args, " ")))
		case "text", "t":
			addWidget(fmt.Sprintf("Text(%q)", strings.Join(args, " ")))
		case "caption":
			addWidget(fmt.Sprintf("Text(%q).font(.caption).foregroundStyle(.secondary)", strings.Join(args, " ")))
		case "label":
			addWidget(fmt.Sprintf("Label(%q, systemImage: %q).font(.headline)", argOr(args, 0, "Label"), argOr(args, 1, "sparkles")))
		case "btn", "button":
			addWidget(fmt.Sprintf("Button(%q).buttonStyle(.borderedProminent).id(%q)", argOr(args, 0, "OK"), argOr(args, 1, id)))
		case "toggle":
			on := strings.EqualFold(argOr(args, 1, "false"), "on") || strings.EqualFold(argOr(args, 1, "false"), "true")
			addWidget(fmt.Sprintf("Toggle(%q, isOn: %v).toggleStyle(.switch).id(%q)", argOr(args, 0, "Toggle"), on, argOr(args, 2, id)))
		case "slider":
			val := argOr(args, 0, "50")
			rng := strings.ReplaceAll(argOr(args, 1, "0...100"), "..", "...")
			rng = strings.ReplaceAll(rng, "....", "...")
			addWidget(fmt.Sprintf("Slider(value: %s, in: %s).id(%q)", val, rng, argOr(args, 2, id)))
		case "gauge":
			label := argOr(args, 0, "Load")
			val := argOr(args, 1, "50")
			tint := argOr(args, 2, "blue")
			addWidget(fmt.Sprintf("Gauge(%q, value: %s, in: 0...100, current: %q).gaugeStyle(.accessoryCircular).tint(.%s)", label, val, val+"%", tint))
		case "progress":
			label := argOr(args, 0, "Progress")
			val := argOr(args, 1, "0.5")
			addWidget(fmt.Sprintf("ProgressView(%q, value: %s, total: 1.0).progressViewStyle(.linear)", label, val))
		case "input", "field":
			addWidget(fmt.Sprintf("TextField(%q, text: \"\").textFieldStyle(.roundedBorder).id(%q)", argOr(args, 0, "Type here"), argOr(args, 1, id)))
		case "divider", "hr":
			addWidget("Divider()")
		default:
			addWidget(fmt.Sprintf("Text(%q)", line))
		}
	}
	flushContainer()

	var b strings.Builder
	b.WriteString("App {\n")
	if len(inline) > 0 {
		b.WriteString("  VStack(alignment: .leading, spacing: 10) {\n")
		for _, w := range inline {
			b.WriteString("    " + w + "\n")
		}
		b.WriteString("  }.padding(16)\n")
	} else {
		b.WriteString("  VStack(alignment: .leading, spacing: 8) {\n")
		b.WriteString("    Label(\"Live DSL Active\", systemImage: \"sparkles\").font(.headline)\n")
		b.WriteString("  }.padding(16)\n")
	}
	for _, s := range scenes {
		b.WriteString("  " + s + "\n")
	}
	b.WriteString("}")
	return b.String()
}

func argOr(args []string, i int, def string) string {
	if i < len(args) && args[i] != "" {
		return args[i]
	}
	return def
}

func parseSize(s string) (int, int) {
	parts := strings.SplitN(strings.ToLower(s), "x", 2)
	if len(parts) != 2 {
		return 420, 260
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 420, 260
	}
	return w, h
}

func splitSemicolons(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			inQuote = !inQuote
		}
		if c == ';' && !inQuote {
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	out = append(out, cur.String())
	return out
}

func splitTokens(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			inQuote = !inQuote
			continue
		}
		if (c == ' ' || c == '\t') && !inQuote {
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

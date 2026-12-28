package devtools

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// layerSaid is a layer as the protocol tells of it, with what else it was asked.
type layerSaid struct {
	of    map[string]any
	node  string
	why   []string
	steps []map[string]any
	fault string
}

func brief(v any) string {
	switch v := v.(type) {
	case float64:
		return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.1f", math.Round(v*10)/10+0), "0"), ".")
	case map[string]any:
		if l, ok := v["left"]; ok && v["type"] == nil {
			return "[" + brief(l) + " " + brief(v["top"]) + " " + brief(v["right"]) + " " + brief(v["bottom"]) + "]"
		}
		keys := []string{}
		for k := range v {
			switch k {
			case "strokeCap", "strokeJoin", "strokeMiter": // always the same
			case "uniqueID":
			default:
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for i, k := range keys {
			keys[i] = k + ":" + brief(v[k])
		}
		return "{" + strings.Join(keys, " ") + "}"
	case []any:
		var l []string
		for _, one := range v {
			l = append(l, brief(one))
		}
		return "[" + strings.Join(l, " ") + "]"
	}
	return fmt.Sprint(v)
}

// lines write the layers down so that they can be compared.
func (y *layerSaid) lines() (l []string) {
	head := fmt.Sprintf("%s %sx%s", y.node, brief(y.of["width"]), brief(y.of["height"]))
	if y.of["drawsContent"] != true {
		head += " empty"
	}
	if t, ok := y.of["transform"]; ok {
		if m := t.([]any); brief(m[:12]) == "[1 0 0 0 0 1 0 0 0 0 1 0]" && m[14] == 0.0 && m[15] == 1.0 {
			head += " at " + brief(m[12]) + "," + brief(m[13])
		} else {
			head += " by " + brief(t)
		}
	}
	l = append(l, head+" "+strings.Join(y.why, " "))
	for _, k := range []string{"scrollRects", "stickyPositionConstraint"} {
		if y.of[k] != nil {
			l = append(l, "  "+k+" "+brief(y.of[k]))
		}
	}
	if y.fault != "" {
		l = append(l, "  "+y.fault)
	}
	for _, s := range y.steps {
		p := ""
		if s["params"] != nil {
			p = " " + brief(s["params"])
		}
		l = append(l, "    "+s["method"].(string)+p)
	}
	return l
}

// chromiumLayers reads what Chromium answered: tools print a layer, "node", "why", and its
// steps or what is wrong with a snapshot of it.
func chromiumLayers(text string) (l []string) {
	var y *layerSaid
	done := func() {
		if y != nil {
			l = append(l, y.lines()...)
		}
	}
	for _, row := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		trim := strings.TrimSpace(row)
		var v map[string]any
		switch {
		case strings.HasPrefix(row, "{") && json.Unmarshal([]byte(row), &v) == nil && v["layerId"] != nil:
			done()
			y = &layerSaid{of: v, node: "-"}
		case y == nil:
		case strings.HasPrefix(trim, "node "):
			y.node = strings.Fields(trim)[1]
			if _, id, ok := strings.Cut(trim, "[id "); ok {
				y.node += "#" + strings.TrimSuffix(strings.Fields(id)[0], "]")
			}
		case strings.HasPrefix(trim, "why "):
			var w struct{ CompositingReasonIDs []string }
			_ = json.Unmarshal([]byte(trim[4:]), &w)
			y.why = w.CompositingReasonIDs
		case strings.HasPrefix(trim, "snapshot {"):
			var e struct{ Message string }
			_ = json.Unmarshal([]byte(trim[9:]), &e)
			y.fault = e.Message
		case strings.HasPrefix(trim, "{\"method\"") && json.Unmarshal([]byte(trim), &v) == nil:
			y.steps = append(y.steps, v)
		}
	}
	done()
	return l
}

func gomiumLayers(t *testing.T, page string) (l []string) {
	b := newTab(t, site(t, map[string]string{"/": page})+"/")
	b.page.SetViewport(762, 484)
	b.page.ShowMotion()
	c := connect(t, b)
	c.ask("Runtime.evaluate", `{"expression": "document.body.append(\"x\")"}`)
	for range 20 {
		b.page.RenderViewport(image.NewNRGBA(image.Rect(0, 0, 762, 484)), 1, nil) // animations begin with a frame
		b.tick()
		time.Sleep(time.Millisecond)
	}
	ask := func(method, params string) (m map[string]any) {
		said, _ := c.ask("LayerTree."+method, params)
		if json.Unmarshal([]byte(said), &m) != nil {
			m = map[string]any{"message": said}
		}
		return m
	}
	c.ask("LayerTree.enable", "{}")
	var layers []map[string]any
	for end := time.Now().Add(10 * time.Second); layers == nil && time.Now().Before(end); time.Sleep(time.Millisecond) {
		_, events := c.ask("Runtime.evaluate", `{"expression": "1"}`)
		for _, e := range strings.Split(events, "\n") {
			if raw, ok := strings.CutPrefix(e, "LayerTree.layerTreeDidChange "); ok {
				var m struct{ Layers []map[string]any }
				if err := json.Unmarshal([]byte(raw), &m); err != nil {
					t.Fatal(err)
				}
				layers = m.Layers
			}
		}
	}
	for i, of := range layers {
		y := &layerSaid{of: of, node: "-"}
		id := fmt.Sprintf(`{"layerId": %q}`, of["layerId"])
		if n := of["backendNodeId"]; n != nil {
			said, _ := c.ask("DOM.describeNode", fmt.Sprintf(`{"backendNodeId": %v}`, n))
			var d struct{ Node map[string]any }
			_ = json.Unmarshal([]byte(said), &d)
			node := d.Node
			y.node = node["nodeName"].(string)
			attrs, _ := node["attributes"].([]any)
			for i := 0; i+1 < len(attrs); i += 2 {
				if attrs[i] == "id" {
					y.node += "#" + attrs[i+1].(string)
				}
			}
		}
		for _, w := range ask("compositingReasons", id)["compositingReasonIds"].([]any) {
			y.why = append(y.why, w.(string))
		}
		shot := ask("makeSnapshot", id)
		if y.fault, _ = shot["message"].(string); y.fault == "" {
			log := ask("snapshotCommandLog", fmt.Sprintf(`{"snapshotId": %q}`, shot["snapshotId"]))
			raw, _ := json.Marshal(log["commandLog"])
			_ = json.Unmarshal(raw, &y.steps)
			if dir := os.Getenv("DEVTOOLS_SHOTS"); dir != "" {
				url, _ := ask("replaySnapshot", fmt.Sprintf(`{"snapshotId": %q}`, shot["snapshotId"]))["dataURL"].(string)
				b64, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(url, "data:image/png;base64,"))
				_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%02d.png", strings.ReplaceAll(t.Name(), "/", "-"), i)), b64, 0o644)
			}
		}
		l = append(l, y.lines()...)
	}
	return l
}

// The layers of a few pages are those of Chromium 162, with the reasons and the steps of
// drawing. testdata/layers has its answers, for a window of 762 by 484.
func TestLayers(t *testing.T) {
	dir := "testdata/layers"
	if d := os.Getenv("LAYERS"); d != "" {
		dir = d
	}
	pages, _ := filepath.Glob(dir + "/*.html")
	if len(pages) == 0 {
		t.Fatal("no pages")
	}
	for _, at := range pages {
		t.Run(strings.TrimSuffix(filepath.Base(at), ".html"), func(t *testing.T) {
			page, err := os.ReadFile(at)
			if err != nil {
				t.Fatal(err)
			}
			said, err := os.ReadFile(strings.TrimSuffix(at, ".html") + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			want, got := chromiumLayers(string(said)), gomiumLayers(t, string(page))
			if d := layerDiff(want, got); d != "" {
				t.Errorf("not as in Chromium (-):\n%s", d)
			}
		})
	}
}

// layerDiff are the lines that only one of them has, by the longest common subsequence.
func layerDiff(a, b []string) string {
	n := make([][]int, len(a)+1)
	for i := range n {
		n[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if n[i][j] = max(n[i+1][j], n[i][j+1]); a[i] == b[j] {
				n[i][j] = n[i+1][j+1] + 1
			}
		}
	}
	var o strings.Builder
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			i, j = i+1, j+1
		case j == len(b) || i < len(a) && n[i+1][j] >= n[i][j+1]:
			fmt.Fprintln(&o, "-", a[i])
			i++
		default:
			fmt.Fprintln(&o, "+", b[j])
			j++
		}
	}
	return o.String()
}

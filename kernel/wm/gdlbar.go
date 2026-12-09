package wm

import (
	"context"
	"embed"
	"fmt"
	"godeep/kernel/font"
	"image"
	"image/color"
	"path"
	"sort"
	"strconv"
	"strings"

	"godeep/pkg/gdl"
	"godeep/pkg/gdl/layout"
	"godeep/pkg/gdl/paint"
	"godeep/pkg/gdl/raster"
)

// The desktop's built-in UI documents (docs/*.gdl). The desktop seeds
// them into godeep.db (settings.SeedUIDoc) and draws what is stored there,
// so an edit in the database shows on screen; these are the fallback.
//
//go:embed docs/*.gdl
var docFS embed.FS

// DocNames are the built-in documents.
func DocNames() []string {
	ents, _ := docFS.ReadDir("docs")
	var out []string
	for _, e := range ents {
		out = append(out, strings.TrimSuffix(e.Name(), ".gdl"))
	}
	sort.Strings(out)
	return out
}

// Doc parses built-in document name.
func Doc(name string) (*gdl.Doc, error) {
	b, err := docFS.ReadFile(path.Join("docs", name+".gdl"))
	if err != nil {
		return nil, fmt.Errorf("wm: no built-in document %q", name)
	}
	return gdl.Parse(string(b))
}

// SetBarDoc draws the top bar from d from now on (nil: the built-in Go
// drawing). The desktop calls it at start and whenever the stored
// document changes.
func (m *Manager) SetBarDoc(ctx context.Context, d *gdl.Doc) error {
	return m.do(ctx, func() {
		m.barDoc = d
		m.barBox = nil
		m.barHover = ""
		m.damageBar()
	})
}

// SetDateFormat updates the Go time layout used by the bar's clock and
// redraws the bar. An empty layout reverts to the bar document's format.
func (m *Manager) SetDateFormat(ctx context.Context, layout string) error {
	return m.do(ctx, func() {
		if m.dateFmt == layout {
			return
		}
		m.dateFmt = layout
		m.damageBar()
	})
}

// gdlBar is the bar's document state, owned by Run's goroutine.
type gdlBar struct {
	barDoc   *gdl.Doc
	barBox   *layout.Box // the last layout, for clicks and hover
	barHover string      // the node under the pointer
	barFaces raster.Faces
	iconsFor []byte // the font iconsOK is about
	iconsOK  bool
	dateFmt  string // Go time layout from settings clock.config date_format
}

func hexColor(c color.RGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// barIcons reports whether the bar's font draws Nerd Font icons, so the
// power pill can be an icon. Checked once per font (compositor goroutine).
func (m *Manager) barIcons() bool {
	if f := m.th.BarFont; !raster.Same(f, m.iconsFor) {
		m.iconsFor, m.iconsOK = f, HasNerdIcons(f)
	}
	return m.iconsOK
}

// HasNerdIcons reports whether TrueType font data has the Nerd Font
// Material Design icons (it checks the power and Wi-Fi ones).
func HasNerdIcons(ttf []byte) bool {
	if len(ttf) == 0 {
		return false
	}
	f, err := font.MonoFrom(ttf, nil, 12)
	return err == nil && f.Has(0xF0425) && f.Has(0xF0928)
}

// barVars are the theme's colors as style variables for the document.
func (m *Manager) barVars() map[string]string {
	th := m.th
	v := map[string]string{
		"bar-bg": hexColor(th.BarBG), "bar-border": hexColor(th.BarBorder), "bar-fg": hexColor(th.BarFG),
		"bar-accent": hexColor(th.BarAccent), "bar-accent2": hexColor(th.BarAccent2), "bar-muted": hexColor(th.BarMuted),
		"bar-alert": hexColor(th.BarAlert), "title-focus": hexColor(th.TitleFocus), "close": hexColor(th.Close),
		"bg": hexColor(th.Background), "fg": hexColor(th.TextFocus),
	}
	if th.BarAlert.A == 0 {
		v["bar-alert"] = hexColor(th.Close)
	}
	if th.Font != nil {
		v["font-size"] = strconv.FormatFloat(th.Font.Size/float64(max(1, th.Scale)), 'f', -1, 64) + "px"
	}
	return v
}

// barData is one sample of what the bar's binds read.
type barData struct {
	st   BarStatus
	pill map[string]string // pill id -> label
}

func (m *Manager) barSample() barData {
	var d barData
	if m.opt.Status != nil {
		d.st = m.opt.Status()
	}
	d.pill = map[string]string{}
	for _, p := range d.st.Pills {
		d.pill[p.ID] = p.Label
	}
	return d
}

func (m *Manager) barRows(d barData) func(n *gdl.Node) []map[string]string {
	return func(n *gdl.Node) []map[string]string {
		switch gdl.ParseSource(n.Bind).Name {
		case "workspaces":
			var count [11]int
			for _, w := range m.wins {
				if !w.closed && w.ws >= 1 && w.ws <= 10 {
					count[w.ws]++
				}
			}
			rows := make([]map[string]string, 10)
			for i := 1; i <= 10; i++ {
				rows[i-1] = map[string]string{
					"n": strconv.Itoa(i), "label": strconv.Itoa(i % 10), "windows": strconv.Itoa(count[i]),
					"active": strconv.FormatBool(i == m.ws), "occupied": strconv.FormatBool(count[i] > 0),
				}
			}
			return rows
		case "tray":
			var rows []map[string]string
			for _, p := range d.st.Pills {
				if p.Label != "" {
					rows = append(rows, map[string]string{"id": p.ID, "label": p.Label, "alert": strconv.FormatBool(p.Alert)})
				}
			}
			return rows
		}
		return nil
	}
}

func (m *Manager) barSignal(d barData) func(name, field string) string {
	return func(name, field string) string {
		switch name {
		case "focus":
			if m.focus != nil && m.focus.visible() {
				return m.focus.title
			}
			return ""
		case "workspace":
			return strconv.Itoa(m.ws)
		case "power":
			if m.barIcons() {
				return "\U000F0425" // nf-md-power
			}
			return "Power"
		case "wifi":
			return d.pill[PillWiFi]
		case "bluetooth":
			return d.pill[PillBluetooth]
		case "battery":
			return d.pill[PillBattery]
		}
		return ""
	}
}

// layoutBar lays the document out over the bar's rectangle.
func (m *Manager) layoutBar() *layout.Box {
	m.barFaces.Use("ui", m.th.BarFont, m.th.BarFontBold)
	d := m.barSample()
	vals := gdl.Values{Signal: m.barSignal(d), Now: m.opt.Now, ClockFormat: m.dateFmt}
	root := gdl.Expand(m.barDoc.Root, m.barRows(d))
	env := layout.Env{
		Vars: m.barVars(), Scale: float64(max(1, m.th.Scale)),
		Measure: m.barFaces.Measure,
		Text:    func(n *gdl.Node) string { return gdl.Text(n, vals) },
	}
	full := image.Rect(0, 0, m.size.X, m.th.TopBarH)
	box := layout.Layout(&gdl.Doc{Name: m.barDoc.Name, Root: root}, full, env)
	return splitAtNotch(box, root, m.notch(), full, func(n *gdl.Node, r image.Rectangle) *layout.Box {
		return layout.Layout(&gdl.Doc{Name: m.barDoc.Name, Root: n}, r, env)
	})
}

// splitAtNotch lays the bar out again around a notch: the root's children
// whose box (laid out over the whole width) is centred left of the notch's
// centre go in a row from the left edge to the notch, the rest from the
// notch to the right edge, and the root alone, with no children, paints
// the background across all of it. Without a notch inside the bar, box is
// returned as it is.
func splitAtNotch(box *layout.Box, root *gdl.Node, notch, full image.Rectangle, lay func(*gdl.Node, image.Rectangle) *layout.Box) *layout.Box {
	if notch.Empty() || notch.Min.X <= full.Min.X || notch.Max.X >= full.Max.X || len(box.Children) == 0 {
		return box
	}
	mid := (notch.Min.X + notch.Max.X) / 2
	var left, right []*gdl.Node
	for _, c := range box.Children {
		if (c.Rect.Min.X+c.Rect.Max.X)/2 < mid {
			left = append(left, c.Node)
		} else {
			right = append(right, c.Node)
		}
	}
	half := func(kids []*gdl.Node, r image.Rectangle) *layout.Box {
		n := *root
		n.Children = kids
		return lay(&n, r)
	}
	bg := *root
	bg.Children = nil
	return &layout.Box{Node: &gdl.Node{Kind: "stack"}, Rect: full, Inner: full, Children: []*layout.Box{
		lay(&bg, full),
		half(left, image.Rect(full.Min.X, full.Min.Y, notch.Min.X, full.Max.Y)),
		half(right, image.Rect(notch.Max.X, full.Min.Y, full.Max.X, full.Max.Y)),
	}}
}

func (m *Manager) drawGDLBar(clip image.Rectangle) {
	r := image.Rect(0, 0, m.size.X, m.th.TopBarH).Intersect(clip)
	if r.Empty() {
		return
	}
	m.barBox = m.layoutBar()
	ops := paint.Paint(m.barBox, paint.Env{Vars: m.barVars(), Scale: float64(max(1, m.th.Scale)), Hover: m.barHover})
	raster.Draw(m.screen, ops, r, &m.barFaces, func(name string, px int) *image.NRGBA {
		if name == "gopher" {
			return m.barLogo(px)
		}
		return nil
	})
}

// barPath is the boxes from the root to the deepest one under p.
func barPath(b *layout.Box, p image.Point) []*layout.Box {
	if b == nil || !p.In(b.Rect) {
		return nil
	}
	for i := len(b.Children) - 1; i >= 0; i-- {
		if rest := barPath(b.Children[i], p); rest != nil {
			return append([]*layout.Box{b}, rest...)
		}
	}
	return []*layout.Box{b}
}

// gdlBarClick runs the click action of the deepest node under p that has one.
func (m *Manager) gdlBarClick(p image.Point) {
	path := barPath(m.barBox, p)
	for i := len(path) - 1; i >= 0; i-- {
		n := path[i].Node
		if cmd, ok := n.Actions["click"]; ok {
			m.barCommand(n.Fill(cmd))
			return
		}
	}
}

// barCommand runs a bar action: menu, power, pill ID, workspace N.
func (m *Manager) barCommand(cmd string) {
	verb, arg, _ := strings.Cut(strings.TrimSpace(cmd), " ")
	switch verb {
	case "menu":
		if m.opt.BarMenu != nil {
			m.opt.BarMenu()
		}
	case "power":
		if m.opt.BarPower != nil {
			m.opt.BarPower()
		}
	case "pill":
		if m.opt.BarPill != nil && arg != "" {
			m.opt.BarPill(arg)
		}
	case "workspace":
		if n, err := strconv.Atoi(arg); err == nil && n >= 1 && n <= 10 {
			m.switchWorkspace(n)
		}
	}
}

// gdlBarHover follows the pointer for :hover; it damages the bar when the
// node under the pointer changes.
func (m *Manager) gdlBarHover(p image.Point) {
	id := ""
	if p.Y < m.th.TopBarH {
		if path := barPath(m.barBox, p); len(path) > 0 {
			id = path[len(path)-1].Node.ID
		}
	}
	if id != m.barHover {
		m.barHover = id
		m.damageBar()
	}
}

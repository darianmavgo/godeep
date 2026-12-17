package wm

import (
	"context"
	"embed"
	"fmt"
	"godeep/kernel/font"
	"image"
	"image/color"
	"path"
	"slices"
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

// DefaultBar is the bar of a desktop nobody gave one.
const DefaultBar = "bar-macos"

// BarMenu is a menu's title in the bar (the list signal(menus)).
type BarMenu struct{ ID, Label string }

// SetBarMenus says which menus the bar lists.
func (m *Manager) SetBarMenus(ctx context.Context, menus []BarMenu) error {
	return m.do(ctx, func() {
		m.barMenus = menus
		m.damageBar()
	})
}

// SetBarDoc draws the top bar from d from now on. The desktop calls it at
// start and whenever the stored document changes.
func (m *Manager) SetBarDoc(ctx context.Context, d *gdl.Doc) error {
	if d == nil {
		return nil
	}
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
	barMenus []BarMenu
	barBox   *layout.Box // the last layout, for clicks and hover
	barHover string      // the node under the pointer
	barFaces raster.Faces
	iconsFor []byte // the font iconsOK is about
	iconsOK  bool
	dateFmt  string // Go time layout from settings clock.config date_format
}

func hexColor(c color.RGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// barIcons reports whether the bar's font draws Nerd Font icons, so the
// search button can be an icon. Checked once per font (compositor goroutine).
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
		case "menus":
			var rows []map[string]string
			for _, t := range m.barMenus {
				rows = append(rows, map[string]string{"id": t.ID, "label": t.Label,
					"active": strconv.FormatBool(m.overlayTitle != "" && m.overlayAnchor == "menu "+t.ID)})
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
		case "app":
			title := ""
			if m.focus != nil && m.focus.visible() {
				title = m.focus.title
			}
			if m.opt.AppName != nil {
				return m.opt.AppName(title)
			}
			return title
		case "workspace":
			return strconv.Itoa(m.ws)
		case "search":
			if m.barIcons() {
				return "\U000F0349" // nf-md-magnify
			}
			return "Search"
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
// before the one called "notch" or, without it, those whose box (laid out
// over the whole width) is centred left of the notch's
// centre go in a row from the left edge to the notch, the rest from the
// notch to the right edge, and the root alone, with no children, paints
// the background across all of it. What doesn't fit at the right is left
// out from the notch on, so that the clock stays. Without a notch inside the bar, box is
// returned as it is.
func splitAtNotch(box *layout.Box, root *gdl.Node, notch, full image.Rectangle, lay func(*gdl.Node, image.Rectangle) *layout.Box) *layout.Box {
	if notch.Empty() || notch.Min.X <= full.Min.X || notch.Max.X >= full.Max.X || len(box.Children) == 0 {
		return box
	}
	mid := (notch.Min.X + notch.Max.X) / 2
	var left, right []*gdl.Node
	marker := -1
	for i, c := range box.Children {
		if c.Node.ID == "notch" {
			marker = i
		}
	}
	for i, c := range box.Children {
		if i == marker {
			continue
		}
		if marker >= 0 && i < marker || marker < 0 && (c.Rect.Min.X+c.Rect.Max.X)/2 < mid {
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
		fitRight(right, func(kids []*gdl.Node) *layout.Box {
			return half(kids, image.Rect(notch.Max.X, full.Min.Y, full.Max.X, full.Max.Y))
		}),
	}}
}

// fitRight lays kids out, without the first pills of their list (the tray)
// if they need more room than there is.
func fitRight(kids []*gdl.Node, lay func([]*gdl.Node) *layout.Box) *layout.Box {
	for {
		box := lay(kids)
		if span := contents(box); span.Min.X >= box.Inner.Min.X && span.Max.X <= box.Inner.Max.X {
			return box
		}
		less, ok := dropPill(kids)
		if !ok {
			return box
		}
		kids = less
	}
}

// contents is what the boxes in b cover.
func contents(b *layout.Box) image.Rectangle {
	var r image.Rectangle
	for _, c := range b.Children {
		if c.Node.Kind != "spacer" {
			r = r.Union(c.Rect).Union(contents(c))
		}
	}
	if r.Empty() {
		r.Min, r.Max = b.Inner.Min, b.Inner.Min
	}
	return r
}

// dropPill is nodes without the tray's first pill.
func dropPill(nodes []*gdl.Node) ([]*gdl.Node, bool) {
	for i, n := range nodes {
		kids, ok := n.Children, false
		if n.ID == "tray" && len(kids) > 0 {
			kids, ok = kids[1:], true
		} else {
			kids, ok = dropPill(kids)
		}
		if ok {
			c := *n
			c.Children = kids
			nodes = slices.Clone(nodes)
			nodes[i] = &c
			return nodes, true
		}
	}
	return nil, false
}

func (m *Manager) drawBar(clip image.Rectangle) {
	r := image.Rect(0, 0, m.size.X, m.th.TopBarH).Intersect(clip)
	if r.Empty() || m.barDoc == nil {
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
	if cmd := m.barCommandAt(p); cmd != "" {
		m.barCommand(cmd)
	} else if m.overlayTitle != "" && m.opt.OverlayClick != nil {
		m.opt.OverlayClick(-1)
	}
}

// barHit reports whether p is in the bar.
func (m *Manager) barHit(p image.Point) bool {
	return m.th.ShowBar && p.Y < m.barHeight() && p.X < m.size.X
}

// barCommandAt is the click command under p, and its box.
func (m *Manager) barCommandAt(p image.Point) string {
	path := barPath(m.barBox, p)
	for i := len(path) - 1; i >= 0; i-- {
		n := path[i].Node
		if cmd, ok := n.Actions["click"]; ok {
			return n.Fill(cmd)
		}
	}
	return ""
}

// barAnchor is where the thing with click command cmd is in the bar.
func (m *Manager) barAnchor(cmd string) image.Rectangle {
	var find func(b *layout.Box) image.Rectangle
	find = func(b *layout.Box) image.Rectangle {
		if b == nil {
			return image.Rectangle{}
		}
		if c, ok := b.Node.Actions["click"]; ok && b.Node.Fill(c) == cmd {
			return b.Rect
		}
		for _, k := range b.Children {
			if r := find(k); !r.Empty() {
				return r
			}
		}
		return image.Rectangle{}
	}
	if cmd == "" || !m.th.ShowBar {
		return image.Rectangle{}
	}
	return find(m.barBox)
}

// barCommand runs a bar action: menu ID, pill ID, workspace N, do ACTION.
func (m *Manager) barCommand(cmd string) {
	verb, arg, _ := strings.Cut(strings.TrimSpace(cmd), " ")
	switch verb {
	case "menu":
		if m.opt.BarMenu != nil {
			m.barAsked = strings.TrimSpace(cmd)
			m.opt.BarMenu(arg)
		}
	case "do":
		if m.opt.BarAction != nil && arg != "" {
			m.opt.BarAction(arg)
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
	// With one of the bar's menus open, pointing at another opens that.
	if m.overlayTitle != "" && strings.HasPrefix(m.overlayAnchor, "menu ") && p.Y < m.th.TopBarH {
		if cmd := m.barCommandAt(p); strings.HasPrefix(cmd, "menu ") && cmd != m.overlayAnchor && cmd != m.barAsked {
			m.barCommand(cmd)
		}
	}
	if id != m.barHover {
		m.barHover = id
		m.damageBar()
	}
}

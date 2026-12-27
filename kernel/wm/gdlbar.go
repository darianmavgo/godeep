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
		scale := float64(max(1, th.Scale))
		px := th.Font.Size
		if th.TopBarH > 0 {
			if capPx := float64(th.TopBarH) * 0.50; px > capPx {
				px = capPx
			}
		}
		v["font-size"] = strconv.FormatFloat(px/scale, 'f', -1, 64) + "px"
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
		case "control":
			if m.barIcons() {
				return "\U000F062E" // nf-md-tune-variant
			}
			return "CC"
		case "search":
			if m.barIcons() {
				return "\U000F0349" // nf-md-magnify
			}
			return "Search"
		case "wifi":
			return d.pill[PillWiFi]
		case "network":
			return d.pill[PillNetwork]
		case "tailscale":
			return d.pill[PillTailscale]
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
// out from the notch on, so that the clock stays pinned and unclipped; what
// doesn't fit at the left drops trailing menu titles so they stay clear of
// the notch. Without a notch inside the bar, box is returned as it is when it
// already fits; otherwise lower-priority items are dropped so the clock stays
// in bounds.
func splitAtNotch(box *layout.Box, root *gdl.Node, notch, full image.Rectangle, lay func(*gdl.Node, image.Rectangle) *layout.Box) *layout.Box {
	if len(box.Children) == 0 {
		return box
	}
	half := func(kids []*gdl.Node, r image.Rectangle) *layout.Box {
		n := *root
		n.Children = kids
		return lay(&n, r)
	}
	if notch.Empty() || notch.Min.X <= full.Min.X || notch.Max.X >= full.Max.X {
		if boxFits(box) {
			return box
		}
		return fitRight(root.Children, func(kids []*gdl.Node) *layout.Box {
			return half(kids, full)
		})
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
	bg := *root
	bg.Children = nil
	return &layout.Box{Node: &gdl.Node{Kind: "stack"}, Rect: full, Inner: full, Children: []*layout.Box{
		lay(&bg, full),
		fitLeft(left, func(kids []*gdl.Node) *layout.Box {
			return half(kids, image.Rect(full.Min.X, full.Min.Y, notch.Min.X, full.Max.Y))
		}),
		fitRight(right, func(kids []*gdl.Node) *layout.Box {
			return half(kids, image.Rect(notch.Max.X, full.Min.Y, full.Max.X, full.Max.Y))
		}),
	}}
}

// boxFits reports whether all non-spacer contents lie inside b.Inner, no
// child container overflows its own bounds (e.g. bar-omarchy's left row
// running workspace pills onto the clock), and any clock node stays strictly
// within b.Inner.
func boxFits(b *layout.Box) bool {
	span := contents(b)
	if span.Min.X < b.Inner.Min.X || span.Max.X > b.Inner.Max.X {
		return false
	}
	if containerOverflows(b) {
		return false
	}
	if clk := b.Find("clock"); clk != nil {
		if clk.Rect.Min.X < b.Inner.Min.X || clk.Rect.Max.X > b.Inner.Max.X {
			return false
		}
	}
	return true
}

// containerOverflows reports whether any descendant row/list container's
// non-spacer contents extend past its own Inner horizontal bounds.
func containerOverflows(b *layout.Box) bool {
	for _, c := range b.Children {
		if (c.Node.Kind == "row" || c.Node.Kind == "list") && len(c.Children) > 0 {
			span := contents(c)
			if span.Min.X < c.Inner.Min.X || span.Max.X > c.Inner.Max.X {
				return true
			}
		}
		if containerOverflows(c) {
			return true
		}
	}
	return false
}

// fitLeft lays kids out, dropping trailing menu titles or workspace pills if
// they would run into the notch or the clock.
func fitLeft(kids []*gdl.Node, lay func([]*gdl.Node) *layout.Box) *layout.Box {
	for {
		box := lay(kids)
		if boxFits(box) {
			return box
		}
		if less, ok := dropMenu(kids); ok {
			kids = less
			continue
		}
		if less, ok := dropWorkspace(kids); ok {
			kids = less
			continue
		}
		return box
	}
}

// fitRight lays kids out, progressively dropping lower-priority items when
// horizontal space is tight so the clock stays pinned on the right and is
// never clipped:
//  1. Drop tray pills from left (lowest priority) to right.
//  2. Remove an empty tray container so it does not consume a layout gap.
//  3. Drop lower-priority non-clock chrome (search, extra menus, spacers)
//     while keeping the clock pinned.
func fitRight(kids []*gdl.Node, lay func([]*gdl.Node) *layout.Box) *layout.Box {
	for {
		box := lay(kids)
		if boxFits(box) {
			return box
		}
		if less, ok := dropPill(kids); ok {
			kids = less
			continue
		}
		if less, ok := dropEmptyTray(kids); ok {
			kids = less
			continue
		}
		if less, ok := dropLowerPriority(kids); ok {
			kids = less
			continue
		}
		return box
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

// dropMenu is nodes without the menus list's last item.
func dropMenu(nodes []*gdl.Node) ([]*gdl.Node, bool) {
	for i, n := range nodes {
		kids, ok := n.Children, false
		if n.ID == "menus" && len(kids) > 0 {
			kids, ok = kids[:len(kids)-1], true
		} else {
			kids, ok = dropMenu(kids)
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

// dropWorkspace is nodes without the workspace list's last non-active pill,
// keeping at least one workspace pill visible.
func dropWorkspace(nodes []*gdl.Node) ([]*gdl.Node, bool) {
	for i, n := range nodes {
		if n.ID == "ws" && len(n.Children) > 1 {
			idx := len(n.Children) - 1
			for idx > 0 && gdl.Truthy(n.Children[idx].Item["active"]) {
				idx--
			}
			if idx == 0 && gdl.Truthy(n.Children[0].Item["active"]) {
				idx = len(n.Children) - 1
			}
			kids := make([]*gdl.Node, 0, len(n.Children)-1)
			kids = append(kids, n.Children[:idx]...)
			kids = append(kids, n.Children[idx+1:]...)
			c := *n
			c.Children = kids
			out := slices.Clone(nodes)
			out[i] = &c
			return out, true
		}
		if kids, ok := dropWorkspace(n.Children); ok {
			c := *n
			c.Children = kids
			out := slices.Clone(nodes)
			out[i] = &c
			return out, true
		}
	}
	return nil, false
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

// dropEmptyTray removes an empty tray list node so it does not take a gap.
func dropEmptyTray(nodes []*gdl.Node) ([]*gdl.Node, bool) {
	for i, n := range nodes {
		if n.ID == "tray" && len(n.Children) == 0 {
			out := make([]*gdl.Node, 0, len(nodes)-1)
			out = append(out, nodes[:i]...)
			out = append(out, nodes[i+1:]...)
			return out, true
		}
		if kids, ok := dropEmptyTray(n.Children); ok {
			c := *n
			c.Children = kids
			out := slices.Clone(nodes)
			out[i] = &c
			return out, true
		}
	}
	return nil, false
}

func hasClockNode(n *gdl.Node) bool {
	if n == nil {
		return false
	}
	if n.ID == "clock" {
		return true
	}
	for _, c := range n.Children {
		if hasClockNode(c) {
			return true
		}
	}
	return false
}

// dropLowerPriority removes one lower-priority non-clock item (search first,
// then menu items on an unnotched bar, then other non-clock nodes, then
// spacers) while never dropping the clock.
func dropLowerPriority(nodes []*gdl.Node) ([]*gdl.Node, bool) {
	dropAt := func(idx int) []*gdl.Node {
		out := make([]*gdl.Node, 0, len(nodes)-1)
		out = append(out, nodes[:idx]...)
		out = append(out, nodes[idx+1:]...)
		return out
	}
	// 1. Drop search button before touching anything else.
	for i, n := range nodes {
		if n.ID == "search" {
			return dropAt(i), true
		}
	}
	// 2. On an unnotched bar, trim menu titles or trailing workspaces from the right.
	for i, n := range nodes {
		if n.ID == "menus" && len(n.Children) > 0 {
			c := *n
			c.Children = n.Children[:len(n.Children)-1]
			out := slices.Clone(nodes)
			out[i] = &c
			return out, true
		}
	}
	if less, ok := dropWorkspace(nodes); ok {
		return less, true
	}
	// 3. Drop any remaining non-spacer node that does not contain the clock.
	for i := len(nodes) - 1; i >= 0; i-- {
		if nodes[i].Kind != "spacer" && !hasClockNode(nodes[i]) {
			return dropAt(i), true
		}
	}
	// 4. Finally drop spacers if they still consume a layout gap beside the clock.
	for i, n := range nodes {
		if n.Kind == "spacer" {
			return dropAt(i), true
		}
	}
	return nil, false
}

// barItems lists the clickable items currently laid out in b.
func barItems(b *layout.Box) []BarItemState {
	var out []BarItemState
	var textOf func(*layout.Box, *strings.Builder)
	textOf = func(x *layout.Box, sb *strings.Builder) {
		if x.Node.Kind == "text" && x.Text != "" {
			if sb.Len() > 0 {
				sb.WriteByte(' ')
			}
			sb.WriteString(x.Text)
		}
		for _, k := range x.Children {
			textOf(k, sb)
		}
	}
	var walk func(*layout.Box)
	walk = func(x *layout.Box) {
		if x == nil {
			return
		}
		if cmd, ok := x.Node.Actions["click"]; ok {
			var sb strings.Builder
			textOf(x, &sb)
			out = append(out, BarItemState{
				ID:    x.Node.ID,
				Click: strings.TrimSpace(x.Node.Fill(cmd)),
				Text:  sb.String(),
				Rect:  x.Rect,
			})
			return
		}
		for _, k := range x.Children {
			walk(k)
		}
	}
	walk(b)
	return out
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
// barVisible reports whether the top menu bar is currently shown and interactive.
// When the focused window is in true fullscreen (mode 2), the bar hides until
// revealed by touching the top edge of the screen or opening an overlay menu.
// Switching focus to a non-fullscreen window immediately shows the bar again.
func (m *Manager) barVisible() bool {
	if !m.th.ShowBar {
		return false
	}
	if m.focus != nil && m.focus.visible() && m.focus.fullscreen == 2 {
		return m.barReveal || m.overlayTitle != ""
	}
	return true
}

func (m *Manager) barHit(p image.Point) bool {
	return m.barVisible() && p.Y < m.barHeight() && p.X < m.size.X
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

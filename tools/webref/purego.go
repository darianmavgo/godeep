package webref

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// PureGoCapture holds the DOM box tree, network trace, and viewport image
// produced by PureGo's pkg/web/content engine for differential comparison.
type PureGoCapture struct {
	URL    string       `json:"url"`
	Width  int          `json:"width"`
	Height int          `json:"height"`
	Boxes  *DOMBox      `json:"boxes,omitempty"`
	Net    NetTrace     `json:"net"`
	Image  *image.NRGBA `json:"-"`
}

// PureGoOptions configures a PureGo differential capture.
type PureGoOptions struct {
	DarkMode bool
}

// CapturePureGo loads targetURL through pkg/web/content at width x height and
// returns its DOM box tree, network trace, and rendered RGBA viewport.
func CapturePureGo(ctx context.Context, targetURL string, width, height int, settle time.Duration) (*PureGoCapture, error) {
	return CapturePureGoWithOptions(ctx, targetURL, width, height, settle, PureGoOptions{})
}

// CapturePureGoWithOptions loads targetURL through pkg/web/content with opt.
func CapturePureGoWithOptions(ctx context.Context, targetURL string, width, height int, settle time.Duration, opt PureGoOptions) (*PureGoCapture, error) {
	if targetURL == "" {
		return nil, errors.New("webref: targetURL must not be empty")
	}
	if width <= 0 {
		width = defaultViewportWidth
	}
	if height <= 0 {
		height = defaultViewportHeight
	}
	if settle <= 0 {
		settle = 800 * time.Millisecond
	}

	page, err := content.LoadWithOptions(ctx, targetURL, content.Options{
		ViewportWidth:  float64(width),
		ViewportHeight: float64(height),
		Settle:         settle,
		DarkMode:       opt.DarkMode,
	})
	if err != nil {
		return nil, fmt.Errorf("webref: purego load %s: %w", targetURL, err)
	}
	defer page.Close()

	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	page.RenderViewport(dst, 1, nil)
	root := page.LayoutBox(float64(width), nil)

	var hops []NetHop
	for _, entry := range page.Network {
		hops = append(hops, NetHop{
			Method:  entry.Method,
			URL:     entry.URL,
			Status:  entry.Status,
			Origin:  entry.Origin,
			Referer: entry.Referer,
		})
	}

	return &PureGoCapture{
		URL:    page.URL,
		Width:  width,
		Height: height,
		Boxes:  layoutBoxToDOMBox(root, ""),
		Net:    NetTrace{Name: "purego", Hops: hops},
		Image:  dst,
	}, nil
}

// FlattenDOMBoxes returns a pre-order slice of all boxes in root for PixDiff.
func FlattenDOMBoxes(root *DOMBox) []DOMBox {
	if root == nil {
		return nil
	}
	var out []DOMBox
	var walk func(n *DOMBox)
	walk = func(n *DOMBox) {
		if n == nil {
			return
		}
		out = append(out, DOMBox{Path: n.Path, Rect: n.Rect})
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	return out
}

func layoutBoxToDOMBox(b *layout.Box, parentPath string) *DOMBox {
	if b == nil {
		return nil
	}
	seg := domNodeSegment(b.Node)
	if seg == "" {
		// Anonymous box: lift children into parent.
		if len(b.Children) == 1 {
			return layoutBoxToDOMBox(b.Children[0], parentPath)
		}
		return nil
	}
	path := seg
	if parentPath != "" {
		path = parentPath + " > " + seg
	}
	out := &DOMBox{
		Path:          path,
		Rect:          Rect{X: b.X, Y: b.Y, W: b.W, H: b.H},
		ComputedStyle: styleToMap(b.Style),
	}
	for _, c := range b.Children {
		if c == nil {
			continue
		}
		if c.Node == nil {
			for _, gc := range c.Children {
				if child := layoutBoxToDOMBox(gc, path); child != nil {
					out.Children = append(out.Children, child)
				}
			}
			continue
		}
		if child := layoutBoxToDOMBox(c, path); child != nil {
			out.Children = append(out.Children, child)
		}
	}
	return out
}

func domNodeSegment(n *dom.Node) string {
	if n == nil || n.Type != dom.TypeElement {
		return ""
	}
	var b strings.Builder
	b.WriteString(strings.ToLower(n.Tag))
	if id := strings.TrimSpace(n.Get("id")); id != "" {
		b.WriteByte('#')
		b.WriteString(id)
	}
	if cls := strings.TrimSpace(n.Get("class")); cls != "" {
		fields := strings.Fields(cls)
		if len(fields) > 0 {
			b.WriteByte('.')
			b.WriteString(strings.Join(fields, "."))
		}
	}
	return b.String()
}

func styleToMap(s *css.Style) map[string]string {
	if s == nil {
		return nil
	}
	bg := "rgba(0, 0, 0, 0)"
	if s.HasBG {
		bg = formatCSSColor(s.Background)
	}
	pos := s.Position
	if pos == "" {
		pos = "static"
	}
	disp := s.Display
	if disp == "" {
		disp = "block"
	}
	return map[string]string{
		"display":          disp,
		"position":         pos,
		"color":            formatCSSColor(s.Color),
		"background-color": bg,
		"font-size":        fmt.Sprintf("%gpx", s.FontSize),
	}
}

func formatCSSColor(c color.NRGBA) string {
	if c.A == 255 {
		return fmt.Sprintf("rgb(%d, %d, %d)", c.R, c.G, c.B)
	}
	if c.A == 0 {
		return "rgba(0, 0, 0, 0)"
	}
	return fmt.Sprintf("rgba(%d, %d, %d, %.3g)", c.R, c.G, c.B, float64(c.A)/255.0)
}

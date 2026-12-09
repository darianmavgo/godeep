package paint

import (
	"image"
	"image/color"
	"testing"

	"godeep/pkg/gdl"
	"godeep/pkg/gdl/layout"
)

const ws = `@doc "ws";
bar: row { height: 20px; background: var(--bg); border-bottom: 1px; border-color: #111;
  ws: list { bind: signal(workspaces); item: "pill";
    pill: row { width: 20px; radius: 4px;
      :occupied { background: #333; }
      :active { background: #7aa2f7; }
      :hover { background: #555; }
      label: text { bind: item.label; color: #888; :active { color: #000; } }
    }
  }
}`

func ops(t *testing.T, hover string) []Op {
	t.Helper()
	d, err := gdl.Parse(ws)
	if err != nil {
		t.Fatal(err)
	}
	rows := []map[string]string{{"label": "1", "active": "true", "occupied": "true"}, {"label": "2", "occupied": "true"}, {"label": "3"}} // 1: active wins over occupied
	root := gdl.Expand(d.Root, func(*gdl.Node) []map[string]string { return rows })
	vars := map[string]string{"bg": "#1a1b26"}
	b := layout.Layout(&gdl.Doc{Name: d.Name, Root: root}, image.Rect(0, 0, 100, 20), layout.Env{
		Vars:    vars,
		Measure: func(string, bool, float64, string) (float64, float64) { return 8, 16 },
		Text:    func(n *gdl.Node) string { return gdl.Text(n, gdl.Values{}) },
	})
	return Paint(b, Env{Vars: vars, Hover: hover})
}

func find(list []Op, node string, k Kind) *Op {
	for i := range list {
		if list[i].Node == node && list[i].Kind == k {
			return &list[i]
		}
	}
	return nil
}

func TestStates(t *testing.T) {
	list := ops(t, "")
	if o := find(list, "bar", Fill); o == nil || o.Color != (color.NRGBA{0x1a, 0x1b, 0x26, 0xff}) || o.Rect != image.Rect(0, 0, 100, 20) {
		t.Fatalf("bar background %+v", o)
	}
	if o := list[1]; o.Node != "bar" || o.Rect != image.Rect(0, 19, 100, 20) {
		t.Fatalf("border-bottom %+v", o)
	}
	if o := find(list, "pill.0", Fill); o == nil || o.Color != (color.NRGBA{0x7a, 0xa2, 0xf7, 0xff}) || o.Radius != 4 || o.Rect != image.Rect(0, 0, 20, 20) {
		t.Fatalf("active pill %+v", o)
	}
	if o := find(list, "pill.1", Fill); o == nil || o.Color != (color.NRGBA{0x33, 0x33, 0x33, 0xff}) {
		t.Fatalf("occupied pill %+v", o)
	}
	if o := find(list, "pill.2", Fill); o != nil {
		t.Fatalf("empty pill has a background %+v", o)
	}
	if o := find(list, "label.0", Text); o == nil || o.Text != "1" || o.Color != (color.NRGBA{0, 0, 0, 0xff}) {
		t.Fatalf("active label %+v", o)
	}
	if o := find(list, "label.2", Text); o == nil || o.Text != "3" || o.Color != (color.NRGBA{0x88, 0x88, 0x88, 0xff}) {
		t.Fatalf("plain label %+v", o)
	}
	// Hovering the label hovers its pill: :hover is after :active in States, so it wins.
	list = ops(t, "label.2")
	if o := find(list, "pill.2", Fill); o == nil || o.Color != (color.NRGBA{0x55, 0x55, 0x55, 0xff}) {
		t.Fatalf("hovered pill %+v", o)
	}
}

func TestOpacityAndBorder(t *testing.T) {
	d, err := gdl.Parse(`@doc "d"; s: stack { opacity: 0.5;
  a: box { background: #ffffff; border: 2px; border-color: #ff0000; radius: 6px; }
  b: box { border: 1px; border-color: #00ff00; }
  c: box { visible: no; background: #fff; }
}`)
	if err != nil {
		t.Fatal(err)
	}
	list := Paint(layout.Layout(d, image.Rect(0, 0, 10, 10), layout.Env{}), Env{})
	if len(list) != 6 {
		t.Fatalf("%d ops: %+v", len(list), list)
	}
	if list[0].Color.A != 0x80 || list[0].Radius != 6 || list[1].Rect != image.Rect(2, 2, 8, 8) || list[1].Radius != 4 {
		t.Fatalf("bordered box %+v %+v", list[0], list[1])
	}
	for _, o := range list[2:] {
		if o.Node != "b" || o.Color != (color.NRGBA{0, 0xff, 0, 0x80}) {
			t.Fatalf("frame op %+v", o)
		}
	}
}

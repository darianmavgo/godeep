package cap3d

import (
	"context"
	"testing"

	"godeep/kernel/font"
)

func TestLoadEmbeddedAndRender(t *testing.T) {
	m, err := LoadEmbedded(context.Background())
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	if len(m.Nodes) < 40 {
		t.Fatalf("expected >=40 capability nodes from SQLite, got %d", len(m.Nodes))
	}
	if len(m.Edges) < 20 {
		t.Fatalf("expected >=20 edges from SQLite, got %d", len(m.Edges))
	}
	if m.FrontierZ <= 0 {
		t.Fatalf("expected positive Z verified frontier, got %v", m.FrontierZ)
	}

	const w, h = 480, 300
	pix := make([]byte, w*h*4)
	r := NewRenderer(w, h)
	face, err := font.UI(14)
	if err != nil {
		t.Fatalf("font.UI: %v", err)
	}
	r.RenderFrame(pix, w*4, m, DefaultCamera(), 1.25, HUD{
		Backend:   "Apple M1 Pro AGX G13S",
		Preset:    "ISO",
		FPS:       60.0,
		AGXStamp:  0x500,
		AGXActive: true,
		ShowTorus: true,
		AutoOrbit: true,
		NodeCount: len(m.Nodes),
		EdgeCount: len(m.Edges),
	}, face, true)

	nonBg := 0
	for i := 0; i < len(pix); i += 4 {
		if pix[i] != 0x1b || pix[i+1] != 0x12 || pix[i+2] != 0x0f {
			nonBg++
		}
	}
	if nonBg < 1000 {
		t.Fatalf("expected rendered 3D scene pixels, got only %d non-background pixels", nonBg)
	}
}

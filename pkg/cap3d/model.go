// Package cap3d loads the SQLite-backed GoDeep 3D Capability Graph
// (docs/capability3d/godeep_capability_3d.sqlite) and renders it in 3D with a
// Z-buffered Blinn-Phong Torus-Knot + particle showcase onto any BGRA8 pixel
// buffer (backed by an Apple M1 Pro AGX GPU FrameBuffer or a CPU gpu.Surface).
package cap3d

import (
	"context"
	"fmt"
	"image/color"

	"github.com/ncruces/go-sqlite3"

	cap3dassets "godeep/docs/capability3d"
	"godeep/fs/memfs"
	"godeep/pkg/sqlvfs"
)

// Node is one milestone from v_opengl_nodes.
type Node struct {
	ID         string
	Axis       string
	Name       string
	ShortLabel string
	Status     string
	Pct        float64
	X, Y, Z    float64
	Color      color.RGBA
}

// Edge is one dependency or trajectory arc from v_opengl_edges.
type Edge struct {
	FromID, ToID     string
	FromAxis, ToAxis string
	Relation         string
	X1, Y1, Z1       float64
	X2, Y2, Z2       float64
}

// AxisSummary holds one row from v_axis_summary.
type AxisSummary struct {
	Axis        string
	Total       int
	Verified    int
	Implemented int
	VerifiedPct float64
	BuiltPct    float64
}

// Model is the 3D capability dataset read directly from SQLite.
type Model struct {
	Nodes     []Node
	Edges     []Edge
	Summaries []AxisSummary
	FrontierX float64
	FrontierY float64
	FrontierZ float64
}

// LoadEmbedded opens the embedded docs/capability3d/godeep_capability_3d.sqlite
// database using GoDeep's pure-Go SQLite engine and returns the 3D model.
func LoadEmbedded(ctx context.Context) (*Model, error) {
	return LoadBytes(ctx, cap3dassets.SQLite)
}

// LoadBytes opens raw SQLite database bytes in-memory via pkg/sqlvfs and loads
// the 3D capability graph views.
func LoadBytes(_ context.Context, data []byte) (*Model, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("cap3d: empty SQLite database")
	}
	mfs := memfs.New("cap3d")
	if err := mfs.WriteFile("cap3d.sqlite", data); err != nil {
		return nil, fmt.Errorf("cap3d: stage db: %w", err)
	}
	sv, err := sqlvfs.Register(mfs)
	if err != nil {
		return nil, fmt.Errorf("cap3d: register sqlvfs: %w", err)
	}
	defer sv.Close()

	db, err := sqlite3.Open(sv.URI("cap3d.sqlite") + "&mode=ro")
	if err != nil {
		return nil, fmt.Errorf("cap3d: open sqlite: %w", err)
	}
	defer db.Close()

	m := &Model{}
	// Load nodes.
	st, _, err := db.Prepare(`
		SELECT id, axis, name, short_label, status, pct, x, y, z, r, g, b
		FROM v_opengl_nodes
		ORDER BY axis, sort_order`)
	if err != nil {
		return nil, fmt.Errorf("cap3d: query v_opengl_nodes: %w", err)
	}
	for st.Step() {
		r := clampByte(st.ColumnFloat(9) * 255)
		g := clampByte(st.ColumnFloat(10) * 255)
		b := clampByte(st.ColumnFloat(11) * 255)
		m.Nodes = append(m.Nodes, Node{
			ID:         st.ColumnText(0),
			Axis:       st.ColumnText(1),
			Name:       st.ColumnText(2),
			ShortLabel: st.ColumnText(3),
			Status:     st.ColumnText(4),
			Pct:        st.ColumnFloat(5),
			X:          st.ColumnFloat(6),
			Y:          st.ColumnFloat(7),
			Z:          st.ColumnFloat(8),
			Color:      color.RGBA{R: r, G: g, B: b, A: 255},
		})
	}
	if err := st.Err(); err != nil {
		st.Close()
		return nil, err
	}
	st.Close()

	// Load edges.
	st, _, err = db.Prepare(`
		SELECT from_id, to_id, from_axis, to_axis, relation, x1, y1, z1, x2, y2, z2
		FROM v_opengl_edges`)
	if err != nil {
		return nil, fmt.Errorf("cap3d: query v_opengl_edges: %w", err)
	}
	for st.Step() {
		m.Edges = append(m.Edges, Edge{
			FromID:   st.ColumnText(0),
			ToID:     st.ColumnText(1),
			FromAxis: st.ColumnText(2),
			ToAxis:   st.ColumnText(3),
			Relation: st.ColumnText(4),
			X1:       st.ColumnFloat(5),
			Y1:       st.ColumnFloat(6),
			Z1:       st.ColumnFloat(7),
			X2:       st.ColumnFloat(8),
			Y2:       st.ColumnFloat(9),
			Z2:       st.ColumnFloat(10),
		})
	}
	if err := st.Err(); err != nil {
		st.Close()
		return nil, err
	}
	st.Close()

	// Load axis summaries.
	st, _, err = db.Prepare(`
		SELECT axis, total_count, verified_count, implemented_count, verified_pct, built_pct
		FROM v_axis_summary
		ORDER BY axis`)
	if err != nil {
		return nil, fmt.Errorf("cap3d: query v_axis_summary: %w", err)
	}
	for st.Step() {
		s := AxisSummary{
			Axis:        st.ColumnText(0),
			Total:       st.ColumnInt(1),
			Verified:    st.ColumnInt(2),
			Implemented: st.ColumnInt(3),
			VerifiedPct: st.ColumnFloat(4),
			BuiltPct:    st.ColumnFloat(5),
		}
		m.Summaries = append(m.Summaries, s)
		switch s.Axis {
		case "X":
			m.FrontierX = s.VerifiedPct
		case "Y":
			m.FrontierY = s.VerifiedPct
		case "Z":
			m.FrontierZ = s.VerifiedPct
		}
	}
	if err := st.Err(); err != nil {
		st.Close()
		return nil, err
	}
	st.Close()
	return m, nil
}

func clampByte(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v + 0.5)
}

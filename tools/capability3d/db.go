package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ncruces/go-sqlite3"
)

const schemaSQL = `
PRAGMA journal_mode = DELETE;
PRAGMA foreign_keys = ON;

CREATE TABLE meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE tech_logos (
	key        TEXT PRIMARY KEY,
	label      TEXT NOT NULL,
	color_hex  TEXT NOT NULL,
	kind       TEXT NOT NULL CHECK (kind IN ('png', 'svg')),
	svg_markup TEXT NOT NULL,
	data_uri   TEXT NOT NULL
);

CREATE TABLE axes (
	code        TEXT PRIMARY KEY CHECK (code IN ('X', 'Y', 'Z')),
	name        TEXT NOT NULL,
	zero_label  TEXT NOT NULL,
	apex_label  TEXT NOT NULL,
	description TEXT NOT NULL
);

CREATE TABLE milestones (
	id           TEXT PRIMARY KEY,
	axis         TEXT NOT NULL CHECK (axis IN ('X', 'Y', 'Z', 'XYZ')),
	sort_order   INTEGER NOT NULL,
	pct          REAL NOT NULL CHECK (pct >= 0 AND pct <= 100),
	x            REAL NOT NULL CHECK (x >= 0 AND x <= 100),
	y            REAL NOT NULL CHECK (y >= 0 AND y <= 100),
	z            REAL NOT NULL CHECK (z >= 0 AND z <= 100),
	name         TEXT NOT NULL,
	short_label  TEXT NOT NULL,
	category     TEXT NOT NULL,
	status       TEXT NOT NULL CHECK (status IN ('native_verified', 'implemented', 'partial', 'planned')),
	package      TEXT NOT NULL,
	spec_or_mime TEXT NOT NULL,
	evidence     TEXT NOT NULL,
	notes        TEXT NOT NULL,
	logo_key     TEXT NOT NULL REFERENCES tech_logos(key)
);

CREATE TABLE dependencies (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	from_id  TEXT NOT NULL REFERENCES milestones(id) ON DELETE CASCADE,
	to_id    TEXT NOT NULL REFERENCES milestones(id) ON DELETE CASCADE,
	relation TEXT NOT NULL CHECK (relation IN ('requires', 'enables', 'progression'))
);

CREATE TABLE excluded_protocols (
	id          TEXT PRIMARY KEY,
	name        TEXT NOT NULL,
	category    TEXT NOT NULL,
	risk        TEXT NOT NULL,
	replacement TEXT NOT NULL,
	logo_key    TEXT NOT NULL REFERENCES tech_logos(key),
	sort_order  INTEGER NOT NULL
);

CREATE INDEX idx_milestones_axis_order ON milestones (axis, sort_order);
CREATE INDEX idx_dependencies_from_to ON dependencies (from_id, to_id);

CREATE VIEW v_axis_summary AS
SELECT
	axis,
	COUNT(*) AS total_count,
	SUM(CASE WHEN status = 'native_verified' THEN 1 ELSE 0 END) AS verified_count,
	SUM(CASE WHEN status = 'implemented' THEN 1 ELSE 0 END) AS implemented_count,
	SUM(CASE WHEN status = 'partial' THEN 1 ELSE 0 END) AS partial_count,
	SUM(CASE WHEN status = 'planned' THEN 1 ELSE 0 END) AS planned_count,
	ROUND(COALESCE(MAX(CASE WHEN status = 'native_verified' THEN pct END), 0), 1) AS verified_pct,
	ROUND(COALESCE(MAX(CASE WHEN status IN ('native_verified', 'implemented', 'partial') THEN pct END), 0), 1) AS built_pct
FROM milestones
WHERE axis IN ('X', 'Y', 'Z')
GROUP BY axis
ORDER BY axis;

CREATE VIEW v_opengl_nodes AS
SELECT
	id,
	axis,
	sort_order,
	pct,
	x,
	y,
	z,
	name,
	short_label,
	category,
	status,
	package,
	spec_or_mime,
	evidence,
	notes,
	logo_key,
	CASE status
		WHEN 'native_verified' THEN 0.24
		WHEN 'implemented'     THEN 0.18
		WHEN 'partial'         THEN 0.88
		ELSE 0.45
	END AS r,
	CASE status
		WHEN 'native_verified' THEN 0.86
		WHEN 'implemented'     THEN 0.72
		WHEN 'partial'         THEN 0.68
		ELSE 0.50
	END AS g,
	CASE status
		WHEN 'native_verified' THEN 0.58
		WHEN 'implemented'     THEN 0.96
		WHEN 'partial'         THEN 0.28
		ELSE 0.62
	END AS b
FROM milestones
UNION ALL
SELECT
	id,
	'EXCLUDED' AS axis,
	sort_order,
	0.0 AS pct,
	ROUND(8.0 + (sort_order - 1) * 12.2, 2) AS x,
	-14.0 AS y,
	0.0 AS z,
	name || ' (EXCLUDED)' AS name,
	name AS short_label,
	category,
	'excluded_insecure' AS status,
	'deliberately omitted' AS package,
	risk AS spec_or_mime,
	'Replaced by ' || replacement AS evidence,
	'Insecure protocol excluded from GoDeep Y-axis: ' || risk AS notes,
	logo_key,
	0.94 AS r,
	0.32 AS g,
	0.38 AS b
FROM excluded_protocols;

CREATE VIEW v_opengl_edges AS
SELECT
	d.id,
	d.from_id,
	d.to_id,
	d.relation,
	f.axis AS from_axis,
	t.axis AS to_axis,
	f.x AS x1,
	f.y AS y1,
	f.z AS z1,
	t.x AS x2,
	t.y AS y2,
	t.z AS z2
FROM dependencies d
JOIN milestones f ON f.id = d.from_id
JOIN milestones t ON t.id = d.to_id
ORDER BY d.id;
`

const (
	nodesQuerySQL = `SELECT id, axis, sort_order, pct, x, y, z, name, short_label, category, status, package, spec_or_mime, evidence, notes, logo_key, r, g, b FROM v_opengl_nodes ORDER BY CASE axis WHEN 'Z' THEN 1 WHEN 'Y' THEN 2 WHEN 'X' THEN 3 WHEN 'XYZ' THEN 4 ELSE 5 END, sort_order`
	edgesQuerySQL = `SELECT id, from_id, to_id, relation, from_axis, to_axis, x1, y1, z1, x2, y2, z2 FROM v_opengl_edges ORDER BY id`
	summarySQL    = `SELECT axis, total_count, verified_count, implemented_count, partial_count, planned_count, verified_pct, built_pct FROM v_axis_summary ORDER BY axis`
)

// BuildDatabase creates (or replaces) the SQLite database at dbPath and populates
// it with the normalized GoDeep 3D capability dataset, tech logos, and OpenGL SQL views.
func BuildDatabase(dbPath string) error {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(dbPath), err)
	}
	_ = os.Remove(dbPath)
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")

	db, err := sqlite3.Open(dbPath)
	if err != nil {
		return fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	defer db.Close()

	if err := db.Exec(schemaSQL); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}
	if err := db.Exec(`BEGIN IMMEDIATE`); err != nil {
		return fmt.Errorf("begin: %w", err)
	}

	if err := insertAll(db); err != nil {
		_ = db.Exec(`ROLLBACK`)
		return err
	}
	if err := db.Exec(`COMMIT`); err != nil {
		_ = db.Exec(`ROLLBACK`)
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func insertAll(db *sqlite3.Conn) error {
	now := time.Now().UTC().Format(time.RFC3339)

	metaStmt, _, err := db.Prepare(`INSERT INTO meta (key, value) VALUES (?, ?)`)
	if err != nil {
		return err
	}
	for _, kv := range [][2]string{
		{"generated_at", now},
		{"project", "godeep"},
		{"schema_version", "2"},
	} {
		metaStmt.BindText(1, kv[0])
		metaStmt.BindText(2, kv[1])
		if err := metaStmt.Exec(); err != nil {
			metaStmt.Close()
			return fmt.Errorf("insert meta %s: %w", kv[0], err)
		}
		metaStmt.Reset()
	}
	if err := metaStmt.Close(); err != nil {
		return err
	}

	logoStmt, _, err := db.Prepare(`INSERT INTO tech_logos (key, label, color_hex, kind, svg_markup, data_uri) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	for _, lg := range canonicalLogos() {
		logoStmt.BindText(1, lg.Key)
		logoStmt.BindText(2, lg.Label)
		logoStmt.BindText(3, lg.ColorHex)
		logoStmt.BindText(4, lg.Kind)
		logoStmt.BindText(5, lg.SVGMarkup)
		logoStmt.BindText(6, lg.DataURI)
		if err := logoStmt.Exec(); err != nil {
			logoStmt.Close()
			return fmt.Errorf("insert logo %s: %w", lg.Key, err)
		}
		logoStmt.Reset()
	}
	if err := logoStmt.Close(); err != nil {
		return err
	}

	axStmt, _, err := db.Prepare(`INSERT INTO axes (code, name, zero_label, apex_label, description) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	for _, a := range canonicalAxes() {
		axStmt.BindText(1, a.Code)
		axStmt.BindText(2, a.Name)
		axStmt.BindText(3, a.ZeroLabel)
		axStmt.BindText(4, a.ApexLabel)
		axStmt.BindText(5, a.Description)
		if err := axStmt.Exec(); err != nil {
			axStmt.Close()
			return fmt.Errorf("insert axis %s: %w", a.Code, err)
		}
		axStmt.Reset()
	}
	if err := axStmt.Close(); err != nil {
		return err
	}

	msStmt, _, err := db.Prepare(`INSERT INTO milestones (id, axis, sort_order, pct, x, y, z, name, short_label, category, status, package, spec_or_mime, evidence, notes, logo_key) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	for _, m := range canonicalMilestones() {
		msStmt.BindText(1, m.ID)
		msStmt.BindText(2, m.Axis)
		msStmt.BindInt(3, m.SortOrder)
		msStmt.BindFloat(4, m.Pct)
		msStmt.BindFloat(5, m.X)
		msStmt.BindFloat(6, m.Y)
		msStmt.BindFloat(7, m.Z)
		msStmt.BindText(8, m.Name)
		msStmt.BindText(9, m.ShortLabel)
		msStmt.BindText(10, m.Category)
		msStmt.BindText(11, m.Status)
		msStmt.BindText(12, m.Package)
		msStmt.BindText(13, m.SpecOrMIME)
		msStmt.BindText(14, m.Evidence)
		msStmt.BindText(15, m.Notes)
		msStmt.BindText(16, m.LogoKey)
		if err := msStmt.Exec(); err != nil {
			msStmt.Close()
			return fmt.Errorf("insert milestone %s: %w", m.ID, err)
		}
		msStmt.Reset()
	}
	if err := msStmt.Close(); err != nil {
		return err
	}

	depStmt, _, err := db.Prepare(`INSERT INTO dependencies (from_id, to_id, relation) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	for _, d := range canonicalDependencies() {
		depStmt.BindText(1, d.FromID)
		depStmt.BindText(2, d.ToID)
		depStmt.BindText(3, d.Relation)
		if err := depStmt.Exec(); err != nil {
			depStmt.Close()
			return fmt.Errorf("insert dep %s->%s: %w", d.FromID, d.ToID, err)
		}
		depStmt.Reset()
	}
	if err := depStmt.Close(); err != nil {
		return err
	}

	exStmt, _, err := db.Prepare(`INSERT INTO excluded_protocols (id, name, category, risk, replacement, logo_key, sort_order) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	for _, ex := range canonicalExcludedProtocols() {
		exStmt.BindText(1, ex.ID)
		exStmt.BindText(2, ex.Name)
		exStmt.BindText(3, ex.Category)
		exStmt.BindText(4, ex.Risk)
		exStmt.BindText(5, ex.Replacement)
		exStmt.BindText(6, ex.LogoKey)
		exStmt.BindInt(7, ex.SortOrder)
		if err := exStmt.Exec(); err != nil {
			exStmt.Close()
			return fmt.Errorf("insert excluded %s: %w", ex.ID, err)
		}
		exStmt.Reset()
	}
	return exStmt.Close()
}

// LoadFromSQLite queries the SQLite database views and returns a complete ModelData
// ready to feed OpenGL, WebGL, and 3D-projected SVG renderers.
func LoadFromSQLite(dbPath string) (*ModelData, error) {
	db, err := sqlite3.OpenFlags(dbPath, sqlite3.OPEN_READONLY)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	defer db.Close()

	out := &ModelData{
		DatabasePath: filepath.ToSlash(dbPath),
		SQLSnippets: SQLSnippets{
			Schema:      schemaSQL,
			NodesQuery:  nodesQuerySQL,
			EdgesQuery:  edgesQuerySQL,
			SummaryView: summarySQL,
		},
	}

	if st, _, err := db.Prepare(`SELECT value FROM meta WHERE key = 'generated_at'`); err == nil {
		if st.Step() {
			out.GeneratedAt = st.ColumnText(0)
		}
		_ = st.Close()
	}

	if err := queryAxes(db, out); err != nil {
		return nil, err
	}
	if err := querySummaries(db, out); err != nil {
		return nil, err
	}
	if err := queryLogos(db, out); err != nil {
		return nil, err
	}
	if err := queryNodes(db, out); err != nil {
		return nil, err
	}
	if err := queryEdges(db, out); err != nil {
		return nil, err
	}
	if err := queryExcluded(db, out); err != nil {
		return nil, err
	}

	for _, s := range out.Summaries {
		switch s.Axis {
		case "X":
			out.VerifiedFrontier.X = s.VerifiedPct
			out.BuiltHorizon.X = s.BuiltPct
		case "Y":
			out.VerifiedFrontier.Y = s.VerifiedPct
			out.BuiltHorizon.Y = s.BuiltPct
		case "Z":
			out.VerifiedFrontier.Z = s.VerifiedPct
			out.BuiltHorizon.Z = s.BuiltPct
		}
	}
	for _, n := range out.Milestones {
		if n.ID == "v05_current_frontier" {
			out.VerifiedFrontier = FrontierBox{X: n.X, Y: n.Y, Z: n.Z}
		}
	}

	return out, nil
}

func queryAxes(db *sqlite3.Conn, out *ModelData) error {
	st, _, err := db.Prepare(`SELECT code, name, zero_label, apex_label, description FROM axes ORDER BY code`)
	if err != nil {
		return err
	}
	defer st.Close()
	for st.Step() {
		out.Axes = append(out.Axes, Axis{
			Code:        st.ColumnText(0),
			Name:        st.ColumnText(1),
			ZeroLabel:   st.ColumnText(2),
			ApexLabel:   st.ColumnText(3),
			Description: st.ColumnText(4),
		})
	}
	return st.Err()
}

func querySummaries(db *sqlite3.Conn, out *ModelData) error {
	st, _, err := db.Prepare(summarySQL)
	if err != nil {
		return err
	}
	defer st.Close()
	for st.Step() {
		out.Summaries = append(out.Summaries, AxisSummary{
			Axis:             st.ColumnText(0),
			TotalCount:       st.ColumnInt(1),
			VerifiedCount:    st.ColumnInt(2),
			ImplementedCount: st.ColumnInt(3),
			PartialCount:     st.ColumnInt(4),
			PlannedCount:     st.ColumnInt(5),
			VerifiedPct:      st.ColumnFloat(6),
			BuiltPct:         st.ColumnFloat(7),
		})
	}
	return st.Err()
}

func queryLogos(db *sqlite3.Conn, out *ModelData) error {
	st, _, err := db.Prepare(`SELECT key, label, color_hex, kind, svg_markup, data_uri FROM tech_logos ORDER BY key`)
	if err != nil {
		return err
	}
	defer st.Close()
	for st.Step() {
		out.Logos = append(out.Logos, TechLogo{
			Key:       st.ColumnText(0),
			Label:     st.ColumnText(1),
			ColorHex:  st.ColumnText(2),
			Kind:      st.ColumnText(3),
			SVGMarkup: st.ColumnText(4),
			DataURI:   st.ColumnText(5),
		})
	}
	return st.Err()
}

func queryNodes(db *sqlite3.Conn, out *ModelData) error {
	st, _, err := db.Prepare(nodesQuerySQL)
	if err != nil {
		return err
	}
	defer st.Close()
	for st.Step() {
		out.Milestones = append(out.Milestones, Milestone{
			ID:         st.ColumnText(0),
			Axis:       st.ColumnText(1),
			SortOrder:  st.ColumnInt(2),
			Pct:        st.ColumnFloat(3),
			X:          st.ColumnFloat(4),
			Y:          st.ColumnFloat(5),
			Z:          st.ColumnFloat(6),
			Name:       st.ColumnText(7),
			ShortLabel: st.ColumnText(8),
			Category:   st.ColumnText(9),
			Status:     st.ColumnText(10),
			Package:    st.ColumnText(11),
			SpecOrMIME: st.ColumnText(12),
			Evidence:   st.ColumnText(13),
			Notes:      st.ColumnText(14),
			LogoKey:    st.ColumnText(15),
			R:          float32(st.ColumnFloat(16)),
			G:          float32(st.ColumnFloat(17)),
			B:          float32(st.ColumnFloat(18)),
		})
	}
	return st.Err()
}

func queryEdges(db *sqlite3.Conn, out *ModelData) error {
	st, _, err := db.Prepare(edgesQuerySQL)
	if err != nil {
		return err
	}
	defer st.Close()
	for st.Step() {
		out.Edges = append(out.Edges, Dependency{
			ID:       st.ColumnInt64(0),
			FromID:   st.ColumnText(1),
			ToID:     st.ColumnText(2),
			Relation: st.ColumnText(3),
			FromAxis: st.ColumnText(4),
			ToAxis:   st.ColumnText(5),
			X1:       st.ColumnFloat(6),
			Y1:       st.ColumnFloat(7),
			Z1:       st.ColumnFloat(8),
			X2:       st.ColumnFloat(9),
			Y2:       st.ColumnFloat(10),
			Z2:       st.ColumnFloat(11),
		})
	}
	return st.Err()
}

func queryExcluded(db *sqlite3.Conn, out *ModelData) error {
	st, _, err := db.Prepare(`SELECT id, name, category, risk, replacement, logo_key, sort_order FROM excluded_protocols ORDER BY sort_order`)
	if err != nil {
		return err
	}
	defer st.Close()
	for st.Step() {
		out.ExcludedProtocols = append(out.ExcludedProtocols, ExcludedProtocol{
			ID:          st.ColumnText(0),
			Name:        st.ColumnText(1),
			Category:    st.ColumnText(2),
			Risk:        st.ColumnText(3),
			Replacement: st.ColumnText(4),
			LogoKey:     st.ColumnText(5),
			SortOrder:   st.ColumnInt(6),
		})
	}
	return st.Err()
}

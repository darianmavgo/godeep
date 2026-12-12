// Package doctree projects a config document (JSON, YAML, TOML, XML, INI,
// and the flat CSV and TXT, see flat.go) into SQLite tables, for
// settings.ImportDocument.
//
// The root becomes one table named by the prefix (doc_app), holding one row
// of the root's scalar values. A nested object or list under key K becomes
// table PREFIX_K (doc_app_servers): a list of objects is one row per
// element, a list of scalars is one column named value, and a nested object
// is one row. Deeper levels repeat the rule (doc_app_servers_tls). Every
// column is TEXT; null stays NULL. Keys are sorted, so the column order and
// the SQL are the same on every run.
//
// It is pure logic on bytes: no files, no database. The SQL it writes is
// what mksqlite's sink package runs (common.StreamConverter).
package doctree

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/darianmavgo/mksqlite/converters/common"
	"gopkg.in/yaml.v3"
)

// Formats are the document formats Open reads. Parse reads all but csv
// and txt, which are flat (flat.go).
var Formats = []string{"csv", "ini", "json", "toml", "txt", "xml", "yaml"}

// Table is one projected table. A nil value in Rows is SQL NULL.
type Table struct {
	Name string
	Cols []string
	Rows [][]*string
}

// Doc is a parsed document's tables. It implements mksqlite's
// common.RowProvider and common.StreamConverter.
type Doc struct {
	Tables []Table
}

var (
	_ common.RowProvider     = (*Doc)(nil)
	_ common.StreamConverter = (*Doc)(nil)
)

// Open parses data in format and projects it under prefix.
func Open(format string, data []byte, prefix string) (*Doc, error) {
	if d, ok, err := openFlat(format, data, prefix); ok {
		return d, err
	}
	root, err := Parse(format, data)
	if err != nil {
		return nil, err
	}
	return Project(prefix, root), nil
}

// Parse reads data in format into a tree of map[string]any, []any, string
// and nil.
func Parse(format string, data []byte) (any, error) {
	switch format {
	case "json":
		return parseJSON(data)
	case "yaml":
		var v any
		if err := yaml.Unmarshal(data, &v); err != nil {
			return nil, fmt.Errorf("doctree: yaml: %w", err)
		}
		return normalize(v), nil
	case "toml":
		var v map[string]any
		if err := toml.Unmarshal(data, &v); err != nil {
			return nil, fmt.Errorf("doctree: toml: %w", err)
		}
		return normalize(v), nil
	case "xml":
		return parseXML(data)
	case "ini":
		return parseINI(data), nil
	}
	return nil, fmt.Errorf("doctree: unknown format %q", format)
}

func parseJSON(data []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("doctree: json: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("doctree: json: data after the document")
	}
	return normalize(v), nil
}

// normalize turns every decoder's types into map[string]any, []any, string
// and nil.
func normalize(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[k] = normalize(e)
		}
		return m
	case map[any]any:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[fmt.Sprint(k)] = normalize(e)
		}
		return m
	case []map[string]any:
		l := make([]any, len(x))
		for i, e := range x {
			l[i] = normalize(e)
		}
		return l
	case []any:
		l := make([]any, len(x))
		for i, e := range x {
			l[i] = normalize(e)
		}
		return l
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case time.Time:
		return x.Format(time.RFC3339Nano)
	}
	return fmt.Sprint(v)
}

// parseXML returns the root element's content. An element with only text
// is a string; one with children or attributes is a map (attributes keep
// their names); a name repeated among siblings is a list.
func parseXML(data []byte) (any, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return map[string]any{}, nil
		}
		if err != nil {
			return nil, fmt.Errorf("doctree: xml: %w", err)
		}
		if start, ok := tok.(xml.StartElement); ok {
			v, err := xmlElement(d, start)
			if err != nil {
				return nil, fmt.Errorf("doctree: xml: %w", err)
			}
			return v, nil
		}
	}
}

func xmlElement(d *xml.Decoder, start xml.StartElement) (any, error) {
	m := map[string]any{}
	for _, a := range start.Attr {
		m[a.Name.Local] = a.Value
	}
	var text strings.Builder
	children := false
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			children = true
			v, err := xmlElement(d, t)
			if err != nil {
				return nil, err
			}
			k := t.Name.Local
			switch old := m[k].(type) {
			case nil:
				if _, set := m[k]; set {
					m[k] = []any{nil, v}
				} else {
					m[k] = v
				}
			case []any:
				m[k] = append(old, v)
			default:
				m[k] = []any{old, v}
			}
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			s := strings.TrimSpace(text.String())
			if !children && len(start.Attr) == 0 {
				return s, nil
			}
			if s != "" {
				m["text"] = s
			}
			return m, nil
		}
	}
}

// parseINI reads key = value (or key: value) lines. Keys before the first
// [section] are the root's; each section is a nested object. Lines starting
// with ; or # are comments. Quotes around a value are removed.
func parseINI(data []byte) any {
	root := map[string]any{}
	cur := root
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == ';' || line[0] == '#' {
			continue
		}
		if line[0] == '[' && strings.HasSuffix(line, "]") {
			name := strings.TrimSpace(line[1 : len(line)-1])
			sec, ok := root[name].(map[string]any)
			if !ok {
				sec = map[string]any{}
				root[name] = sec
			}
			cur = sec
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if i := strings.IndexByte(line, ':'); i >= 0 && (!ok || i < len(k)) {
			k, v, ok = line[:i], line[i+1:], true
		}
		if !ok {
			cur[line] = nil
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		cur[strings.TrimSpace(k)] = v
	}
	return root
}

// Project turns a tree into tables, the root's named prefix.
func Project(prefix string, root any) *Doc {
	p := &projector{byName: map[string]*Table{}}
	p.value(prefix, root)
	d := &Doc{}
	for _, name := range p.order {
		if t := p.byName[name]; len(t.Cols) > 0 {
			d.Tables = append(d.Tables, *t)
		}
	}
	return d
}

type projector struct {
	order  []string
	byName map[string]*Table
}

func (p *projector) table(name string) *Table {
	t, ok := p.byName[name]
	if !ok {
		t = &Table{Name: name}
		p.byName[name] = t
		p.order = append(p.order, name)
	}
	return t
}

// value adds v's rows to table name.
func (p *projector) value(name string, v any) {
	switch x := v.(type) {
	case map[string]any:
		p.object(name, x)
	case []any:
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				p.object(name, m)
			} else if l, ok := e.([]any); ok {
				p.value(name, l)
			} else {
				p.row(name, []string{"value"}, []any{e})
			}
		}
	default:
		p.row(name, []string{"value"}, []any{v})
	}
}

// object adds one row of m's scalars to name, and m's nested values to
// child tables.
func (p *projector) object(name string, m map[string]any) {
	p.table(name) // the parent's table comes before its children's
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	ids := common.GenColumnNames(keys)
	var cols []string
	var vals []any
	for i, k := range keys {
		switch m[k].(type) {
		case map[string]any, []any:
			p.value(name+"_"+ids[i], m[k])
		default:
			cols = append(cols, ids[i])
			vals = append(vals, m[k])
		}
	}
	if len(cols) > 0 {
		p.row(name, cols, vals)
	}
}

// row appends one row, adding any column the table lacks. Earlier rows
// read NULL in a new column.
func (p *projector) row(name string, cols []string, vals []any) {
	t := p.table(name)
	idx := make(map[string]int, len(t.Cols))
	for i, c := range t.Cols {
		idx[c] = i
	}
	for _, c := range cols {
		if _, ok := idx[c]; !ok {
			idx[c] = len(t.Cols)
			t.Cols = append(t.Cols, c)
		}
	}
	r := make([]*string, len(t.Cols))
	for i, c := range cols {
		if s, ok := vals[i].(string); ok {
			r[idx[c]] = &s
		}
	}
	t.Rows = append(t.Rows, r)
}

func (d *Doc) find(name string) *Table {
	for i := range d.Tables {
		if d.Tables[i].Name == name {
			return &d.Tables[i]
		}
	}
	return nil
}

// GetTableNames implements common.RowProvider.
func (d *Doc) GetTableNames() []string {
	names := make([]string, len(d.Tables))
	for i, t := range d.Tables {
		names[i] = t.Name
	}
	return names
}

// GetHeaders implements common.RowProvider.
func (d *Doc) GetHeaders(table string) []string {
	if t := d.find(table); t != nil {
		return append([]string(nil), t.Cols...)
	}
	return nil
}

// GetColumnTypes implements common.RowProvider: every column is TEXT.
func (d *Doc) GetColumnTypes(table string) []string {
	t := d.find(table)
	if t == nil {
		return nil
	}
	types := make([]string, len(t.Cols))
	for i := range types {
		types[i] = "TEXT"
	}
	return types
}

// ScanRows implements common.RowProvider. Short rows are padded with NULL.
func (d *Doc) ScanRows(ctx context.Context, table string, yield func([]interface{}, error) error) error {
	t := d.find(table)
	if t == nil {
		return fmt.Errorf("doctree: no table %s", table)
	}
	for _, r := range t.Rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		row := make([]interface{}, len(t.Cols))
		for i := range t.Cols {
			if i < len(r) && r[i] != nil {
				row[i] = *r[i]
			}
		}
		if err := yield(row, nil); err != nil {
			return err
		}
	}
	return nil
}

// ConvertToSQL implements common.StreamConverter: one CREATE TABLE per
// table, then its INSERTs, each statement ended by ";\n".
func (d *Doc) ConvertToSQL(ctx context.Context, w io.Writer) error {
	var b strings.Builder
	for _, t := range d.Tables {
		if err := ctx.Err(); err != nil {
			return err
		}
		b.Reset()
		b.WriteString("CREATE TABLE " + t.Name + " (")
		for i, c := range t.Cols {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(c + " TEXT")
		}
		b.WriteString(");\n")
		cols := strings.Join(t.Cols, ", ")
		for _, r := range t.Rows {
			b.WriteString("INSERT INTO " + t.Name + " (" + cols + ") VALUES (")
			for i := range t.Cols {
				if i > 0 {
					b.WriteString(", ")
				}
				if i < len(r) && r[i] != nil {
					b.WriteString("'" + strings.ReplaceAll(*r[i], "'", "''") + "'")
				} else {
					b.WriteString("NULL")
				}
			}
			b.WriteString(");\n")
		}
		if _, err := io.WriteString(w, b.String()); err != nil {
			return err
		}
	}
	return nil
}

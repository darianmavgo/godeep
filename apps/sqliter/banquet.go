package sqliter

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Banquet is a Banquet URL (github.com/darianmavgo/banquet), the address
// dialect of sqlswift's bar: a dataset path, then a table, the columns to
// show, a sort and a slice, then conditions after `?`.
//
//	sample.db                              the dataset: its tables, the first one shown
//	sample.db/telemetry                    a table
//	sample.db/telemetry/-temperature       sorted by temperature, descending (all columns)
//	sample.db/telemetry/id,-temperature    id and temperature, sorted by temperature
//	sample.db/telemetry[100:200]           rows 100 to 199
//	sample.db/telemetry?device_id=3        a condition (=, !=, <, <=, >, >=)
//	sample.db/telemetry?where=a>1 OR b   a condition in SQL (Filter)
//
// Like sqlswift's BanquetParser it is written by hand against the
// standard, not linked (BanquetSwift.md, "Form 2"); it covers the path
// grammar above, not the embedded SQL forms.
type Banquet struct {
	Dataset  string   // the database file
	Table    string   // "": the dataset's first table
	Select   []string // nil: every column
	Sort     string   // "": the table's order
	Desc     bool
	Where    []Cond
	Filter   string // and this SQL expression
	Start    int    // the slice: rows [Start, End)
	End      int    // 0: Start + DefaultSlice
	HasSlice bool
}

// Cond is one condition after `?`.
type Cond struct {
	Col, Op, Val string
}

// DefaultSlice is how many rows a Banquet URL without a slice shows.
const DefaultSlice = 100

// datasetExts end a Banquet dataset path.
var datasetExts = []string{".sqlite3", ".sqlite", ".db"}

// IsFile reports whether path names a SQLite file (.db, .sqlite or .sqlite3).
func IsFile(path string) bool {
	s := strings.ToLower(path)
	for _, e := range datasetExts {
		if strings.HasSuffix(s, e) {
			return true
		}
	}
	return false
}

// ParseBanquet reads s as a Banquet URL. ok is false when s names no
// dataset (no path segment ends in .db, .sqlite or .sqlite3).
func ParseBanquet(s string) (b Banquet, ok bool) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "file://"))
	for strings.HasSuffix(s, ";") {
		s = strings.TrimSuffix(s, ";")
	}
	path, query, _ := strings.Cut(s, "?")
	segs := strings.Split(path, "/")
	ds := -1
	for i, seg := range segs {
		name, _, _ := strings.Cut(seg, "[")
		if IsFile(name) {
			ds = i
			break
		}
	}
	if ds < 0 {
		return Banquet{}, false
	}
	rest := segs[ds+1:]
	last := &segs[ds]
	if len(rest) > 0 {
		last = &rest[len(rest)-1]
	}
	// The slice closes the last segment ("t[0:25]", "t/a,b[0:25]") or is
	// a segment of its own ("t/[0:25]").
	if i := strings.LastIndex(*last, "["); i >= 0 && strings.HasSuffix(*last, "]") {
		if start, end, ok := parseSlice((*last)[i+1 : len(*last)-1]); ok {
			b.Start, b.End, b.HasSlice = start, end, true
		}
		*last = (*last)[:i]
	}
	b.Dataset = strings.Join(segs[:ds+1], "/")
	var parts []string
	for _, r := range rest {
		if r != "" {
			parts = append(parts, r)
		}
	}
	if len(parts) > 0 {
		b.Table = unescape(parts[0])
	}
	for _, p := range parts[min(1, len(parts)):] {
		b.addColumns(p)
	}
	b.addQuery(query)
	return b, true
}

// addColumns reads a column segment: plain names and +col/-col sort
// markers. A marker on its own sorts only; among plain names it is shown
// too, at its written place (sqlswift's rule, BanquetSwift.md).
func (b *Banquet) addColumns(seg string) {
	var cols []string
	plain := false
	for _, c := range strings.Split(seg, ",") {
		c = unescape(strings.TrimSpace(c))
		switch {
		case c == "" || c == "*":
		case c[0] == '-' || c[0] == '+':
			b.Sort, b.Desc = c[1:], c[0] == '-'
			cols = append(cols, c[1:])
		default:
			plain = true
			cols = append(cols, c)
		}
	}
	if plain {
		b.Select = append(b.Select, cols...)
	}
}

func (b *Banquet) addQuery(q string) {
	for _, kv := range strings.FieldsFunc(q, func(r rune) bool { return r == '&' }) {
		if col, val, ok := strings.Cut(kv, "="); ok && !strings.ContainsAny(col, "<>!") {
			switch strings.ToLower(col) {
			case "sort":
				b.Sort = unescape(val)
				continue
			case "where":
				b.Filter = unescape(val)
				continue
			case "order":
				b.Desc = strings.EqualFold(val, "desc")
				continue
			}
		}
		for _, op := range []string{"!=", "<=", ">=", "=", "<", ">"} {
			if col, val, ok := strings.Cut(kv, op); ok && col != "" {
				b.Where = append(b.Where, Cond{Col: unescape(col), Op: op, Val: unescape(val)})
				break
			}
		}
	}
}

func parseSlice(s string) (start, end int, ok bool) {
	a, z, found := strings.Cut(s, ":")
	if !found {
		return 0, 0, false
	}
	var err error
	if a = strings.TrimSpace(a); a != "" {
		if start, err = strconv.Atoi(a); err != nil || start < 0 {
			return 0, 0, false
		}
	}
	if z = strings.TrimSpace(z); z != "" {
		if end, err = strconv.Atoi(z); err != nil || end < start {
			return 0, 0, false
		}
	}
	return start, end, true
}

func unescape(s string) string {
	if u, err := url.PathUnescape(s); err == nil {
		return u
	}
	return s
}

// Limit is the slice's end: End, or Start + DefaultSlice.
func (b Banquet) Limit() int {
	if b.End > b.Start {
		return b.End
	}
	return b.Start + DefaultSlice
}

// String is b's canonical Banquet URL: what the bar shows for a grid.
func (b Banquet) String() string {
	var sb strings.Builder
	sb.WriteString(b.Dataset)
	if b.Table != "" {
		sb.WriteString("/" + escape(b.Table))
		switch {
		case len(b.Select) > 0:
			cols := make([]string, len(b.Select))
			for i, c := range b.Select {
				cols[i] = escape(c)
				if c == b.Sort {
					cols[i] = b.marker() + cols[i]
				}
			}
			sb.WriteString("/" + strings.Join(cols, ","))
		case b.Sort != "":
			sb.WriteString("/" + b.marker() + escape(b.Sort))
		}
		if b.HasSlice {
			fmt.Fprintf(&sb, "[%d:%d]", b.Start, b.Limit())
		}
	}
	sep := "?"
	for _, w := range b.Where {
		sb.WriteString(sep + escape(w.Col) + w.Op + escapeValue(w.Val))
		sep = "&"
	}
	if b.Filter != "" {
		sb.WriteString(sep + "where=" + escapeValue(b.Filter))
	}
	return sb.String()
}

func (b Banquet) marker() string {
	if b.Desc {
		return "-"
	}
	return "+"
}

func escape(s string) string {
	return strings.NewReplacer("%", "%25", "/", "%2F", ",", "%2C", "?", "%3F", "[", "%5B", " ", "%20").Replace(s)
}

// escapeValue escapes what is after an operator. A space is %20, as unescape
// takes a + for itself.
func escapeValue(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

// quoteIdent quotes a SQLite identifier.
func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// SQL is b's query on its table and the values to bind to it. Values are
// always bound, never spliced into the text.
func (b Banquet) SQL() (string, []string) {
	cols := "*"
	if len(b.Select) > 0 {
		q := make([]string, len(b.Select))
		for i, c := range b.Select {
			q[i] = quoteIdent(c)
		}
		cols = strings.Join(q, ", ")
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "SELECT %s FROM %s", cols, quoteIdent(b.Table))
	where, args := b.whereSQL()
	sb.WriteString(where)
	if b.Sort != "" {
		dir := "ASC"
		if b.Desc {
			dir = "DESC"
		}
		fmt.Fprintf(&sb, " ORDER BY %s %s", quoteIdent(b.Sort), dir)
	}
	fmt.Fprintf(&sb, " LIMIT %d OFFSET %d", b.Limit()-b.Start, b.Start)
	return sb.String(), args
}

func (b Banquet) whereSQL() (string, []string) {
	if len(b.Where) == 0 && b.Filter == "" {
		return "", nil
	}
	parts := make([]string, len(b.Where))
	args := make([]string, len(b.Where))
	for i, w := range b.Where {
		parts[i] = quoteIdent(w.Col) + " " + w.Op + " ?"
		args[i] = w.Val
	}
	if b.Filter != "" {
		parts = append(parts, "("+b.Filter+"\n)") // the line ends a comment in it
	}
	return " WHERE " + strings.Join(parts, " AND "), args
}

// SortedBy is b sorted by col: up, then down, then not at all.
func (b Banquet) SortedBy(col string) Banquet {
	switch {
	case b.Sort == col && !b.Desc:
		b.Desc = true
	case b.Sort == col:
		b.Sort, b.Desc = "", false
	default:
		b.Sort, b.Desc = col, false
	}
	return b
}

// Page is b's slice moved by d times its length.
func (b Banquet) Page(d int) Banquet {
	n := b.Limit() - b.Start
	b.Start = max(0, b.Start+d*n)
	b.End, b.HasSlice = b.Start+n, true
	return b
}

// Filtered is b with the SQL condition where instead of its own, from its first
// row on.
func (b Banquet) Filtered(where string) Banquet {
	b.Filter = strings.TrimSpace(where)
	if b.HasSlice {
		b.Start, b.End = 0, b.Limit()-b.Start
	}
	return b
}

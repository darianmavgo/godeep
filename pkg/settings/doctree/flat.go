package doctree

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strings"

	"github.com/darianmavgo/mksqlite/converters/common"
)

// The flat formats are one table named by the prefix, in the shapes
// mksqlite's csv and txt converters made: csv's first record names the
// columns and every later record is a row (short rows read NULL, extra
// fields are dropped); txt is one row per line in a column named content.
// As in the tree formats, every column is TEXT.

// openFlat projects csv or txt; ok is false for any other format.
func openFlat(format string, data []byte, prefix string) (doc *Doc, ok bool, err error) {
	switch format {
	case "csv":
		d, err := openCSV(data, prefix)
		return d, true, err
	case "txt":
		return openTXT(data, prefix), true, nil
	}
	return nil, false, nil
}

func openCSV(data []byte, prefix string) (*Doc, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = csvDelimiter(data)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	recs, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("doctree: csv: %w", err)
	}
	if len(recs) == 0 {
		return &Doc{}, nil
	}
	t := Table{Name: prefix, Cols: common.GenColumnNames(recs[0])}
	for _, rec := range recs[1:] {
		row := make([]*string, len(t.Cols))
		for i := range row {
			if i < len(rec) {
				s := rec[i]
				row[i] = &s
			}
		}
		t.Rows = append(t.Rows, row)
	}
	return &Doc{Tables: []Table{t}}, nil
}

// csvDelimiter picks the separator that appears most in the first line,
// out of comma, semicolon, tab and pipe; comma when none does.
func csvDelimiter(data []byte) rune {
	line, _, _ := bytes.Cut(data, []byte("\n"))
	best, n := ',', 0
	for _, c := range []rune{',', ';', '\t', '|'} {
		if k := bytes.Count(line, []byte(string(c))); k > n {
			best, n = c, k
		}
	}
	return best
}

func openTXT(data []byte, prefix string) *Doc {
	t := Table{Name: prefix, Cols: []string{"content"}}
	if len(data) > 0 {
		for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
			line = strings.TrimSuffix(line, "\r")
			t.Rows = append(t.Rows, []*string{&line})
		}
	}
	return &Doc{Tables: []Table{t}}
}

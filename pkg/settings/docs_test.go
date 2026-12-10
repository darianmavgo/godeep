package settings

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/memfs"
)

func TestDocRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	d, err := s.NewDoc(ctx, "Plans")
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != 1 || len(d.Lines) != 1 {
		t.Fatalf("new doc %+v", d)
	}
	d.Lines = []DocLine{
		{Text: "Plans", Style: "h1"},
		{Text: "it's \"quoted\"; DROP TABLE documents", Style: ""},
		{Table: &DocTable{Cols: 2, Rows: []DocRow{{Style: "bold", Cells: []string{"name", "when"}}, {Cells: []string{"ship", "friday"}}}}},
		{Text: "after", Style: "bullet"},
	}
	if err := s.SaveDoc(ctx, d); err != nil {
		t.Fatal(err)
	}
	if d.Lines[2].Table.Name != "content_doc1_table1" {
		t.Fatalf("table name %q", d.Lines[2].Table.Name)
	}
	got, err := s.Doc(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Lines, d.Lines) || got.Title != "Plans" {
		t.Fatalf("read back\n%+v\nwant\n%+v", got.Lines, d.Lines)
	}
	// The tables are real, named as content, and hold the cells.
	r, err := s.Query(ctx, `SELECT c1, c2, style FROM content_doc1_table1 ORDER BY pos`, false)
	if err != nil || len(r.Rows) != 2 || r.Rows[1][1] != "friday" || r.Rows[0][2] != "bold" {
		t.Fatalf("content table: %+v %v", r, err)
	}
	r, err = s.Query(ctx, `SELECT text, style, content_table FROM content_doc1 ORDER BY pos`, false)
	if err != nil || len(r.Rows) != 4 || r.Rows[0][1] != "h1" || r.Rows[2][2] != "content_doc1_table1" {
		t.Fatalf("lines table: %+v %v", r, err)
	}

	// A wider table is rebuilt; a table taken out is dropped.
	d.Lines[2].Table.Cols = 3
	for i := range d.Lines[2].Table.Rows {
		d.Lines[2].Table.Rows[i].Cells = append(d.Lines[2].Table.Rows[i].Cells, "x")
	}
	d.Lines = append(d.Lines, DocLine{Table: &DocTable{Cols: 2, Rows: []DocRow{{Cells: []string{"a", "b"}}}}})
	if err := s.SaveDoc(ctx, d); err != nil {
		t.Fatal(err)
	}
	if d.Lines[4].Table.Name != "content_doc1_table2" {
		t.Fatalf("second table %q", d.Lines[4].Table.Name)
	}
	d.Lines = d.Lines[:2]
	if err := s.SaveDoc(ctx, d); err != nil {
		t.Fatal(err)
	}
	tables := 0
	s.read(ctx, func(db *sqlite3.Conn) error {
		names, err := docTables(db, 1)
		tables = len(names)
		return err
	})
	if tables != 0 {
		t.Fatalf("%d content tables left", tables)
	}

	list, _ := s.Docs(ctx)
	if len(list) != 1 || list[0].LinesTable != "content_doc1" {
		t.Fatalf("list %+v", list)
	}
	if f, ok, err := s.FindDoc(ctx, "plans"); !ok || err != nil || f.ID != 1 {
		t.Fatalf("find %v %v", ok, err)
	}
	if err := s.DeleteDoc(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Doc(ctx, 1); err == nil {
		t.Fatal("deleted doc read")
	}
}

func TestCheckDoc(t *testing.T) {
	bad := []*Doc{
		nil,
		{ID: 1, Title: "x"},
		{ID: 1, Title: " ", Lines: []DocLine{{}}},
		{ID: 1, Title: "x", Lines: []DocLine{{Table: &DocTable{Cols: 1, Rows: []DocRow{{Cells: []string{"a"}}}}}}},
		{ID: 1, Title: "x", Lines: []DocLine{{Table: &DocTable{Cols: 2, Rows: []DocRow{{Cells: []string{"a"}}}}}}},
		{ID: 1, Title: "x", Lines: []DocLine{{Table: &DocTable{Cols: 2}}}},
		{ID: 1, Title: "x", Lines: []DocLine{{Table: &DocTable{Name: `settings"; --`, Cols: 2, Rows: []DocRow{{Cells: []string{"a", "b"}}}}}}},
		{ID: 1, Title: "x", Lines: []DocLine{{Table: &DocTable{Name: "content_doc2_table1", Cols: 2, Rows: []DocRow{{Cells: []string{"a", "b"}}}}}}},
	}
	for i, d := range bad {
		if err := CheckDoc(d); err == nil || !strings.HasPrefix(err.Error(), "doc:") {
			t.Errorf("%d: %v", i, err)
		}
	}
}

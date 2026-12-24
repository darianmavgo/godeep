package sqliter

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"
)

func TestParseBanquet(t *testing.T) {
	cases := []struct {
		in    string
		want  Banquet
		canon string
	}{
		{"sample.db", Banquet{Dataset: "sample.db"}, "sample.db"},
		{"/tmp/x/sample.db/telemetry", Banquet{Dataset: "/tmp/x/sample.db", Table: "telemetry"}, "/tmp/x/sample.db/telemetry"},
		{"sample.db/t/-Open", Banquet{Dataset: "sample.db", Table: "t", Sort: "Open", Desc: true}, "sample.db/t/-Open"},
		{"sample.db/t/id,-Open,Close", Banquet{Dataset: "sample.db", Table: "t", Select: []string{"id", "Open", "Close"}, Sort: "Open", Desc: true}, "sample.db/t/id,-Open,Close"},
		{"sample.db/t[100:200]", Banquet{Dataset: "sample.db", Table: "t", Start: 100, End: 200, HasSlice: true}, "sample.db/t[100:200]"},
		{"sample.db/t/a,b[0:25]", Banquet{Dataset: "sample.db", Table: "t", Select: []string{"a", "b"}, End: 25, HasSlice: true}, "sample.db/t/a,b[0:25]"},
		{"sample.db/t?device_id=3&temp>=20.5", Banquet{Dataset: "sample.db", Table: "t", Where: []Cond{{"device_id", "=", "3"}, {"temp", ">=", "20.5"}}}, "sample.db/t?device_id=3&temp>=20.5"},
		{"sample.db/t/id,Close?sort=Open&order=desc", Banquet{Dataset: "sample.db", Table: "t", Select: []string{"id", "Close"}, Sort: "Open", Desc: true}, ""},
		{"ram:data.sqlite3/my%20table", Banquet{Dataset: "ram:data.sqlite3", Table: "my table"}, "ram:data.sqlite3/my%20table"},
	}
	for _, c := range cases {
		got, ok := ParseBanquet(c.in)
		if !ok {
			t.Errorf("%q: not a Banquet URL", c.in)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q:\n got %+v\nwant %+v", c.in, got, c.want)
		}
		if c.canon != "" && got.String() != c.canon {
			t.Errorf("%q: String() = %q, want %q", c.in, got.String(), c.canon)
		}
		if again, _ := ParseBanquet(got.String()); c.canon != "" && !reflect.DeepEqual(again, got) {
			t.Errorf("%q: round trip %+v", c.in, again)
		}
	}
	for _, s := range []string{"https://example.com", "notes.txt", "darianhickman.com/about"} {
		if _, ok := ParseBanquet(s); ok {
			t.Errorf("%q parsed as a Banquet URL", s)
		}
	}
}

func TestBanquetSQLBindsValues(t *testing.T) {
	b, _ := ParseBanquet(`x.db/t"t/-a?b=1' OR 1=1`)
	q, args := b.SQL()
	if want := `SELECT * FROM "t""t" WHERE "b" = ? ORDER BY "a" DESC LIMIT 100 OFFSET 0`; q != want {
		t.Errorf("SQL = %s\nwant  %s", q, want)
	}
	if !reflect.DeepEqual(args, []string{"1' OR 1=1"}) {
		t.Errorf("args = %q", args)
	}
}

// sampleDB writes a small SQLite file and returns its path.
func sampleDB(t *testing.T) string {
	t.Helper()
	conn, err := sqlite3.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	path := filepath.Join(t.TempDir(), "sample.db")
	if err := conn.Exec(`
		CREATE TABLE telemetry(id INTEGER PRIMARY KEY, device_id INT, temperature REAL, note TEXT);
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 250)
		INSERT INTO telemetry SELECT i, i % 5, 20 + (i % 13), CASE WHEN i % 2 THEN 'odd' END FROM n;
		CREATE TABLE _style(k, v);
		CREATE VIEW hot AS SELECT * FROM telemetry WHERE temperature > 30;
		VACUUM INTO '` + path + `';`); err != nil {
		t.Fatal(err)
	}
	return path
}

func openFile(t *testing.T, target string) *Grid {
	t.Helper()
	g, err := Open(context.Background(), target, func(_ context.Context, p string) ([]byte, error) { return os.ReadFile(p) })
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestOpen(t *testing.T) {
	path := sampleDB(t)
	g := openFile(t, path+"/telemetry/id,-temperature[10:15]?device_id=2")
	if !reflect.DeepEqual(g.Columns, []string{"id", "temperature"}) || len(g.Rows) != 5 || g.Total != 50 {
		t.Errorf("columns %v rows %d total %d", g.Columns, len(g.Rows), g.Total)
	}
	if len(g.Tables) != 3 || g.Tables[2].Name != "hot" || !g.Tables[2].View {
		t.Errorf("tables %+v", g.Tables)
	}
	// The file alone: its first table that isn't metadata.
	g = openFile(t, path)
	if g.Banquet.Table != "telemetry" || len(g.Rows) != DefaultSlice || !g.Rows[1][3].Null || !g.Rows[1][0].Number || g.Rows[0][3].Number {
		t.Errorf("first table %q, %d rows, second %+v", g.Banquet.Table, len(g.Rows), g.Rows[1])
	}
	var out strings.Builder
	if err := openFile(t, path+"/telemetry/id,note[0:2]").WriteText(&out); err != nil || out.String() != "id\tnote\n1\todd\n2\tNULL\ntelemetry: 2 of 250 rows; tables: _style, telemetry, hot\n" {
		t.Errorf("as text (%v): %q", err, out.String())
	}
	if _, err := Open(context.Background(), path, func(context.Context, string) ([]byte, error) { return []byte("not a database, only text"), nil }); err == nil {
		t.Error("a file of text opened as a database")
	}
}

func TestSortAndPages(t *testing.T) {
	b, _ := ParseBanquet("x.db/t")
	for _, want := range []string{"x.db/t/+a", "x.db/t/-a", "x.db/t"} {
		if b = b.SortedBy("a"); b.String() != want {
			t.Errorf("%s, want %s", b, want)
		}
	}
	for _, step := range []struct {
		d    int
		want string
	}{{1, "x.db/t[100:200]"}, {1, "x.db/t[200:300]"}, {-1, "x.db/t[100:200]"}, {-1, "x.db/t[0:100]"}, {-1, "x.db/t[0:100]"}} {
		if b = b.Page(step.d); b.String() != step.want {
			t.Errorf("%s, want %s", b, step.want)
		}
	}
}

package sqliter

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/hostdir"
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
	g, err := Open(context.Background(), target, hostFile)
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
	if _, err := Open(context.Background(), path, func(context.Context, string, Mode) (*DB, error) { return InMemory([]byte("not a database, only text")) }); err == nil {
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

func hostFile(_ context.Context, path string, mode Mode) (*DB, error) { return OnHost(path, mode) }

func TestFilter(t *testing.T) {
	path := sampleDB(t)
	b, _ := ParseBanquet(path + "/telemetry?device_id=2")
	b = b.Filtered("id > 100 OR note = 'a + b' -- so")
	if again, ok := ParseBanquet(b.String()); !ok || !reflect.DeepEqual(again, b) {
		t.Errorf("%s is %+v, want %+v", b, again, b)
	}
	if g := openFile(t, b.String()); g.Total != 30 {
		t.Errorf("%d rows, want 30", g.Total)
	}
	if _, err := Open(context.Background(), b.Filtered("nothing > 1").String(), hostFile); err == nil {
		t.Error("a column that isn't there was found")
	}
	// It is a condition, not a way to change the file.
	_, _ = Open(context.Background(), b.Filtered("1); DELETE FROM telemetry; --").String(), hostFile)
	if g := openFile(t, path+"/telemetry"); g.Total != 250 {
		t.Errorf("%d rows are left", g.Total)
	}
}

func TestRun(t *testing.T) {
	path := sampleDB(t)
	run := func(sql string, mode Mode) (*Grid, error) {
		return Run(context.Background(), path, sql, mode, hostFile)
	}
	if g, err := run("SELECT 1 AS a; -- one\nSELECT id, note FROM telemetry WHERE id < 4", Read); err != nil || len(g.Rows) != 3 || g.Total != 3 || g.Columns[1] != "note" || !g.Rows[1][1].Null {
		t.Errorf("%+v %v", g, err)
	}
	if _, err := run("DELETE FROM telemetry", Read); err == nil {
		t.Error("a file open to read was changed")
	}
	g, err := run("CREATE TABLE new(a); INSERT INTO new VALUES (1), (2); UPDATE new SET a = a + 1 WHERE a = 2", Write)
	if err != nil || g.Changed != 3 || len(g.Columns) != 0 {
		t.Errorf("%+v %v", g, err)
	}
	if _, err := run("BEGIN; DELETE FROM new", Write); err == nil || !strings.Contains(err.Error(), "COMMIT") {
		t.Errorf("a transaction left open: %v", err)
	}
	if _, err := run("SELECT 1; SELEC 2", Write); err == nil || !strings.Contains(err.Error(), "statement 2") {
		t.Errorf("a wrong statement: %v", err)
	}
	if g := openFile(t, path+"/new/-a"); g.Total != 2 || g.Rows[0][0].Text != "3" {
		t.Errorf("the table has %+v", g.Rows)
	}
	if g, err := run("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 12000) SELECT i FROM n", Read); err != nil || len(g.Rows) != maxResult || g.Total != 12000 {
		t.Errorf("many rows: %v", err)
	}
	if _, err := Run(context.Background(), path+"x", "SELECT 1", Write, hostFile); err == nil {
		t.Error("a file that isn't there was made")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := Run(ctx, path, "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n) SELECT count(*) FROM n", Read, hostFile); err == nil {
		t.Error("an endless statement ended")
	}
}

// A file on one of godeep's volumes is changed where it is, also one in WAL mode.
func TestOnVolume(t *testing.T) {
	path := sampleDB(t)
	vol, err := hostdir.Open(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	src := func(_ context.Context, p string, mode Mode) (*DB, error) { return OnVolume(vol, p, mode) }
	if g, err := Run(context.Background(), "sample.db", "DELETE FROM telemetry WHERE id > 10", Write, src); err != nil || g.Changed != 240 {
		t.Fatalf("%+v %v", g, err)
	}
	if g := openFile(t, path+"/telemetry"); g.Total != 10 {
		t.Errorf("%d rows are left", g.Total)
	}
	if _, err := Run(context.Background(), path, "PRAGMA journal_mode = WAL", Write, hostFile); err != nil {
		t.Fatal(err)
	}
	if g, err := Open(context.Background(), "sample.db/telemetry", src); err != nil || g.Total != 10 {
		t.Errorf("in WAL mode: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if g, err := Open(context.Background(), "x.db/telemetry", func(context.Context, string, Mode) (*DB, error) { return InMemory(data) }); err != nil || g.Total != 10 {
		t.Errorf("a copy in WAL mode: %v", err)
	}
}

func TestNew(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	vol, err := hostdir.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	onVol := func(_ context.Context, p string, mode Mode) (*DB, error) { return OnVolume(vol, p, mode) }
	for _, c := range []struct {
		path string
		src  Source
	}{{filepath.Join(dir, "a.db"), hostFile}, {"b.db", onVol}} {
		if err := New(ctx, c.path, c.src); err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		if g, err := Open(ctx, c.path, c.src); err != nil || len(g.Tables) != 0 {
			t.Errorf("%s: %+v %v", c.path, g, err)
		}
		if _, err := Run(ctx, c.path, "CREATE TABLE t(a)", Write, c.src); err != nil {
			t.Error(err)
		}
		if err := New(ctx, c.path, c.src); !errors.Is(err, fs.ErrExist) {
			t.Errorf("made again: %v", err)
		}
		if g, err := Open(ctx, c.path, c.src); err != nil || len(g.Tables) != 1 {
			t.Errorf("%s: %+v %v", c.path, g, err)
		}
	}
	if err := New(ctx, filepath.Join(dir, "notes.txt"), hostFile); err == nil {
		t.Error("a database called notes.txt was made")
	}
}

func TestWholeCells(t *testing.T) {
	g, err := Run(context.Background(), sampleDB(t), "SELECT 'a\n  b', 'c', replace(hex(zeroblob(1000)), '0', 'x')", Read, hostFile)
	if err != nil {
		t.Fatal(err)
	}
	r := g.Rows[0]
	if r[0].Text != "a b" || r[0].Whole() != "a\n  b" || r[1].Long != "" || r[1].Whole() != "c" || r[2].Whole() != strings.Repeat("x", 2000) || len(r[2].Text) > 300 {
		t.Errorf("%+v", r)
	}
}

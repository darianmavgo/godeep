package doctree

import (
	"context"
	"strings"
	"testing"
)

func sql(t *testing.T, format, data string) string {
	t.Helper()
	d, err := Open(format, []byte(data), "doc_x")
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := d.ConvertToSQL(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestSameTablesEveryFormat(t *testing.T) {
	want := "CREATE TABLE doc_x (editor TEXT);\n" +
		"INSERT INTO doc_x (editor) VALUES ('micro');\n" +
		"CREATE TABLE doc_x_servers (name TEXT, port TEXT);\n" +
		"INSERT INTO doc_x_servers (name, port) VALUES ('a', '1');\n" +
		"INSERT INTO doc_x_servers (name, port) VALUES ('b', '2');\n"
	for _, tc := range []struct{ format, data string }{
		{"json", `{"editor":"micro","servers":[{"name":"a","port":1},{"name":"b","port":2}]}`},
		{"yaml", "editor: micro\nservers:\n  - {name: a, port: 1}\n  - {name: b, port: 2}\n"},
		{"toml", "editor = \"micro\"\n[[servers]]\nname = \"a\"\nport = 1\n[[servers]]\nname = \"b\"\nport = 2\n"},
		{"xml", "<c><editor>micro</editor><servers><name>a</name><port>1</port></servers><servers><name>b</name><port>2</port></servers></c>"},
	} {
		if got := sql(t, tc.format, tc.data); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", tc.format, got, want)
		}
	}
}

func TestINI(t *testing.T) {
	got := sql(t, "ini", "; comment\nname = \"godeep\"\n\n[net]\nhost: example.com\nport=22\n# more\nflag\n")
	want := "CREATE TABLE doc_x (name TEXT);\n" +
		"INSERT INTO doc_x (name) VALUES ('godeep');\n" +
		"CREATE TABLE doc_x_net (flag TEXT, host TEXT, port TEXT);\n" +
		"INSERT INTO doc_x_net (flag, host, port) VALUES (NULL, 'example.com', '22');\n"
	if got != want {
		t.Fatalf("\n%s\nwant\n%s", got, want)
	}
}

func TestQuotesNullsAndScalarLists(t *testing.T) {
	got := sql(t, "json", `{"msg":"it's; \"fine\"","none":null,"tags":["x","y"]}`)
	want := "CREATE TABLE doc_x (msg TEXT, none TEXT);\n" +
		"INSERT INTO doc_x (msg, none) VALUES ('it''s; \"fine\"', NULL);\n" +
		"CREATE TABLE doc_x_tags (value TEXT);\n" +
		"INSERT INTO doc_x_tags (value) VALUES ('x');\n" +
		"INSERT INTO doc_x_tags (value) VALUES ('y');\n"
	if got != want {
		t.Fatalf("\n%s\nwant\n%s", got, want)
	}
}

func TestUnevenRowsAndAttributes(t *testing.T) {
	got := sql(t, "xml", `<c><s id="1"/><s id="2" lang="en">t</s></c>`)
	want := "CREATE TABLE doc_x_s (id TEXT, lang TEXT, text TEXT);\n" +
		"INSERT INTO doc_x_s (id, lang, text) VALUES ('1', NULL, NULL);\n" +
		"INSERT INTO doc_x_s (id, lang, text) VALUES ('2', 'en', 't');\n"
	if got != want {
		t.Fatalf("\n%s\nwant\n%s", got, want)
	}
}

func TestRowProvider(t *testing.T) {
	d, err := Open("yaml", []byte("a: 1\nb: two\n"), "doc_x")
	if err != nil {
		t.Fatal(err)
	}
	if n := d.GetTableNames(); len(n) != 1 || n[0] != "doc_x" {
		t.Fatal(n)
	}
	if h := d.GetHeaders("doc_x"); strings.Join(h, ",") != "a,b" {
		t.Fatal(h)
	}
	var rows [][]interface{}
	err = d.ScanRows(context.Background(), "doc_x", func(r []interface{}, err error) error {
		rows = append(rows, r)
		return err
	})
	if err != nil || len(rows) != 1 || rows[0][0] != "1" || rows[0][1] != "two" {
		t.Fatal(rows, err)
	}
}

func TestBadInputAndCancel(t *testing.T) {
	for _, f := range []string{"json", "yaml", "toml", "xml"} {
		if _, err := Open(f, []byte("{[<\"=:"), "doc_x"); err == nil {
			t.Errorf("%s: bad input parsed", f)
		}
	}
	if _, err := Open("hcl", nil, "doc_x"); err == nil {
		t.Error("unknown format parsed")
	}
	d, _ := Open("json", []byte(`{"a":"b"}`), "doc_x")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var b strings.Builder
	if err := d.ConvertToSQL(ctx, &b); err == nil {
		t.Error("cancelled ConvertToSQL ran")
	}
}

func TestFlatFormats(t *testing.T) {
	d, err := Open("csv", []byte("\xef\xbb\xbfName,Port,TLS\nweb,443,yes\nssh,22\n"), "doc_hosts")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Tables) != 1 || d.Tables[0].Name != "doc_hosts" {
		t.Fatalf("csv tables %+v", d.Tables)
	}
	tb := d.Tables[0]
	if strings.Join(tb.Cols, ",") != "name,port,tls" || len(tb.Rows) != 2 {
		t.Fatalf("csv cols %v rows %d", tb.Cols, len(tb.Rows))
	}
	if *tb.Rows[0][1] != "443" || tb.Rows[1][2] != nil {
		t.Fatalf("csv rows: want 443 and a NULL tls for ssh")
	}

	d, err = Open("csv", []byte("a;b\n1;2\n"), "doc_semi")
	if err != nil || len(d.Tables[0].Cols) != 2 || *d.Tables[0].Rows[0][1] != "2" {
		t.Fatalf("semicolon csv: %v %+v", err, d)
	}

	d, err = Open("txt", []byte("one\r\ntwo\n\nfour\n"), "doc_notes")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, r := range d.Tables[0].Rows {
		lines = append(lines, *r[0])
	}
	if d.Tables[0].Cols[0] != "content" || strings.Join(lines, "|") != "one|two||four" {
		t.Fatalf("txt lines %q", lines)
	}
	if d, _ := Open("txt", nil, "doc_empty"); len(d.Tables[0].Rows) != 0 {
		t.Fatalf("empty txt has rows")
	}
}

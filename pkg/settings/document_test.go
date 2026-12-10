package settings

import (
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
)

const yamlDoc = `# keep this comment in the file
editor: micro
theme: dark
servers:
  - name: a
    port: 1
  - name: b
    port: 2
`

const tomlDoc = `# keep this comment in the file
editor = "micro"
theme = "dark"

[[servers]]
name = "a"
port = 1

[[servers]]
name = "b"
port = 2
`

const jsonDoc = `{
  "editor": "micro",
  "theme": "dark",
  "servers": [{"name": "a", "port": 1}, {"name": "b", "port": 2}]
}
`

const xmlDoc = `<!-- keep this comment in the file -->
<config>
  <editor>micro</editor>
  <theme>dark</theme>
  <servers><name>a</name><port>1</port></servers>
  <servers><name>b</name><port>2</port></servers>
</config>
`

func TestImportDocumentRoundTrip(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ name, body string }{
		{"app.yaml", yamlDoc},
		{"app.toml", tomlDoc},
		{"app.json", jsonDoc},
		{"app.xml", xmlDoc},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Open(memfs.New("GODEEPDATA"))
			if err := s.ImportDocument(ctx, tc.name, []byte(tc.body)); err != nil {
				t.Fatal(err)
			}
			got, ok, err := s.ReadConfig(ctx, tc.name)
			if err != nil || !ok || string(got) != tc.body {
				t.Fatalf("ReadConfig ok=%v err=%v\n%q", ok, err, got)
			}
			if strings.Contains(tc.body, "keep this comment") && !strings.Contains(string(got), "keep this comment") {
				t.Fatal("original bytes lost the comment")
			}
			if row(t, s, ctx, "SELECT editor, theme FROM doc_app") != "micro dark" {
				t.Fatal(row(t, s, ctx, "SELECT editor, theme FROM doc_app"))
			}
			if row(t, s, ctx, "SELECT name, port FROM doc_app_servers ORDER BY name") != "a 1\nb 2" {
				t.Fatal(row(t, s, ctx, "SELECT name, port FROM doc_app_servers ORDER BY name"))
			}
		})
	}
}

func TestImportDocumentReimport(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.SetEnv(ctx, "KEEP", "yes"); err != nil {
		t.Fatal(err)
	}
	if err := s.ImportDocument(ctx, "app.yaml", []byte(yamlDoc)); err != nil {
		t.Fatal(err)
	}
	if err := s.ImportDocument(ctx, "other.toml", []byte(tomlDoc)); err != nil {
		t.Fatal(err)
	}
	next := "editor: nano\ntheme: light\n"
	if err := s.ImportDocument(ctx, "app.yaml", []byte(next)); err != nil {
		t.Fatal(err)
	}
	env, err := s.Env(ctx)
	if err != nil || env["KEEP"] != "yes" {
		t.Fatalf("env: %v %v", env, err)
	}
	got, ok, err := s.ReadConfig(ctx, "app.yaml")
	if err != nil || !ok || string(got) != next {
		t.Fatalf("bytes: %q %v %v", got, ok, err)
	}
	if row(t, s, ctx, "SELECT editor, theme FROM doc_app") != "nano light" {
		t.Fatal(row(t, s, ctx, "SELECT editor, theme FROM doc_app"))
	}
	if _, err := s.Query(ctx, "SELECT name FROM doc_app_servers", false); err == nil {
		t.Fatal("old child table survived the re-import")
	}
	if row(t, s, ctx, "SELECT editor FROM doc_other") != "micro" {
		t.Fatal(row(t, s, ctx, "SELECT editor FROM doc_other"))
	}
	if row(t, s, ctx, "SELECT count(*) FROM doc_other_servers") != "2" {
		t.Fatal("other document's table changed")
	}
	if row(t, s, ctx, "SELECT table_name FROM document_tables WHERE path = 'app.yaml'") != "doc_app" {
		t.Fatal(row(t, s, ctx, "SELECT table_name FROM document_tables WHERE path = 'app.yaml'"))
	}
}

func TestImportDocumentShadow(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.SetEnv(ctx, "KEEP", "yes"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"settings", "cache.json", "images.xml", "fonts.toml", "document_tables.yaml"} {
		body := []byte("editor: micro\n")
		if strings.HasSuffix(name, ".json") {
			body = []byte(`{"editor":"micro"}`)
		}
		if err := s.ImportDocument(ctx, name, body); err == nil || !strings.Contains(err.Error(), "shadow") {
			t.Fatalf("%s: %v", name, err)
		}
		if _, ok, err := s.ReadConfig(ctx, name); err != nil || ok {
			t.Fatalf("%s stored: ok=%v %v", name, ok, err)
		}
	}
	env, err := s.Env(ctx)
	if err != nil || env["KEEP"] != "yes" {
		t.Fatalf("env: %v %v", env, err)
	}
	if row(t, s, ctx, "SELECT name FROM sqlite_master WHERE name = 'settings'") != "settings" {
		t.Fatal("settings table missing")
	}
}

func TestImportDocumentCancelled(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.ImportDocument(ctx, "app.yaml", []byte(yamlDoc)); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.ImportDocument(cancelled, "app.yaml", []byte("editor: nano\n")); err == nil {
		t.Fatal("cancelled import ran")
	}
	got, ok, err := s.ReadConfig(ctx, "app.yaml")
	if err != nil || !ok || string(got) != yamlDoc {
		t.Fatalf("cancelled import changed the file: %q %v %v", got, ok, err)
	}
	if row(t, s, ctx, "SELECT editor FROM doc_app") != "micro" {
		t.Fatal(row(t, s, ctx, "SELECT editor FROM doc_app"))
	}
}

func TestImportDocumentUnknownExtension(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	const body = "ntp = time.apple.com\n"
	if err := s.ImportDocument(ctx, "godeep.conf", []byte(body)); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.ReadConfig(ctx, "godeep.conf")
	if err != nil || !ok || string(got) != body {
		t.Fatalf("bytes: %q %v %v", got, ok, err)
	}
	if row(t, s, ctx, "SELECT count(*) FROM document_tables") != "0" {
		t.Fatal("unknown extension projected a table")
	}
}

func row(t *testing.T, s *Store, ctx context.Context, q string) string {
	t.Helper()
	res, err := s.Query(ctx, q, false)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	lines := make([]string, len(res.Rows))
	for i, r := range res.Rows {
		lines[i] = strings.Join(r, " ")
	}
	return strings.Join(lines, "\n")
}

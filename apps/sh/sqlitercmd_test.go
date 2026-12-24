package sh

import (
	"context"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
)

// The browser hands Sqliter the SQLite files that are there, by path, by
// file: URL and by the addresses it had for them itself.
func TestSqliterTarget(t *testing.T) {
	ram := memfs.New("ram")
	for _, name := range []string{"a b.db", "page.html"} {
		if err := ram.WriteFile(name, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	ns := vfs.New(context.Background(), nil)
	ns.Mount("ram", ram)
	env := Env{FS: ns}
	for _, c := range []struct{ in, want string }{
		{"ram:/a b.db", "ram:/a b.db"},
		{"ram:/a b.db/t/-x[0:50]", "ram:/a b.db/t/-x[0:50]"},
		{"godeep://banquet/ram:/a b.db", "ram:/a b.db"},
		{"godeep.db", sqliterHome},
		{"godeep.db/settings", sqliterHome + "/settings"},
		{"ram:/none.db", ""},
		{"what is a.db", ""},
		{"ram:/page.html", ""},
		{"https://example.com/a.db", ""},
		{"godeep://home", ""},
	} {
		got, ok := sqliterTarget(context.Background(), env, c.in)
		if got != c.want && ok || ok != (c.want != "") {
			t.Errorf("%q: %q %v, want %q", c.in, got, ok, c.want)
		}
	}
}

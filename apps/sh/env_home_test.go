package sh

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

func TestHomeAndDocuments(t *testing.T) {
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	data := memfs.New("GODEEPDATA")
	ns.Mount("GODEEPDATA", data)
	_ = data.Mkdir("Documents")
	ns.Mount("Documents", vfs.SubVolume(data, "Documents", "Documents"))

	st := settings.Open(data)
	if err := st.SeedDefaults(ctx); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	env := Env{
		FS:  ns,
		Sh:  NewState(),
		Out: &out,
	}
	if err := loadSavedEnv(ctx, env); err != nil {
		t.Fatal(err)
	}

	run := func(cmd string) string {
		t.Helper()
		out.Reset()
		if err := runLine(ctx, env, nil, cmd); err != nil {
			t.Fatalf("%q failed: %v (out=%q)", cmd, err, out.String())
		}
		return strings.TrimSpace(out.String())
	}

	if got := run("echo $HOME"); got != "/" {
		t.Fatalf("echo $HOME = %q, want /", got)
	}
	if got := run("echo ~"); got != "/" {
		t.Fatalf("echo ~ = %q, want /", got)
	}
	if got := run("echo ~/Documents"); got != "/Documents" {
		t.Fatalf("echo ~/Documents = %q, want /Documents", got)
	}
	if got := run("echo $DOCUMENTS:$XDG_DOCUMENTS_DIR"); got != "/Documents:/Documents" {
		t.Fatalf("DOCUMENTS vars = %q, want /Documents:/Documents", got)
	}

	run("echo hello-docs > ~/Documents/note.txt")
	if got := run("cat /Documents/note.txt"); got != "hello-docs" {
		t.Fatalf("cat /Documents/note.txt = %q, want hello-docs", got)
	}
	if got := run("cat GODEEPDATA:/Documents/note.txt"); got != "hello-docs" {
		t.Fatalf("cat GODEEPDATA:/Documents/note.txt = %q, want hello-docs", got)
	}
}

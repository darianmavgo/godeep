package sh

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
)

func TestWasmHelloFromDB(t *testing.T) {
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ns.Mount("GODEEPDATA", memfs.New("GODEEPDATA"))
	var out bytes.Buffer
	env := Env{FS: ns, Sh: NewState(), Out: &out, Table: proc.NewTable()}

	if err := runLine(ctx, env, nil, "wasm"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "hello") || !strings.Contains(out.String(), "wasm_app") {
		t.Fatalf("list: %q", out.String())
	}
	out.Reset()
	if err := runLine(ctx, env, nil, "hello there"); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "hello from wasm there\n" {
		t.Fatalf("hello: %q", got)
	}
	out.Reset()
	if err := runLine(ctx, env, nil, "wasm run hello"); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "hello from wasm\n" {
		t.Fatalf("wasm run: %q", got)
	}
}

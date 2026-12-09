package settings

import (
	"context"
	"testing"

	"godeep/fs/memfs"
)

func TestSeedDefaults(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))

	// Simulate a user custom EDITOR set before initial seed.
	if err := s.SetEnv(ctx, "EDITOR", "micro"); err != nil {
		t.Fatal(err)
	}
	if err := s.SeedDefaults(ctx); err != nil {
		t.Fatal(err)
	}

	env, err := s.Env(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if env["HOME"] != "/" {
		t.Fatalf("HOME = %q, want /", env["HOME"])
	}
	if env["DOCUMENTS"] != "/Documents" || env["XDG_DOCUMENTS_DIR"] != "/Documents" {
		t.Fatalf("DOCUMENTS/XDG_DOCUMENTS_DIR = %q / %q", env["DOCUMENTS"], env["XDG_DOCUMENTS_DIR"])
	}
	if env["EDITOR"] != "micro" {
		t.Fatalf("existing EDITOR was overwritten: got %q, want micro", env["EDITOR"])
	}
	if env["USER"] != "godeep" || env["PATH"] != "/bin" {
		t.Fatalf("unexpected env defaults: %v", env)
	}

	// Verify SQL views env and fs_paths are queryable.
	res, err := s.Query(ctx, "SELECT name, path FROM fs_paths ORDER BY name", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 2 || res.Rows[0][0] != "Documents" || res.Rows[0][1] != "GODEEPDATA:/Documents" ||
		res.Rows[1][0] != "Home" || res.Rows[1][1] != "/" {
		t.Fatalf("fs_paths = %v", res.Rows)
	}

	// Explicit unset is respected by subsequent SeedDefaults calls.
	if err := s.UnsetEnv(ctx, "EDITOR"); err != nil {
		t.Fatal(err)
	}
	if err := s.SeedDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	env2, err := s.Env(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := env2["EDITOR"]; ok {
		t.Fatalf("SeedDefaults re-added explicitly unset EDITOR: %v", env2)
	}
}

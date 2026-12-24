package kernel

import (
	"context"
	"testing"

	"godeep/apps/sh"
	"godeep/fs/memfs"
	"godeep/kernel/vfs"
	"godeep/pkg/gooutside"
)

// The server's identity is never kept on the volume in memory that stands in
// for GODEEPDATA until the disk is up.
func TestIdentityWaitsForTheDisk(t *testing.T) {
	ctx := context.Background()
	env := sh.Env{FS: vfs.New(ctx, nil)}
	early := memfs.New("GODEEPDATA")
	env.FS.Mount("GODEEPDATA", standIn{early})
	open := storeOf(env, "GODEEPDATA")
	if st, err := open(ctx); err != errNoDisk || st != nil {
		t.Fatalf("before the disk: %v %v", st, err)
	}
	mountDocumentsAndSeed(ctx, env.FS, "GODEEPDATA", nil) // which has to work on it all the same
	if v, _ := env.FS.Open(ctx, "GODEEPDATA"); v.Type() != "memfs" || !vfs.IsWritable(v) {
		t.Error("the stand-in isn't a volume in memory to the others")
	}
	env.FS.Mount("GODEEPDATA", memfs.New("GODEEPDATA"))
	var ids [2]string
	for i := range ids {
		st, err := open(ctx)
		if err != nil {
			t.Fatal(err)
		}
		id, err := gooutside.StoredIdentity(ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id.ID
	}
	if ids[0] == "" || ids[0] != ids[1] {
		t.Errorf("identities %v", ids)
	}
}

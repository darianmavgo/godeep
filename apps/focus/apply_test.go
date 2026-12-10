package focus

import (
	"context"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// A database that is not blocking, and has never applied a block, must
// not touch the computer. The hosts file may hold a block from the
// person's real session, recorded in a different database.
func TestApplyIfNeededSkipsADatabaseThatNeverApplied(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	msg, err := ApplyIfNeeded(context.Background(), st)
	if err != nil || msg != "" {
		t.Fatalf("ApplyIfNeeded() = %q, %v", msg, err)
	}
}

package sh

import (
	"context"
	"strings"
	"testing"
)

func TestCommitNoteRoundTripAndFirstBoot(t *testing.T) {
	ctx := context.Background()
	env, _, _ := settingsEnv(t)
	st, err := godeepDB(ctx, env)
	if err != nil {
		t.Fatal(err)
	}

	// Unstamped / dev builds never trigger first-boot notes.
	if checkAndMarkFirstBootCommit(ctx, st, "") {
		t.Fatal("empty commit should not trigger")
	}
	if checkAndMarkFirstBootCommit(ctx, st, "dev") {
		t.Fatal("dev commit should not trigger")
	}

	// First boot of commit A triggers once, second boot does not.
	if !checkAndMarkFirstBootCommit(ctx, st, "9aa6d6d0") {
		t.Fatal("expected first boot of 9aa6d6d0 to trigger")
	}
	if checkAndMarkFirstBootCommit(ctx, st, "9aa6d6d0") {
		t.Fatal("expected second boot of 9aa6d6d0 not to trigger")
	}

	// Next boot with a new commit triggers again.
	if !checkAndMarkFirstBootCommit(ctx, st, "1234abcd") {
		t.Fatal("expected first boot of new commit 1234abcd to trigger")
	}

	// Markdown includes commit hash, GitHub link, and note body.
	raw := "Commit: 1234abcd\n\nFix spotlight hang"
	md := formatCommitNotesMarkdown("1234abcd", raw)
	if !strings.Contains(md, "https://github.com/darianmavgo/godeep/commit/1234abcd") {
		t.Fatalf("missing GitHub commit URL in markdown:\n%s", md)
	}
	if !strings.Contains(md, "Fix spotlight hang") {
		t.Fatalf("missing commit note text in markdown:\n%s", md)
	}
}

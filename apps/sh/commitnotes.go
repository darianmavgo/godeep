package sh

import (
	"context"
	"fmt"
	"strings"

	"godeep/pkg/settings"
)

const (
	commitNotesPrefKey = "last_seen_commit"
	godeepRepoCommits  = "https://github.com/darianmavgo/godeep/commit/"
)

// commitGitHubURL returns the GitHub commit detail URL for a godeep commit hash.
func commitGitHubURL(commit string) string {
	commit = strings.TrimSpace(commit)
	if commit == "" {
		return ""
	}
	return godeepRepoCommits + commit
}

// isStampedCommit reports whether commit is a real build commit (not empty or "dev").
func isStampedCommit(commit string) bool {
	c := strings.TrimSpace(commit)
	return c != "" && c != "dev"
}

// formatCommitNotesMarkdown builds the release-note markdown opened in Edit on
// the first boot of a new commit.
func formatCommitNotesMarkdown(commit, note string) string {
	commit = strings.TrimSpace(commit)
	note = strings.TrimSpace(note)
	var b strings.Builder
	fmt.Fprintf(&b, "# GoDeep Commit %s\n\n", commit)
	if url := commitGitHubURL(commit); url != "" {
		fmt.Fprintf(&b, "GitHub: %s\n\n", url)
	}
	if note != "" {
		b.WriteString(note)
		b.WriteByte('\n')
	}
	return b.String()
}

// checkAndMarkFirstBootCommit returns true once per unique stamped commit,
// recording it in godeep.db under desktop.prefs["last_seen_commit"].
func checkAndMarkFirstBootCommit(ctx context.Context, st *settings.Store, commit string) bool {
	if st == nil || !isStampedCommit(commit) {
		return false
	}
	commit = strings.TrimSpace(commit)
	var last string
	if ok, err := st.Get(ctx, settings.DesktopPrefs, commitNotesPrefKey, &last); err == nil && ok && strings.TrimSpace(last) == commit {
		return false
	}
	if err := st.Put(ctx, settings.DesktopPrefs, commitNotesPrefKey, commit); err != nil {
		return false
	}
	return true
}

// showFirstBootCommitNotes opens the commit notes in Edit (or falls back to
// opening the GitHub commit page in Gomium if notes weren't embedded) the first
// time the desktop boots a newly built commit.
func (dk *desktop) showFirstBootCommitNotes(ctx context.Context) {
	commit := strings.TrimSpace(dk.env.Commit)
	if !isStampedCommit(commit) {
		return
	}
	st, err := godeepDB(ctx, dk.env)
	if err != nil || !checkAndMarkFirstBootCommit(ctx, st, commit) {
		return
	}
	note := strings.TrimSpace(dk.env.CommitNote)
	if note != "" && dk.env.FS != nil {
		target := fmt.Sprintf("/ram/commit-%s.md", commit)
		if w, rel, err := writable(ctx, dk.env, target); err == nil {
			if err := w.WriteFile(rel, []byte(formatCommitNotesMarkdown(commit, note))); err == nil {
				dk.openEdit(ctx, target)
				return
			}
		}
	}
	if url := commitGitHubURL(commit); url != "" {
		dk.openGomium(ctx, url)
	}
}

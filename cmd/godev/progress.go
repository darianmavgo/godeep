package godev

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// The old progress log of the native-Mac work: docs/TargetMyMacProgress.log
// (and .2.log, … parts). Frozen since 2026-12-09: progress is recorded in
// the progress table (internal/progress, docs/progress.db). The log stays as
// history, still guarded: a part is never edited, renamed or deleted, and
// the pre-commit hook runs godev progress --check (tools/progress-log.sh).
//
//	godev progress --check [REV] [--staged]

const progressBase = "TargetMyMacProgress"

var progressPart = regexp.MustCompile(`^docs/` + progressBase + `(\.[0-9]+)?\.log$`)

func init() {
	addArgs("progress", "progress set DRIVER CAPABILITY [--started T] [--parallels T] [--native T] [--notes TEXT] | ls [DRIVER] | platforms | platform set CAPABILITY [--godeep yes|partial|no] [--native YYYY-MM-DD|none] [--notes TEXT] | message | commit [--trailer LINE] | md [--check] | --check [REV] [--staged]: the progress table (docs/progress.db, docs/Progress.md)", progressCmd)
}

func progressCmd(r *Run, args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "set", "ls", "md", "message", "commit", "platforms", "platform":
			return progressDBCmd(r, args)
		}
	}
	if len(args) > 0 && args[0] == "--check" {
		rev, staged := "HEAD", false
		for _, a := range args[1:] {
			if a == "--staged" {
				staged = true
			} else {
				rev = a
			}
		}
		return progressCheck(r, rev, staged)
	}
	// The log is frozen (2026-12-09): progress goes in docs/progress.db.
	return errors.New("the progress log is frozen since 2026-12-09: record progress with `godev progress set DRIVER CAPABILITY --started/--parallels/--native T --notes TEXT` (docs/Progress.md)")
}

// progressCheck: every part in rev only grew (in the index with staged,
// else in the working tree).
func progressCheck(r *Run, rev string, staged bool) error {
	out, err := exec.Command("git", "-C", r.root, "ls-tree", "--name-only", rev, "docs/").Output()
	if err != nil {
		return nil // no such revision yet (the first commit)
	}
	bad := 0
	for _, f := range strings.Fields(string(out)) {
		if !progressPart.MatchString(f) {
			continue
		}
		old, err := exec.Command("git", "-C", r.root, "show", rev+":"+f).Output()
		if err != nil {
			return err
		}
		var cur []byte
		if staged {
			cur, err = exec.Command("git", "-C", r.root, "show", ":"+f).Output()
		} else {
			cur, err = os.ReadFile(r.Path(f))
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "progress log: %s was deleted\n", f)
			bad++
			continue
		}
		if !appendedTo(old, cur) {
			fmt.Fprintf(os.Stderr, "progress log: %s was edited, not appended to (append a correction instead)\n", f)
			bad++
		}
	}
	if bad > 0 {
		return fmt.Errorf("%d progress log part(s) changed", bad)
	}
	return nil
}

// appendedTo: cur is old with something (or nothing) added at the end.
func appendedTo(old, cur []byte) bool { return bytes.HasPrefix(cur, old) }

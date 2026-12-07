package godev

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The progress log of the native-Mac work: docs/TargetMyMacProgress.log,
// then .2.log, .3.log â€¦ (parts). Append only: an entry is never edited
// (append a correction), a part is never renamed or deleted; the
// pre-commit hook runs godev progress --check. tools/progress-log.sh runs this.
//
//	godev progress "one-line entry"
//	godev progress < entry.txt           a multi-line entry from stdin
//	godev progress --check [REV] [--staged]
//
// A new part starts when the next entry would take the newest past
// PROGRESS_LOG_LIMIT bytes (48 MiB, under GitHub's 50 MB).

const progressBase = "TargetMyMacProgress"

var progressPart = regexp.MustCompile(`^docs/` + progressBase + `(\.[0-9]+)?\.log$`)

func partName(n int) string {
	if n == 1 {
		return progressBase + ".log"
	}
	return progressBase + "." + strconv.Itoa(n) + ".log"
}

func init() {
	addArgs("progress", "progress \"entry\" | --check [REV] [--staged]: the append-only progress log", progress)
}

func progress(r *Run, args []string) error {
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
	body := strings.Join(args, " ")
	if len(args) == 0 {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		body = strings.TrimRight(string(b), "\n")
	}
	if strings.TrimSpace(body) == "" {
		return errors.New("empty entry")
	}
	limit := int64(48 << 20)
	if s := os.Getenv("PROGRESS_LOG_LIMIT"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return fmt.Errorf("PROGRESS_LOG_LIMIT: %w", err)
		}
		limit = n
	}
	name, err := progressAppend(r.Path("docs"), body, time.Now(), limit)
	if err != nil {
		return err
	}
	fmt.Println("appended to docs/" + name)
	return nil
}

// progressAppend adds one entry to the newest part of the log in dir,
// starting a new part when it would pass limit, and returns the part's name.
func progressAppend(dir, body string, now time.Time, limit int64) (string, error) {
	stamp := now.Format("2006-01-02T15:04:05-0700")
	entry := fmt.Sprintf("=== %s ===\n%s\n\n", stamp, body)
	n := 1
	for {
		if _, err := os.Stat(filepath.Join(dir, partName(n+1))); err != nil {
			break
		}
		n++
	}
	log := filepath.Join(dir, partName(n))
	var size int64
	if fi, err := os.Stat(log); err == nil {
		size = fi.Size()
	}
	if size > 0 && size+int64(len(entry)) > limit {
		prev := partName(n)
		n++
		log = filepath.Join(dir, partName(n))
		head := fmt.Sprintf("=== %s ===\nPart %d of the progress log; continues %s.\n\n", stamp, n, prev)
		if err := os.WriteFile(log, []byte(head), 0o644); err != nil {
			return "", err
		}
	}
	f, err := os.OpenFile(log, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return "", err
	}
	if _, err := f.WriteString(entry); err != nil {
		f.Close()
		return "", err
	}
	return partName(n), f.Close()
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

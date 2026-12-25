package main

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	"godeep/tools/webref"
)

// count is how a suite came out: a row of the table that -history shows.
type count struct {
	When     time.Time `json:"when"`
	Commit   string    `json:"commit"` // of the source, with + if it had changes since
	Suite    string    `json:"suite"`
	What     string    `json:"what"` // which questions: only counts of the same ones compare
	Chromium string    `json:"chromium"`
	Same     int       `json:"same"`
	Asked    int       `json:"asked"`
	Broken   int       `json:"broken"`
}

func (c count) percent() float64 { return 100 * float64(c.Same) / float64(max(1, c.Asked)) }

// counts is the table, in this computer's godeep.db.
func counts() (settings.Table[count], error) {
	vol, err := hostdir.OpenUserData()
	if err != nil {
		return settings.Table[count]{}, err
	}
	return settings.ForPackage[count](settings.Open(vol), "tools/gapcheck"), nil
}

// record keeps c, and says how it compares with the last count of the same
// questions.
func record(ctx context.Context, c count) error {
	t, err := counts()
	if err != nil {
		return err
	}
	c.When, c.Commit, c.Chromium = time.Now().UTC().Truncate(time.Second), commit(), webref.ChromiumVersion
	all, err := history(ctx, t)
	if err != nil {
		return err
	}
	for _, was := range slices.Backward(all) {
		if was.Suite == c.Suite && was.What == c.What && was.Chromium == c.Chromium {
			fmt.Printf("%s: %+d since %s (%s)\n", c.Suite, c.Same-was.Same, was.When.Local().Format("2006-01-02 15:04"), was.Commit)
			break
		}
	}
	return t.Put(ctx, c.When.Format(time.RFC3339)+" "+c.Suite, c)
}

func history(ctx context.Context, t settings.Table[count]) ([]count, error) {
	all, err := t.All(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(all, func(a, b count) int {
		if d := a.When.Compare(b.When); d != 0 {
			return d
		}
		return strings.Compare(a.Suite, b.Suite)
	})
	return all, nil
}

func historyText(all []count) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "when\tcommit\tsuite\tsame\tasked\tpercent\tbroken\tquestions")
	for _, c := range all {
		fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%d\t%.2f\t%d\t%s\n", c.When.Local().Format("2006-01-02 15:04"), c.Commit, c.Suite, c.Same, c.Asked, c.percent(), c.Broken, c.What)
	}
	_ = w.Flush()
	return b.String()
}

func commit() string {
	head, err := exec.Command("git", "rev-parse", "--short=8", "HEAD").Output()
	if err != nil {
		return "?"
	}
	c := strings.TrimSpace(string(head))
	if exec.Command("git", "diff", "--quiet", "HEAD").Run() != nil {
		c += "+"
	}
	return c
}

package godev

import (
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"time"

	"godeep/fs/hostdir"
	"godeep/internal/progress"
)

// progressDBCmd is `godev progress` on this host's checkout, with its git.
// GoDeep's own shell has the same command (apps/sh/godevcmd.go).
func progressDBCmd(r *Run, args []string) error {
	vol, err := hostdir.Open(r.root)
	if err != nil {
		return err
	}
	defer vol.Close()
	repo := &progress.Repo{Vol: vol, Dir: ".", Git: hostGit{r}, Out: os.Stdout, Agent: os.Getenv("GODEV_AGENT"), Now: time.Now}
	return repo.Run(args)
}

type hostGit struct{ r *Run }

func (g hostGit) cmd(args ...string) *exec.Cmd {
	return exec.CommandContext(g.r.ctx, "git", append([]string{"-C", g.r.root}, args...)...)
}

func (g hostGit) File(rev, name string) ([]byte, error) {
	if g.cmd("cat-file", "-e", rev+":"+name).Run() != nil {
		return nil, fs.ErrNotExist
	}
	return g.cmd("cat-file", "blob", rev+":"+name).Output()
}

func (g hostGit) Add(names ...string) error {
	return g.run(g.cmd(append([]string{"add", "--"}, names...)...))
}

func (g hostGit) Commit(message string) error {
	c := g.cmd("commit", "-F", "-")
	c.Stdin = strings.NewReader(message)
	return g.run(c)
}

func (g hostGit) run(c *exec.Cmd) error {
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return c.Run()
}

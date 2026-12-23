//go:build !aix && !plan9 && !wasip1

package sh

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"

	"godeep/internal/progress"
	"godeep/kernel/proc"
)

// godev in the shell is the part of cmd/godev that a dev cycle on GoDeep
// needs: the progress table and its commits, in a checkout on a volume, with
// the shell's git. Building and testing there is `build`.
func init() {
	builtins["godev"] = builtin{
		"godev progress set DRIVER CAPABILITY [--started T] [--parallels T] [--native T] [--notes TEXT] [--agent NAME] | ls [DRIVER] | message | commit [--trailer LINE] | md [--check]: godeep's progress table, in a checkout. To build and test one: build",
		godevCmd,
	}
}

func godevCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	if len(args) == 0 || args[0] != "progress" {
		return errors.New("usage: godev progress ... (to build and test: build image | install | push | test PACKAGE...)")
	}
	if env.FS == nil {
		return errors.New("godev: no volumes")
	}
	v, err := openVFSGitRepo(ctx, env, ".")
	if err != nil {
		return fmt.Errorf("godev: %w", err)
	}
	vol, err := env.FS.Open(ctx, v.vol)
	if err != nil {
		return err
	}
	if v.wt == nil || !isGodeepSource(vol, v.root) {
		return errors.New("godev: not in a checkout of godeep")
	}
	repo := &progress.Repo{Vol: vol, Dir: v.root, Out: env.out(), Agent: shellEnvVar(env, "GODEV_AGENT"), Now: wallNow(env)}
	repo.Git = shellGit{v, "/" + path.Join(v.vol, v.root), func(args ...string) error { return gitCmd(ctx, env, p, args) }}
	return repo.Run(args[1:])
}

// shellGit is the shell's git for the progress table.
type shellGit struct {
	v   *vfsRepo
	top string
	run func(args ...string) error
}

func (g shellGit) File(rev, name string) ([]byte, error) {
	h, err := g.v.r.ResolveRevision(plumbing.Revision(rev))
	if err != nil {
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return nil, fs.ErrNotExist
		}
		return nil, err
	}
	c, err := g.v.r.CommitObject(*h)
	if err != nil {
		return nil, err
	}
	f, err := c.File(name)
	if errors.Is(err, object.ErrFileNotFound) {
		return nil, fs.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	s, err := f.Contents()
	return []byte(s), err
}

func (g shellGit) Add(names ...string) error {
	args := []string{"add"}
	for _, n := range names {
		args = append(args, path.Join(g.top, n))
	}
	return g.run(args...)
}

func (g shellGit) Commit(message string) error { return g.run("commit", "-m", message) }

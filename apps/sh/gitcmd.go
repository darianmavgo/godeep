//go:build !godeep && !aix && !plan9 && !wasip1

package sh

import (
	"context"
	"errors"
	"fmt"
	"os"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"

	"godeep/kernel/proc"
)

func init() {
	builtins["git"] = builtin{
		"git status|log|branch|clone|remote [ARGS]: pure-Go git client (go-git/v5)",
		gitCmd,
	}
}

func gitCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: git status | log [-n N] | branch | remote | clone URL [DIR]")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	out := env.out()

	switch args[0] {
	case "status":
		r, err := git.PlainOpenWithOptions(cwd, &git.PlainOpenOptions{DetectDotGit: true})
		if err != nil {
			return err
		}
		if head, err := r.Head(); err == nil {
			fmt.Fprintf(out, "On branch %s (%s)\n", head.Name().Short(), head.Hash().String()[:7])
		}
		wt, err := r.Worktree()
		if err != nil {
			return err
		}
		st, err := wt.Status()
		if err != nil {
			return err
		}
		if st.IsClean() {
			fmt.Fprintln(out, "nothing to commit, working tree clean")
			return nil
		}
		fmt.Fprint(out, st.String())
		return nil

	case "log":
		r, err := git.PlainOpenWithOptions(cwd, &git.PlainOpenOptions{DetectDotGit: true})
		if err != nil {
			return err
		}
		it, err := r.Log(&git.LogOptions{})
		if err != nil {
			return err
		}
		defer it.Close()
		limit := 10
		count := 0
		for count < limit {
			c, err := it.Next()
			if err != nil {
				break
			}
			firstLine := c.Message
			for i := 0; i < len(firstLine); i++ {
				if firstLine[i] == '\n' {
					firstLine = firstLine[:i]
					break
				}
			}
			fmt.Fprintf(out, "%s %s %s\n", c.Hash.String()[:7], c.Author.When.Format("2006-01-02"), firstLine)
			count++
		}
		return nil

	case "branch":
		r, err := git.PlainOpenWithOptions(cwd, &git.PlainOpenOptions{DetectDotGit: true})
		if err != nil {
			return err
		}
		head, _ := r.Head()
		branches, err := r.Branches()
		if err != nil {
			return err
		}
		return branches.ForEach(func(ref *plumbing.Reference) error {
			mark := "  "
			if head != nil && head.Name() == ref.Name() {
				mark = "* "
			}
			fmt.Fprintf(out, "%s%s\n", mark, ref.Name().Short())
			return nil
		})

	case "remote":
		r, err := git.PlainOpenWithOptions(cwd, &git.PlainOpenOptions{DetectDotGit: true})
		if err != nil {
			return err
		}
		remotes, err := r.Remotes()
		if err != nil {
			return err
		}
		for _, rm := range remotes {
			cfg := rm.Config()
			for _, u := range cfg.URLs {
				fmt.Fprintf(out, "%s\t%s\n", cfg.Name, u)
			}
		}
		return nil

	case "clone":
		if len(args) < 2 {
			return errors.New("usage: git clone URL [DIR]")
		}
		url := args[1]
		dir := ""
		if len(args) >= 3 {
			dir = args[2]
		} else {
			// Derive directory name from URL basename.
			base := url
			for len(base) > 0 && base[len(base)-1] == '/' {
				base = base[:len(base)-1]
			}
			for i := len(base) - 1; i >= 0; i-- {
				if base[i] == '/' {
					base = base[i+1:]
					break
				}
			}
			if len(base) > 4 && base[len(base)-4:] == ".git" {
				base = base[:len(base)-4]
			}
			dir = base
		}
		fmt.Fprintf(out, "Cloning %s into %s...\n", url, dir)
		_, err := git.PlainCloneContext(ctx, dir, false, &git.CloneOptions{
			URL:      url,
			Progress: out,
		})
		return err

	default:
		return fmt.Errorf("git: unsupported subcommand %q (supported: status, log, branch, remote, clone)", args[0])
	}
}

//go:build !godeep && !aix && !plan9 && !wasip1

package sh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/sergi/go-diff/diffmatchpatch"

	"godeep/kernel/proc"
)

func init() {
	builtins["git"] = builtin{
		"git status|diff|log|branch|remote|add|commit|clone|fetch|pull|push|ls-remote: pure-Go git (go-git). HTTPS auth: GH_TOKEN, GITHUB_TOKEN, or settings dev.git/token",
		gitCmd,
	}
}

func gitCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: git status | diff [PATH...] | log [-n N] | branch | remote | add PATH... | commit -m MSG | clone URL [DIR] | fetch | pull | push | ls-remote")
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

	case "diff":
		return gitDiff(out, cwd, args[1:])

	case "add":
		if len(args) < 2 {
			return errors.New("usage: git add PATH...")
		}
		r, err := openGit(cwd)
		if err != nil {
			return err
		}
		wt, err := r.Worktree()
		if err != nil {
			return err
		}
		for _, p := range args[1:] {
			if _, err := wt.Add(p); err != nil {
				return fmt.Errorf("git add %s: %w", p, err)
			}
			fmt.Fprintln(out, p)
		}
		return nil

	case "commit":
		msg, err := gitCommitMessage(args[1:])
		if err != nil {
			return err
		}
		r, err := openGit(cwd)
		if err != nil {
			return err
		}
		wt, err := r.Worktree()
		if err != nil {
			return err
		}
		hash, err := wt.Commit(msg, &git.CommitOptions{Author: gitSignature(r)})
		if err != nil {
			return err
		}
		fmt.Fprintln(out, hash.String())
		return nil

	case "fetch":
		r, err := openGit(cwd)
		if err != nil {
			return err
		}
		err = r.FetchContext(ctx, &git.FetchOptions{Auth: gitAuth(ctx, env), Progress: out})
		return gitUpToDate(out, err)

	case "pull":
		r, err := openGit(cwd)
		if err != nil {
			return err
		}
		wt, err := r.Worktree()
		if err != nil {
			return err
		}
		err = wt.PullContext(ctx, &git.PullOptions{Auth: gitAuth(ctx, env), Progress: out})
		return gitUpToDate(out, err)

	case "push":
		r, err := openGit(cwd)
		if err != nil {
			return err
		}
		err = r.PushContext(ctx, &git.PushOptions{Auth: gitAuth(ctx, env), Progress: out})
		return gitUpToDate(out, err)

	case "ls-remote":
		return gitLsRemote(ctx, env, out, cwd)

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
			Auth:     gitAuth(ctx, env),
			Progress: out,
		})
		return err

	default:
		return fmt.Errorf("git: unsupported subcommand %q (supported: status, diff, log, branch, remote, add, commit, clone, fetch, pull, push, ls-remote)", args[0])
	}
}

func openGit(cwd string) (*git.Repository, error) {
	return git.PlainOpenWithOptions(cwd, &git.PlainOpenOptions{DetectDotGit: true})
}

func gitCommitMessage(args []string) (string, error) {
	if len(args) >= 2 && args[0] == "-m" {
		msg := strings.TrimSpace(strings.Join(args[1:], " "))
		if msg == "" {
			return "", errors.New("usage: git commit -m MESSAGE")
		}
		return msg, nil
	}
	return "", errors.New("usage: git commit -m MESSAGE")
}

func gitSignature(r *git.Repository) *object.Signature {
	name, email := os.Getenv("GIT_AUTHOR_NAME"), os.Getenv("GIT_AUTHOR_EMAIL")
	if cfg, err := r.Config(); err == nil {
		if name == "" {
			name = cfg.User.Name
		}
		if email == "" {
			email = cfg.User.Email
		}
	}
	if name == "" {
		name = "godeep"
	}
	if email == "" {
		email = "godeep@localhost"
	}
	return &object.Signature{Name: name, Email: email, When: time.Now()}
}

// gitAuth is HTTPS basic auth. The token is GH_TOKEN, GITHUB_TOKEN, or
// settings namespace dev.git key token. No token means an anonymous request.
func gitAuth(ctx context.Context, env Env) transport.AuthMethod {
	tok := os.Getenv("GH_TOKEN")
	if tok == "" {
		tok = os.Getenv("GITHUB_TOKEN")
	}
	if tok == "" && env.FS != nil {
		if st, err := godeepDB(ctx, env); err == nil {
			var s string
			if ok, err := st.Get(ctx, "dev.git", "token", &s); err == nil && ok {
				tok = s
			}
		}
	}
	if tok == "" {
		return nil
	}
	return &githttp.BasicAuth{Username: "git", Password: tok}
}

func gitUpToDate(out io.Writer, err error) error {
	if errors.Is(err, git.NoErrAlreadyUpToDate) {
		fmt.Fprintln(out, "already up to date")
		return nil
	}
	return err
}

func gitLsRemote(ctx context.Context, env Env, out io.Writer, cwd string) error {
	r, err := openGit(cwd)
	if err != nil {
		return err
	}
	rem, err := r.Remote("origin")
	if err != nil {
		return err
	}
	refs, err := rem.ListContext(ctx, &git.ListOptions{Auth: gitAuth(ctx, env)})
	if err != nil {
		return err
	}
	// GitHub advertises HEAD as a symref. Its Hash() is zero; the commit is
	// the hash of the target branch, which is what git ls-remote prints.
	byName := make(map[plumbing.ReferenceName]plumbing.Hash, len(refs))
	for _, ref := range refs {
		if !ref.Hash().IsZero() {
			byName[ref.Name()] = ref.Hash()
		}
	}
	for _, ref := range refs {
		name := ref.Name().String()
		if name != "HEAD" && !strings.HasPrefix(name, "refs/heads/") {
			continue
		}
		hash, ok := lsRemoteHash(ref, byName)
		if !ok {
			return fmt.Errorf("git: ls-remote: %s has no commit", name)
		}
		fmt.Fprintf(out, "%s\t%s\n", hash, name)
	}
	return nil
}

func lsRemoteHash(ref *plumbing.Reference, byName map[plumbing.ReferenceName]plumbing.Hash) (string, bool) {
	if !ref.Hash().IsZero() {
		return ref.Hash().String(), true
	}
	if ref.Type() == plumbing.SymbolicReference {
		if h, ok := byName[ref.Target()]; ok && !h.IsZero() {
			return h.String(), true
		}
	}
	return "", false
}

func gitDiff(out io.Writer, cwd string, paths []string) error {
	r, err := openGit(cwd)
	if err != nil {
		return err
	}
	root, err := gitWorkRoot(cwd)
	if err != nil {
		return err
	}
	wt, err := r.Worktree()
	if err != nil {
		return err
	}
	st, err := wt.Status()
	if err != nil {
		return err
	}
	want := map[string]bool{}
	for _, p := range paths {
		want[filepath.ToSlash(p)] = true
	}
	dmp := diffmatchpatch.New()
	for name, fs := range st {
		if len(want) > 0 && !want[name] {
			continue
		}
		if fs.Worktree == git.Untracked || (fs.Worktree == git.Unmodified && fs.Staging == git.Unmodified) {
			continue
		}
		old, _ := gitHeadFile(r, name)
		var now string
		if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name))); err == nil {
			now = string(b)
		}
		if old == now {
			continue
		}
		fmt.Fprintf(out, "--- a/%s\n+++ b/%s\n", name, name)
		fmt.Fprintln(out, dmp.PatchToText(dmp.PatchMake(old, now)))
	}
	return nil
}

func gitWorkRoot(cwd string) (string, error) {
	dir := cwd
	for {
		st, err := os.Stat(filepath.Join(dir, ".git"))
		if err == nil && st.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("git: not a repository")
		}
		dir = parent
	}
}

func gitHeadFile(r *git.Repository, name string) (string, bool) {
	head, err := r.Head()
	if err != nil {
		return "", false
	}
	c, err := r.CommitObject(head.Hash())
	if err != nil {
		return "", false
	}
	f, err := c.File(name)
	if err != nil {
		return "", false
	}
	s, err := f.Contents()
	return s, err == nil
}

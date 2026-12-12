//go:build !aix && !plan9 && !wasip1

package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/go-git/go-billy/v5"
	"github.com/go-git/go-billy/v5/util"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	formatcfg "github.com/go-git/go-git/v5/plumbing/format/config"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/go-git/go-git/v5/storage/memory"
	"github.com/sergi/go-diff/diffmatchpatch"

	_ "golang.org/x/crypto/x509roots/fallback"

	"godeep/kernel/proc"
)

// git is pure-Go git (go-git) as a shell builtin. In a godeep shell it
// works on the shell's volumes (ram:, GODEEPDATA:, host:, disks, 9P
// shares: gitvfs.go) and its network (gittransport.go), so it runs on bare
// metal as well as hosted. Without a namespace (host tests) it uses the
// host's current directory.

const gitUsage = `usage: git COMMAND [ARGS]
  init [--bare] [DIR]               clone [--depth N] [-b BRANCH] URL [DIR]
  status [-s]                       diff [--staged] [PATH...]
  add [-A] PATH...                  rm PATH...
  commit [-a] [--allow-empty] -m MSG
  log [-n N] [--oneline]            show [REV]
  branch [-d] [NAME [START]]        checkout [-b NAME] REV | -- PATH...
  switch [-c] NAME                  merge BRANCH (fast-forward)
  tag [-d] [-a -m MSG] [NAME [REV]] reset [--soft|--mixed|--hard] [REV]
  remote [-v | add NAME URL | remove NAME | get-url NAME | set-url NAME URL]
  fetch [REMOTE]                    pull [REMOTE]
  push [-f] [--tags] [REMOTE [REFSPEC...]]
  ls-remote [REMOTE|URL]            rev-parse [--short|--abbrev-ref|--show-toplevel] [REV]
  config [--global] [-l | KEY [VALUE]]
URLs: https:// (token: GH_TOKEN, GITHUB_TOKEN, or gh auth login), or a godeep path (ram:/x.git, /GODEEPDATA/x).`

func init() {
	builtins["git"] = builtin{
		"git init|clone|status|diff|add|rm|commit|log|show|branch|checkout|switch|merge|tag|reset|remote|fetch|pull|push|ls-remote|rev-parse|config: pure-Go git (go-git) on godeep's volumes; HTTPS auth: GH_TOKEN, GITHUB_TOKEN, or gh auth login",
		gitCmd,
	}
}

// gitRepo is an open repository and where the shell is in it.
type gitRepo struct {
	r      *git.Repository
	wt     billy.Filesystem // the worktree's files; nil: bare
	top    string           // the worktree's top, as the user writes it
	prefix string           // the shell's directory below the top, slash-separated ("" at the top)
}

func openGitRepo(ctx context.Context, env Env) (*gitRepo, error) {
	if env.FS != nil {
		v, err := openVFSGitRepo(ctx, env, ".")
		if err != nil {
			return nil, err
		}
		top := "/" + v.vol
		if v.root != "." {
			top += "/" + v.root
		}
		return &gitRepo{r: v.r, wt: v.wt, top: top, prefix: v.prefix}, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	r, err := git.PlainOpenWithOptions(cwd, &git.PlainOpenOptions{DetectDotGit: true})
	if err != nil {
		return nil, err
	}
	g := &gitRepo{r: r}
	if w, err := r.Worktree(); err == nil {
		g.wt = w.Filesystem
		g.top = w.Filesystem.Root()
		if rel, err := filepath.Rel(realPath(g.top), realPath(cwd)); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			g.prefix = filepath.ToSlash(rel)
		}
	}
	return g, nil
}

// realPath resolves symlinks, so the worktree's top and the shell's
// directory compare equal when one of them goes through a link (macOS's
// /var is /private/var). p itself when it can't be resolved.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// path turns a path the user typed (relative to the shell's directory)
// into a path in the worktree.
func (g *gitRepo) path(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if strings.HasPrefix(p, "/") {
		if strings.HasPrefix(p, strings.TrimSuffix(filepath.ToSlash(g.top), "/")+"/") {
			return strings.TrimPrefix(p, strings.TrimSuffix(filepath.ToSlash(g.top), "/")+"/")
		}
		return strings.TrimPrefix(p, "/")
	}
	return path.Clean(path.Join(g.prefix, p))
}

func (g *gitRepo) worktree() (*git.Worktree, error) {
	if g.wt == nil {
		return nil, errors.New("git: this operation must be run in a work tree (the repository is bare)")
	}
	return g.r.Worktree()
}

func gitCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(env.out(), gitUsage)
		return nil
	}
	out := env.out()
	gctx := withGitEnv(ctx, env)
	sub, args := args[0], args[1:]

	// Commands that don't need a repository.
	switch sub {
	case "init":
		return gitInit(ctx, env, out, args)
	case "clone":
		return gitClone(gctx, env, out, args)
	case "ls-remote":
		if len(args) == 1 && strings.Contains(args[0], ":") || len(args) == 1 && strings.Contains(args[0], "/") {
			return gitLsRemoteURL(gctx, env, out, normalizeGitURL(env, args[0]))
		}
	case "config":
		if len(args) > 0 && args[0] == "--global" {
			return gitConfigGlobal(ctx, env, out, args[1:])
		}
	case "version", "--version":
		fmt.Fprintln(out, "git version 2.0.0 (godeep go-git/v5)")
		return nil
	}

	g, err := openGitRepo(ctx, env)
	if err != nil {
		return err
	}
	r := g.r

	switch sub {
	case "status":
		wt, err := g.worktree()
		if err != nil {
			return err
		}
		st, err := wt.Status()
		if err != nil {
			return err
		}
		short := len(args) > 0 && (args[0] == "-s" || args[0] == "--short" || args[0] == "--porcelain")
		if !short {
			if head, err := r.Head(); err == nil {
				if head.Name().IsBranch() {
					fmt.Fprintf(out, "On branch %s (%s)\n", head.Name().Short(), head.Hash().String()[:7])
				} else {
					fmt.Fprintf(out, "HEAD detached at %s\n", head.Hash().String()[:7])
				}
			} else if ref, err := r.Storer.Reference(plumbing.HEAD); err == nil {
				fmt.Fprintf(out, "On branch %s\n\nNo commits yet\n", ref.Target().Short())
			}
		}
		if st.IsClean() {
			if !short {
				fmt.Fprintln(out, "nothing to commit, working tree clean")
			}
			return nil
		}
		fmt.Fprint(out, st.String())
		return nil

	case "log":
		return gitLog(r, out, args)

	case "show":
		rev := "HEAD"
		if len(args) > 0 {
			rev = args[0]
		}
		return gitShow(r, out, rev)

	case "branch":
		return gitBranch(r, out, args)

	case "remote":
		return gitRemote(env, r, out, args)

	case "diff":
		return gitDiff(g, out, args)

	case "add":
		if len(args) == 0 {
			return errors.New("usage: git add [-A] PATH...")
		}
		wt, err := g.worktree()
		if err != nil {
			return err
		}
		for _, a := range args {
			if a == "-A" || a == "--all" || a == "." && g.prefix == "" {
				if err := wt.AddWithOptions(&git.AddOptions{All: true}); err != nil {
					return fmt.Errorf("git add: %w", err)
				}
				continue
			}
			if strings.HasPrefix(a, "-") {
				return fmt.Errorf("git add: unknown option %s", a)
			}
			if _, err := wt.Add(g.path(a)); err != nil {
				return fmt.Errorf("git add %s: %w", a, err)
			}
		}
		return nil

	case "rm":
		if len(args) == 0 {
			return errors.New("usage: git rm PATH...")
		}
		wt, err := g.worktree()
		if err != nil {
			return err
		}
		for _, a := range args {
			if a == "-r" || a == "-f" || a == "--cached" {
				continue
			}
			if _, err := wt.Remove(g.path(a)); err != nil {
				return fmt.Errorf("git rm %s: %w", a, err)
			}
			fmt.Fprintf(out, "rm '%s'\n", g.path(a))
		}
		return nil

	case "commit":
		msg, all, empty, err := gitCommitArgs(args)
		if err != nil {
			return err
		}
		wt, err := g.worktree()
		if err != nil {
			return err
		}
		sig := gitSignature(ctx, env, r)
		hash, err := wt.Commit(msg, &git.CommitOptions{Author: sig, Committer: sig, All: all, AllowEmptyCommits: empty})
		if err != nil {
			return err
		}
		branch := "HEAD"
		if head, err := r.Head(); err == nil && head.Name().IsBranch() {
			branch = head.Name().Short()
		}
		first, _, _ := strings.Cut(msg, "\n")
		fmt.Fprintf(out, "[%s %s] %s\n", branch, hash.String()[:7], first)
		return nil

	case "checkout", "switch":
		return gitCheckout(g, out, sub, args)

	case "merge":
		return gitMerge(g, out, args)

	case "tag":
		return gitTag(ctx, env, r, out, args)

	case "reset":
		return gitReset(g, out, args)

	case "rev-parse":
		return gitRevParse(g, out, args)

	case "config":
		return gitConfig(r, out, args)

	case "fetch":
		remote := gitRemoteArg(args)
		err := r.FetchContext(gctx, &git.FetchOptions{RemoteName: remote, Auth: gitAuthFor(ctx, env, gitRemoteURL(r, remote)), Progress: out})
		return gitUpToDate(out, err)

	case "pull":
		wt, err := g.worktree()
		if err != nil {
			return err
		}
		remote := gitRemoteArg(args)
		err = wt.PullContext(gctx, &git.PullOptions{RemoteName: remote, Auth: gitAuthFor(ctx, env, gitRemoteURL(r, remote)), Progress: out})
		return gitUpToDate(out, err)

	case "push":
		opts := &git.PushOptions{RemoteName: "origin", Progress: out}
		var rest []string
		for _, a := range args {
			switch a {
			case "-f", "--force":
				opts.Force = true
			case "--tags":
				opts.RefSpecs = append(opts.RefSpecs, "refs/tags/*:refs/tags/*")
			case "-u", "--set-upstream":
			default:
				rest = append(rest, a)
			}
		}
		if len(rest) > 0 {
			opts.RemoteName = rest[0]
			for _, rs := range rest[1:] {
				opts.RefSpecs = append(opts.RefSpecs, config.RefSpec(gitRefSpec(rs)))
			}
		}
		if len(opts.RefSpecs) > 0 && !gitHasBranchSpec(opts.RefSpecs) && len(rest) <= 1 {
			if head, err := r.Head(); err == nil && head.Name().IsBranch() {
				opts.RefSpecs = append(opts.RefSpecs, config.RefSpec(head.Name().String()+":"+head.Name().String()))
			}
		}
		opts.Auth = gitAuthFor(ctx, env, gitRemoteURL(r, opts.RemoteName))
		return gitUpToDate(out, r.PushContext(gctx, opts))

	case "ls-remote":
		remote := gitRemoteArg(args)
		u := gitRemoteURL(r, remote)
		if u == "" {
			return fmt.Errorf("git: no remote %q", remote)
		}
		return gitLsRemoteURL(gctx, env, out, u)
	}
	return fmt.Errorf("git: unsupported subcommand %q (git help)", sub)
}

func gitRemoteArg(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return "origin"
}

func gitRemoteURL(r *git.Repository, name string) string {
	rem, err := r.Remote(name)
	if err != nil || len(rem.Config().URLs) == 0 {
		return ""
	}
	return rem.Config().URLs[0]
}

// gitRefSpec expands push's short forms: "main" pushes refs/heads/main,
// "a:b" pushes branch a to branch b.
func gitRefSpec(s string) string {
	force := strings.HasPrefix(s, "+")
	s = strings.TrimPrefix(s, "+")
	src, dst, ok := strings.Cut(s, ":")
	if !ok {
		dst = src
	}
	full := func(n string) string {
		if n == "" || strings.HasPrefix(n, "refs/") {
			return n
		}
		return "refs/heads/" + n
	}
	out := full(src) + ":" + full(dst)
	if force {
		out = "+" + out
	}
	return out
}

func gitHasBranchSpec(specs []config.RefSpec) bool {
	for _, s := range specs {
		if strings.Contains(string(s), "refs/heads/") {
			return true
		}
	}
	return false
}

func gitInit(ctx context.Context, env Env, out io.Writer, args []string) error {
	bare := false
	dir := "."
	for _, a := range args {
		switch {
		case a == "--bare":
			bare = true
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("git init: unknown option %s", a)
		default:
			dir = a
		}
	}
	if env.FS == nil {
		if _, err := git.PlainInit(dir, bare); err != nil {
			return err
		}
		fmt.Fprintf(out, "Initialized empty Git repository in %s\n", dir)
		return nil
	}
	vol, rel, volName, err := vfsGitDir(ctx, env, dir)
	if err != nil {
		return err
	}
	where := volName + ":/" + strings.TrimPrefix(rel, ".")
	if bare {
		if _, err := git.Init(filesystem.NewStorage(newVFSBilly(vol, rel), cache.NewObjectLRUDefault()), nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "Initialized empty Git repository in %s\n", where)
		return nil
	}
	wt := newVFSBilly(vol, rel)
	dot, _ := wt.Chroot(".git")
	if _, err := git.Init(filesystem.NewStorage(dot, cache.NewObjectLRUDefault()), wt); err != nil {
		return err
	}
	fmt.Fprintf(out, "Initialized empty Git repository in %s/.git/\n", strings.TrimSuffix(where, "/"))
	return nil
}

func gitClone(ctx context.Context, env Env, out io.Writer, args []string) error {
	var url, dir, branch string
	depth := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--depth" && i+1 < len(args):
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 {
				return fmt.Errorf("git clone: bad depth %q", args[i])
			}
			depth = n
		case (a == "-b" || a == "--branch") && i+1 < len(args):
			i++
			branch = args[i]
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("git clone: unknown option %s", a)
		case url == "":
			url = a
		case dir == "":
			dir = a
		}
	}
	if url == "" {
		return errors.New("usage: git clone [--depth N] [-b BRANCH] URL [DIR]")
	}
	if dir == "" {
		dir = gitCloneDir(url)
	}
	u := normalizeGitURL(env, url)
	opts := &git.CloneOptions{URL: u, Auth: gitAuthFor(ctx, env, u), Progress: out, Depth: depth}
	if branch != "" {
		opts.ReferenceName = plumbing.NewBranchReferenceName(branch)
		opts.SingleBranch = true
	}
	fmt.Fprintf(out, "Cloning into '%s'...\n", dir)
	if env.FS == nil {
		_, err := git.PlainCloneContext(ctx, dir, false, opts)
		return err
	}
	vol, rel, _, err := vfsGitDir(ctx, env, dir)
	if err != nil {
		return err
	}
	wt := newVFSBilly(vol, rel)
	if ents, _ := wt.ReadDir("."); len(ents) > 0 {
		return fmt.Errorf("git clone: destination path '%s' already exists and is not an empty directory", dir)
	}
	dot, _ := wt.Chroot(".git")
	_, err = git.CloneContext(ctx, filesystem.NewStorage(dot, cache.NewObjectLRUDefault()), wt, opts)
	return err
}

// gitCloneDir is the directory clone makes: the URL's last element
// without .git.
func gitCloneDir(url string) string {
	base := strings.TrimRight(strings.ReplaceAll(url, "\\", "/"), "/")
	if i := strings.LastIndexAny(base, "/:"); i >= 0 {
		base = base[i+1:]
	}
	base = strings.TrimSuffix(base, ".git")
	if base == "" {
		base = "repo"
	}
	return base
}

func gitCommitArgs(args []string) (msg string, all, empty bool, err error) {
	var msgs []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "-a", "--all":
			all = true
		case "--allow-empty":
			empty = true
		case "-m", "--message", "-am":
			if a == "-am" {
				all = true
			}
			if i+1 >= len(args) {
				return "", false, false, errors.New("usage: git commit [-a] -m MESSAGE")
			}
			i++
			msgs = append(msgs, args[i])
		default:
			if strings.HasPrefix(a, "-m") && len(a) > 2 {
				msgs = append(msgs, a[2:])
				continue
			}
			// The old builtin's form: git commit -m several words.
			if len(msgs) > 0 && !strings.HasPrefix(a, "-") {
				msgs[len(msgs)-1] += " " + a
				continue
			}
			return "", false, false, fmt.Errorf("git commit: unexpected %q (usage: git commit [-a] -m MESSAGE)", a)
		}
	}
	msg = strings.TrimSpace(strings.Join(msgs, "\n\n"))
	if msg == "" {
		return "", false, false, errors.New("usage: git commit [-a] -m MESSAGE")
	}
	return msg, all, empty, nil
}

// gitSignature: GIT_AUTHOR_NAME/EMAIL, the repository's user.name/email,
// git config --global (godeep.db), else godeep@localhost. Dated by the
// kernel's wall clock.
func gitSignature(ctx context.Context, env Env, r *git.Repository) *object.Signature {
	name, email := shellEnvVar(env, "GIT_AUTHOR_NAME"), shellEnvVar(env, "GIT_AUTHOR_EMAIL")
	if cfg, err := r.Config(); err == nil {
		if name == "" {
			name = cfg.User.Name
		}
		if email == "" {
			email = cfg.User.Email
		}
	}
	if name == "" || email == "" {
		if st, err := ghStore(ctx, env); err == nil {
			var s string
			if name == "" {
				if ok, _ := st.Get(ctx, ghNS, "user.name", &s); ok {
					name = s
				}
			}
			if email == "" {
				if ok, _ := st.Get(ctx, ghNS, "user.email", &s); ok {
					email = s
				}
			}
		}
	}
	if name == "" {
		name = "godeep"
	}
	if email == "" {
		email = "godeep@localhost"
	}
	return &object.Signature{Name: name, Email: email, When: wallNow(env)()}
}

// gitAuthFor is HTTPS basic auth with gh's token (GH_TOKEN, GITHUB_TOKEN,
// or gh auth login's, in godeep.db); nothing for other URLs or without one.
func gitAuthFor(ctx context.Context, env Env, url string) transport.AuthMethod {
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return nil
	}
	tok, _ := ghToken(ctx, env)
	if tok == "" {
		return nil
	}
	return &githttp.BasicAuth{Username: "x-access-token", Password: tok}
}

func gitUpToDate(out io.Writer, err error) error {
	if errors.Is(err, git.NoErrAlreadyUpToDate) {
		fmt.Fprintln(out, "already up to date")
		return nil
	}
	return err
}

func gitLog(r *git.Repository, out io.Writer, args []string) error {
	limit, oneline := 10, false
	from := plumbing.ZeroHash
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-n" && i+1 < len(args):
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil {
				return fmt.Errorf("git log: bad count %q", args[i])
			}
			limit = n
		case a == "--oneline":
			oneline = true
		case len(a) > 1 && a[0] == '-' && a[1] >= '0' && a[1] <= '9':
			n, err := strconv.Atoi(a[1:])
			if err != nil {
				return fmt.Errorf("git log: bad option %s", a)
			}
			limit = n
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("git log: unknown option %s", a)
		default:
			h, err := r.ResolveRevision(plumbing.Revision(a))
			if err != nil {
				return err
			}
			from = *h
		}
	}
	it, err := r.Log(&git.LogOptions{From: from})
	if err != nil {
		return err
	}
	defer it.Close()
	for count := 0; count < limit; count++ {
		c, err := it.Next()
		if err != nil {
			break
		}
		first, _, _ := strings.Cut(c.Message, "\n")
		if oneline {
			fmt.Fprintf(out, "%s %s\n", c.Hash.String()[:7], first)
		} else {
			fmt.Fprintf(out, "%s %s %s\n", c.Hash.String()[:7], c.Author.When.Format("2006-01-02"), first)
		}
	}
	return nil
}

func gitShow(r *git.Repository, out io.Writer, rev string) error {
	h, err := r.ResolveRevision(plumbing.Revision(rev))
	if err != nil {
		return err
	}
	c, err := r.CommitObject(*h)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "commit %s\nAuthor: %s <%s>\nDate:   %s\n\n", c.Hash, c.Author.Name, c.Author.Email, c.Author.When.Format("Mon Jan 2 15:04:05 2006 -0700"))
	for _, l := range strings.Split(strings.TrimRight(c.Message, "\n"), "\n") {
		fmt.Fprintf(out, "    %s\n", l)
	}
	fmt.Fprintln(out)
	tree, err := c.Tree()
	if err != nil {
		return err
	}
	var parent *object.Tree
	if c.NumParents() > 0 {
		p, err := c.Parent(0)
		if err != nil {
			return err
		}
		if parent, err = p.Tree(); err != nil {
			return err
		}
	}
	changes, err := object.DiffTree(parent, tree)
	if err != nil {
		return err
	}
	patch, err := changes.Patch()
	if err != nil {
		return err
	}
	fmt.Fprint(out, patch.String())
	return nil
}

func gitBranch(r *git.Repository, out io.Writer, args []string) error {
	if len(args) == 0 || args[0] == "-a" || args[0] == "--list" {
		head, _ := r.Head()
		var names []string
		refs, err := r.References()
		if err != nil {
			return err
		}
		refs.ForEach(func(ref *plumbing.Reference) error {
			if ref.Name().IsBranch() || len(args) > 0 && args[0] == "-a" && ref.Name().IsRemote() {
				names = append(names, ref.Name().String())
			}
			return nil
		})
		sort.Strings(names)
		for _, n := range names {
			mark := "  "
			if head != nil && head.Name().String() == n {
				mark = "* "
			}
			fmt.Fprintf(out, "%s%s\n", mark, plumbing.ReferenceName(n).Short())
		}
		return nil
	}
	switch args[0] {
	case "-d", "-D", "--delete":
		if len(args) < 2 {
			return errors.New("usage: git branch -d NAME")
		}
		for _, n := range args[1:] {
			name := plumbing.NewBranchReferenceName(n)
			if head, err := r.Head(); err == nil && head.Name() == name {
				return fmt.Errorf("git branch: cannot delete branch '%s' checked out", n)
			}
			if _, err := r.Reference(name, false); err != nil {
				return fmt.Errorf("git branch: branch '%s' not found", n)
			}
			if err := r.Storer.RemoveReference(name); err != nil {
				return err
			}
			_ = r.DeleteBranch(n) // its [branch] config, if any
			fmt.Fprintf(out, "Deleted branch %s\n", n)
		}
		return nil
	}
	if strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("git branch: unknown option %s", args[0])
	}
	start := "HEAD"
	if len(args) > 1 {
		start = args[1]
	}
	h, err := r.ResolveRevision(plumbing.Revision(start))
	if err != nil {
		return err
	}
	name := plumbing.NewBranchReferenceName(args[0])
	if _, err := r.Reference(name, false); err == nil {
		return fmt.Errorf("git branch: a branch named '%s' already exists", args[0])
	}
	return r.Storer.SetReference(plumbing.NewHashReference(name, *h))
}

func gitCheckout(g *gitRepo, out io.Writer, sub string, args []string) error {
	wt, err := g.worktree()
	if err != nil {
		return err
	}
	r := g.r
	create, force := false, false
	var rest, paths []string
	for i, a := range args {
		switch {
		case a == "--":
			paths = args[i+1:]
		case a == "-b" || a == "-c" || a == "-B" || a == "-C":
			create = true
		case a == "-f" || a == "--force":
			force = true
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("git %s: unknown option %s", sub, a)
		default:
			rest = append(rest, a)
			continue
		}
		if a == "--" {
			break
		}
	}
	if len(paths) > 0 {
		return gitRestorePaths(g, out, paths)
	}
	if len(rest) == 0 {
		return fmt.Errorf("usage: git %s [-%s] NAME", sub, map[bool]string{true: "b", false: "c"}[sub == "checkout"])
	}
	target := rest[0]
	if create {
		start := plumbing.ZeroHash
		if len(rest) > 1 {
			h, err := r.ResolveRevision(plumbing.Revision(rest[1]))
			if err != nil {
				return err
			}
			start = *h
		}
		err := wt.Checkout(&git.CheckoutOptions{Branch: plumbing.NewBranchReferenceName(target), Create: true, Hash: start, Keep: true})
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Switched to a new branch '%s'\n", target)
		return nil
	}
	branch := plumbing.NewBranchReferenceName(target)
	if _, err := r.Reference(branch, false); err == nil {
		if err := wt.Checkout(&git.CheckoutOptions{Branch: branch, Force: force}); err != nil {
			return err
		}
		fmt.Fprintf(out, "Switched to branch '%s'\n", target)
		return nil
	}
	// A branch only the remote has: make a local one there.
	if ref, err := r.Reference(plumbing.NewRemoteReferenceName("origin", target), true); err == nil {
		if err := wt.Checkout(&git.CheckoutOptions{Branch: branch, Create: true, Hash: ref.Hash(), Force: force}); err != nil {
			return err
		}
		fmt.Fprintf(out, "branch '%s' set up to track 'origin/%s'.\nSwitched to a new branch '%s'\n", target, target, target)
		return nil
	}
	if sub == "switch" {
		return fmt.Errorf("git switch: invalid reference: %s", target)
	}
	h, err := r.ResolveRevision(plumbing.Revision(target))
	if err != nil {
		// git checkout PATH: restore it.
		if _, serr := g.wt.Stat(g.path(target)); serr == nil {
			return gitRestorePaths(g, out, rest)
		}
		return err
	}
	if err := wt.Checkout(&git.CheckoutOptions{Hash: *h, Force: force}); err != nil {
		return err
	}
	fmt.Fprintf(out, "HEAD is now at %s\n", h.String()[:7])
	return nil
}

// gitRestorePaths puts files back as HEAD has them.
func gitRestorePaths(g *gitRepo, out io.Writer, paths []string) error {
	for _, p := range paths {
		name := g.path(p)
		data, ok := gitHeadFile(g.r, name)
		if !ok {
			return fmt.Errorf("git checkout: pathspec '%s' did not match any file known to git", p)
		}
		if err := util.WriteFile(g.wt, name, []byte(data), 0o644); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "Updated %d path(s) from HEAD\n", len(paths))
	return nil
}

func gitMerge(g *gitRepo, out io.Writer, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: git merge BRANCH (fast-forward only)")
	}
	wt, err := g.worktree()
	if err != nil {
		return err
	}
	h, err := g.r.ResolveRevision(plumbing.Revision(args[0]))
	if err != nil {
		return err
	}
	head, err := g.r.Head()
	if err != nil {
		return err
	}
	if head.Hash() == *h {
		fmt.Fprintln(out, "Already up to date.")
		return nil
	}
	theirs, err := g.r.CommitObject(*h)
	if err != nil {
		return err
	}
	ours, err := g.r.CommitObject(head.Hash())
	if err != nil {
		return err
	}
	if ok, err := ours.IsAncestor(theirs); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("git merge: not possible to fast-forward %s to %s (only fast-forward merges are supported)", head.Name().Short(), args[0])
	}
	if err := wt.Reset(&git.ResetOptions{Commit: *h, Mode: git.MergeReset}); err != nil {
		return err
	}
	fmt.Fprintf(out, "Updating %s..%s\nFast-forward\n", head.Hash().String()[:7], h.String()[:7])
	return nil
}

func gitTag(ctx context.Context, env Env, r *git.Repository, out io.Writer, args []string) error {
	var annotate, del bool
	var msg string
	var rest []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-a":
			annotate = true
		case a == "-d" || a == "--delete":
			del = true
		case a == "-m" && i+1 < len(args):
			i++
			msg, annotate = args[i], true
		case a == "-l" || a == "--list":
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("git tag: unknown option %s", a)
		default:
			rest = append(rest, a)
		}
	}
	if len(rest) == 0 {
		tags, err := r.Tags()
		if err != nil {
			return err
		}
		var names []string
		tags.ForEach(func(ref *plumbing.Reference) error {
			names = append(names, ref.Name().Short())
			return nil
		})
		sort.Strings(names)
		for _, n := range names {
			fmt.Fprintln(out, n)
		}
		return nil
	}
	if del {
		for _, n := range rest {
			if err := r.DeleteTag(n); err != nil {
				return fmt.Errorf("git tag: %s: %w", n, err)
			}
			fmt.Fprintf(out, "Deleted tag '%s'\n", n)
		}
		return nil
	}
	rev := "HEAD"
	if len(rest) > 1 {
		rev = rest[1]
	}
	h, err := r.ResolveRevision(plumbing.Revision(rev))
	if err != nil {
		return err
	}
	var opts *git.CreateTagOptions
	if annotate {
		if msg == "" {
			return errors.New("git tag: -a needs -m MESSAGE")
		}
		opts = &git.CreateTagOptions{Tagger: gitSignature(ctx, env, r), Message: msg}
	}
	_, err = r.CreateTag(rest[0], *h, opts)
	return err
}

func gitReset(g *gitRepo, out io.Writer, args []string) error {
	wt, err := g.worktree()
	if err != nil {
		return err
	}
	mode := git.MixedReset
	rev := "HEAD"
	for _, a := range args {
		switch a {
		case "--hard":
			mode = git.HardReset
		case "--soft":
			mode = git.SoftReset
		case "--mixed":
			mode = git.MixedReset
		default:
			if strings.HasPrefix(a, "-") {
				return fmt.Errorf("git reset: unknown option %s", a)
			}
			rev = a
		}
	}
	h, err := g.r.ResolveRevision(plumbing.Revision(rev))
	if err != nil {
		return err
	}
	if err := wt.Reset(&git.ResetOptions{Commit: *h, Mode: mode}); err != nil {
		return err
	}
	if mode == git.HardReset {
		c, err := g.r.CommitObject(*h)
		if err == nil {
			first, _, _ := strings.Cut(c.Message, "\n")
			fmt.Fprintf(out, "HEAD is now at %s %s\n", h.String()[:7], first)
		}
	}
	return nil
}

func gitRevParse(g *gitRepo, out io.Writer, args []string) error {
	short, abbrev := false, false
	var revs []string
	for _, a := range args {
		switch a {
		case "--short":
			short = true
		case "--abbrev-ref":
			abbrev = true
		case "--show-toplevel":
			if g.wt == nil {
				return errors.New("git rev-parse: this operation must be run in a work tree")
			}
			fmt.Fprintln(out, g.top)
		case "--is-inside-work-tree":
			fmt.Fprintln(out, g.wt != nil)
		case "--is-bare-repository":
			fmt.Fprintln(out, g.wt == nil)
		case "--show-prefix":
			if g.prefix != "" {
				fmt.Fprintln(out, g.prefix+"/")
			} else {
				fmt.Fprintln(out)
			}
		case "--git-dir":
			if g.wt == nil {
				fmt.Fprintln(out, ".")
			} else {
				fmt.Fprintln(out, ".git")
			}
		default:
			if strings.HasPrefix(a, "-") {
				return fmt.Errorf("git rev-parse: unknown option %s", a)
			}
			revs = append(revs, a)
		}
	}
	for _, rev := range revs {
		if abbrev {
			if rev == "HEAD" {
				ref, err := g.r.Storer.Reference(plumbing.HEAD)
				if err != nil {
					return err
				}
				if ref.Type() == plumbing.SymbolicReference {
					fmt.Fprintln(out, ref.Target().Short())
				} else {
					fmt.Fprintln(out, "HEAD")
				}
				continue
			}
			fmt.Fprintln(out, rev)
			continue
		}
		h, err := g.r.ResolveRevision(plumbing.Revision(rev))
		if err != nil {
			return err
		}
		s := h.String()
		if short {
			s = s[:7]
		}
		fmt.Fprintln(out, s)
	}
	return nil
}

func gitRemote(env Env, r *git.Repository, out io.Writer, args []string) error {
	if len(args) == 0 || args[0] == "-v" {
		remotes, err := r.Remotes()
		if err != nil {
			return err
		}
		sort.Slice(remotes, func(i, j int) bool { return remotes[i].Config().Name < remotes[j].Config().Name })
		for _, rm := range remotes {
			cfg := rm.Config()
			if len(args) == 0 {
				fmt.Fprintln(out, cfg.Name)
				continue
			}
			for _, u := range cfg.URLs {
				fmt.Fprintf(out, "%s\t%s (fetch)\n%s\t%s (push)\n", cfg.Name, u, cfg.Name, u)
			}
		}
		return nil
	}
	need := func(n int, usage string) error {
		if len(args) != n {
			return errors.New("usage: git remote " + usage)
		}
		return nil
	}
	switch args[0] {
	case "add":
		if err := need(3, "add NAME URL"); err != nil {
			return err
		}
		_, err := r.CreateRemote(&config.RemoteConfig{Name: args[1], URLs: []string{normalizeGitURL(env, args[2])}})
		return err
	case "remove", "rm":
		if err := need(2, "remove NAME"); err != nil {
			return err
		}
		return r.DeleteRemote(args[1])
	case "get-url":
		if err := need(2, "get-url NAME"); err != nil {
			return err
		}
		u := gitRemoteURL(r, args[1])
		if u == "" {
			return fmt.Errorf("git remote: no such remote '%s'", args[1])
		}
		fmt.Fprintln(out, u)
		return nil
	case "set-url":
		if err := need(3, "set-url NAME URL"); err != nil {
			return err
		}
		cfg, err := r.Config()
		if err != nil {
			return err
		}
		rc, ok := cfg.Remotes[args[1]]
		if !ok {
			return fmt.Errorf("git remote: no such remote '%s'", args[1])
		}
		rc.URLs = []string{normalizeGitURL(env, args[2])}
		return r.SetConfig(cfg)
	}
	return fmt.Errorf("git remote: unknown subcommand %s", args[0])
}

// gitConfigKey splits section[.subsection].key.
func gitConfigKey(key string) (sec, sub, opt string, err error) {
	i, j := strings.IndexByte(key, '.'), strings.LastIndexByte(key, '.')
	if i <= 0 || j == len(key)-1 {
		return "", "", "", fmt.Errorf("git config: key does not contain a section: %s", key)
	}
	sec, opt = key[:i], key[j+1:]
	if i != j {
		sub = key[i+1 : j]
	}
	return sec, sub, opt, nil
}

func gitConfig(r *git.Repository, out io.Writer, args []string) error {
	cfg, err := r.Config()
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "-l" || args[0] == "--list" {
		for _, s := range cfg.Raw.Sections {
			for _, o := range s.Options {
				fmt.Fprintf(out, "%s.%s=%s\n", s.Name, o.Key, o.Value)
			}
			for _, ss := range s.Subsections {
				for _, o := range ss.Options {
					fmt.Fprintf(out, "%s.%s.%s=%s\n", s.Name, ss.Name, o.Key, o.Value)
				}
			}
		}
		return nil
	}
	unset := args[0] == "--unset"
	if unset {
		args = args[1:]
	}
	if args[0] == "--local" {
		args = args[1:]
	}
	if len(args) == 0 || len(args) > 2 {
		return errors.New("usage: git config [--global] [-l | KEY [VALUE] | --unset KEY]")
	}
	sec, sub, opt, err := gitConfigKey(args[0])
	if err != nil {
		return err
	}
	if len(args) == 1 && !unset {
		var v string
		if sub == "" {
			v = cfg.Raw.Section(sec).Option(opt)
		} else {
			v = cfg.Raw.Section(sec).Subsection(sub).Option(opt)
		}
		if v == "" {
			return statusErr(1)
		}
		fmt.Fprintln(out, v)
		return nil
	}
	s := cfg.Raw.Section(sec)
	switch {
	case unset && sub == "":
		s.RemoveOption(opt)
	case unset:
		s.Subsection(sub).RemoveOption(opt)
	case sub == "":
		s.SetOption(opt, args[1])
	default:
		s.Subsection(sub).SetOption(opt, args[1])
	}
	// Re-read the raw file so the typed fields (user, remotes) agree with
	// it: SetConfig writes those over the raw sections.
	var buf bytes.Buffer
	if err := formatcfg.NewEncoder(&buf).Encode(cfg.Raw); err != nil {
		return err
	}
	ncfg := config.NewConfig()
	if err := ncfg.Unmarshal(buf.Bytes()); err != nil {
		return err
	}
	return r.SetConfig(ncfg)
}

// gitConfigGlobal keeps user.name and user.email in godeep.db (there is
// no ~/.gitconfig on godeep).
func gitConfigGlobal(ctx context.Context, env Env, out io.Writer, args []string) error {
	st, err := ghStore(ctx, env)
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "-l" || args[0] == "--list" {
		for _, k := range []string{"user.name", "user.email"} {
			var s string
			if ok, _ := st.Get(ctx, ghNS, k, &s); ok {
				fmt.Fprintf(out, "%s=%s\n", k, s)
			}
		}
		return nil
	}
	if args[0] != "user.name" && args[0] != "user.email" {
		return errors.New("git config --global: only user.name and user.email (kept in godeep.db)")
	}
	if len(args) == 1 {
		var s string
		ok, err := st.Get(ctx, ghNS, args[0], &s)
		if err != nil {
			return err
		}
		if !ok {
			return statusErr(1)
		}
		fmt.Fprintln(out, s)
		return nil
	}
	return st.Put(ctx, ghNS, args[0], strings.Join(args[1:], " "))
}

func gitLsRemoteURL(ctx context.Context, env Env, out io.Writer, url string) error {
	rem := git.NewRemote(memory.NewStorage(), &config.RemoteConfig{Name: "anonymous", URLs: []string{url}})
	refs, err := rem.ListContext(ctx, &git.ListOptions{Auth: gitAuthFor(ctx, env, url)})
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
	sort.Slice(refs, func(i, j int) bool {
		if (refs[i].Name() == plumbing.HEAD) != (refs[j].Name() == plumbing.HEAD) {
			return refs[i].Name() == plumbing.HEAD
		}
		return refs[i].Name() < refs[j].Name()
	})
	for _, ref := range refs {
		hash, ok := lsRemoteHash(ref, byName)
		if !ok {
			continue
		}
		fmt.Fprintf(out, "%s\t%s\n", hash, ref.Name())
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

func gitDiff(g *gitRepo, out io.Writer, args []string) error {
	wt, err := g.worktree()
	if err != nil {
		return err
	}
	staged := false
	want := map[string]bool{}
	for _, a := range args {
		switch {
		case a == "--staged" || a == "--cached":
			staged = true
		case a == "--":
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("git diff: unknown option %s", a)
		default:
			want[g.path(a)] = true
		}
	}
	st, err := wt.Status()
	if err != nil {
		return err
	}
	names := make([]string, 0, len(st))
	for name := range st {
		names = append(names, name)
	}
	sort.Strings(names)
	idx, err := g.r.Storer.Index()
	if err != nil {
		return err
	}
	indexed := map[string]plumbing.Hash{}
	for _, e := range idx.Entries {
		indexed[e.Name] = e.Hash
	}
	blob := func(h plumbing.Hash) string {
		b, err := g.r.BlobObject(h)
		if err != nil {
			return ""
		}
		rd, err := b.Reader()
		if err != nil {
			return ""
		}
		defer rd.Close()
		data, _ := io.ReadAll(rd)
		return string(data)
	}
	for _, name := range names {
		fs := st[name]
		if len(want) > 0 && !want[name] {
			continue
		}
		var old, now string
		if staged {
			if fs.Staging == git.Unmodified || fs.Staging == git.Untracked {
				continue
			}
			old, _ = gitHeadFile(g.r, name)
			if h, ok := indexed[name]; ok {
				now = blob(h)
			}
		} else {
			if fs.Worktree == git.Unmodified || fs.Worktree == git.Untracked {
				continue
			}
			if h, ok := indexed[name]; ok {
				old = blob(h)
			}
			if b, err := util.ReadFile(g.wt, name); err == nil {
				now = string(b)
			}
		}
		if old == now {
			continue
		}
		fmt.Fprintf(out, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n", name, name, name, name)
		fmt.Fprint(out, unifiedDiff(old, now, 3))
	}
	return nil
}

// unifiedDiff is old -> new as unified diff hunks (with n lines of context).
func unifiedDiff(old, new string, n int) string {
	dmp := diffmatchpatch.New()
	a, b, lines := dmp.DiffLinesToChars(old, new)
	diffs := dmp.DiffCharsToLines(dmp.DiffMain(a, b, false), lines)
	type line struct {
		op byte
		s  string
	}
	var ls []line
	for _, d := range diffs {
		op := byte(' ')
		switch d.Type {
		case diffmatchpatch.DiffInsert:
			op = '+'
		case diffmatchpatch.DiffDelete:
			op = '-'
		}
		text := d.Text
		for text != "" {
			i := strings.IndexByte(text, '\n')
			if i < 0 {
				ls = append(ls, line{op, text})
				break
			}
			ls = append(ls, line{op, text[:i+1]})
			text = text[i+1:]
		}
	}
	// oldNo[i], newNo[i]: line numbers before ls[i].
	oldNo, newNo := make([]int, len(ls)+1), make([]int, len(ls)+1)
	for i, l := range ls {
		oldNo[i+1], newNo[i+1] = oldNo[i], newNo[i]
		if l.op != '+' {
			oldNo[i+1]++
		}
		if l.op != '-' {
			newNo[i+1]++
		}
	}
	var sb strings.Builder
	for i := 0; i < len(ls); {
		for i < len(ls) && ls[i].op == ' ' {
			i++
		}
		if i == len(ls) {
			break
		}
		start := max(0, i-n)
		last := i
		for j := i; j < len(ls); j++ {
			if ls[j].op != ' ' {
				last = j
			} else if j-last > 2*n {
				break
			}
		}
		end := min(len(ls), last+n+1)
		oc, nc := oldNo[end]-oldNo[start], newNo[end]-newNo[start]
		os, ns := oldNo[start]+1, newNo[start]+1
		if oc == 0 {
			os--
		}
		if nc == 0 {
			ns--
		}
		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", os, oc, ns, nc)
		for _, l := range ls[start:end] {
			sb.WriteByte(l.op)
			sb.WriteString(l.s)
			if !strings.HasSuffix(l.s, "\n") {
				sb.WriteString("\n\\ No newline at end of file\n")
			}
		}
		i = end
	}
	return sb.String()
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

var _ storer.Storer = (*filesystem.Storage)(nil)

package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"

	"godeep/internal/merge3"
	"godeep/internal/sqlmerge"
)

// What git keeps in the repository between a merge that stopped at conflicts
// and the commit that ends it.
const (
	gitMergeHead = plumbing.ReferenceName("MERGE_HEAD")
	gitOrigHead  = plumbing.ReferenceName("ORIG_HEAD")
)

// gitMerge joins another branch into the current one: by moving the branch
// when it has nothing of its own, else with a three-way merge (go-git has
// only the first). Conflicts are left in the files, as git leaves them.
func gitMerge(ctx context.Context, env Env, g *gitRepo, out io.Writer, args []string) error {
	if len(args) == 1 && args[0] == "--abort" {
		return gitMergeAbort(g, out)
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return errors.New("usage: git merge BRANCH | --abort")
	}
	h, err := g.r.ResolveRevision(plumbing.Revision(args[0]))
	if err != nil {
		return fmt.Errorf("git merge: %s: %w", args[0], err)
	}
	what := "commit '" + args[0] + "'"
	if _, err := g.r.Reference(plumbing.NewBranchReferenceName(args[0]), true); err == nil {
		what = "branch '" + args[0] + "'"
	} else if _, err := g.r.Reference(plumbing.ReferenceName("refs/remotes/"+args[0]), true); err == nil {
		what = "remote-tracking branch '" + args[0] + "'"
	}
	return gitMergeCommit(ctx, env, g, out, *h, args[0], "Merge "+what)
}

func gitMergeCommit(ctx context.Context, env Env, g *gitRepo, out io.Writer, h plumbing.Hash, label, msg string) error {
	wt, err := g.worktree()
	if err != nil {
		return err
	}
	if _, err := g.r.Reference(gitMergeHead, false); err == nil {
		return errors.New("git merge: a merge is under way: `git add` the resolved files and `git commit`, or `git merge --abort`")
	}
	head, err := g.r.Head()
	if err != nil {
		return err
	}
	theirs, err := g.r.CommitObject(h)
	if err != nil {
		return err
	}
	ours, err := g.r.CommitObject(head.Hash())
	if err != nil {
		return err
	}
	shallow, _ := g.r.Storer.Shallow()
	var bases []*object.Commit
	var behind, ahead bool
	if len(shallow) > 0 {
		if behind, err = gitDescends(g.r, h, ours.Hash); err == nil {
			ahead, err = gitDescends(g.r, ours.Hash, h)
		}
	}
	if err == nil && !behind && !ahead {
		bases, err = ours.MergeBase(theirs)
		if len(shallow) > 0 && errors.Is(err, plumbing.ErrObjectNotFound) {
			return errors.New("git merge: this clone's history is cut short (--depth), and the merge needs more of it: clone it again without --depth")
		}
	}
	if err != nil {
		return err
	}
	for _, b := range bases {
		behind = behind || b.Hash == ours.Hash
		ahead = ahead || b.Hash == h
	}
	if ahead {
		fmt.Fprintln(out, "already up to date")
		return nil
	}
	if behind {
		if err := gitMergeReset(g, h); err != nil {
			return err
		}
		fmt.Fprintf(out, "Updating %s..%s\nFast-forward\n", ours.Hash.String()[:7], h.String()[:7])
		return nil
	}
	if len(bases) == 0 {
		return errors.New("git merge: refusing to merge unrelated histories")
	}

	m := &treeMerge{ctx: ctx, s: g.r.Storer, labels: merge3.Labels{Ours: "HEAD", Theirs: label}, out: out}
	tree, err := m.commits(ours, theirs, bases)
	if err != nil {
		return err
	}
	if len(m.conflicts) == 0 {
		sig := gitSignature(ctx, env, g.r)
		c := &object.Commit{Author: *sig, Committer: *sig, Message: msg + "\n", TreeHash: tree, ParentHashes: []plumbing.Hash{ours.Hash, h}}
		merged, err := storeObject(g.r.Storer, c)
		if err != nil {
			return err
		}
		if err := gitMergeReset(g, merged); err != nil {
			return err
		}
		fmt.Fprintf(out, "Merge made by the three-way strategy: %s\n", merged.String()[:7])
		return nil
	}

	// The files with their conflicts are checked out as a commit's would be,
	// and the branch goes back to where it was. ORIG_HEAD has that commit
	// should this stop in between.
	sig := gitSignature(ctx, env, g.r)
	draft, err := storeObject(g.r.Storer, &object.Commit{Author: *sig, Committer: *sig, Message: "unfinished: " + msg + "\n", TreeHash: tree, ParentHashes: []plumbing.Hash{ours.Hash}})
	if err != nil {
		return err
	}
	if err := g.r.Storer.SetReference(plumbing.NewHashReference(gitOrigHead, ours.Hash)); err != nil {
		return err
	}
	resetErr := gitMergeReset(g, draft)
	if err := wt.Reset(&git.ResetOptions{Commit: ours.Hash, Mode: git.SoftReset}); err != nil {
		return err
	}
	if resetErr != nil {
		return resetErr
	}
	if err := g.r.Storer.SetReference(plumbing.NewHashReference(gitMergeHead, h)); err != nil {
		return err
	}
	idx, err := g.r.Storer.Index()
	if err != nil {
		return err
	}
	for _, c := range m.conflicts {
		dropFromIndex(idx, c.path)
		for i, e := range []*object.TreeEntry{c.base, c.ours, c.theirs} {
			if e != nil {
				idx.Entries = append(idx.Entries, &index.Entry{Name: c.path, Hash: e.Hash, Mode: e.Mode, Stage: index.Stage(i + 1)})
			}
		}
	}
	if err := g.r.Storer.SetIndex(idx); err != nil {
		return err
	}
	return fmt.Errorf("git merge: %d conflicts: fix them, `git add` the files and `git commit` (or `git merge --abort`)", len(m.conflicts))
}

// gitMergeReset moves the branch, index and files to commit h, and changes
// nothing when that would lose work: changes that aren't committed, or files
// git doesn't know where h has one.
func gitMergeReset(g *gitRepo, h plumbing.Hash) error {
	wt, err := g.worktree()
	if err != nil {
		return err
	}
	idx, err := g.r.Storer.Index()
	if err != nil {
		return err
	}
	staged := make(map[string]*index.Entry, len(idx.Entries))
	for _, e := range idx.Entries {
		staged[e.Name] = e
	}
	head, err := g.r.Head()
	if err != nil {
		return err
	}
	same := 0
	err = gitTreeFiles(g.r, head.Hash(), func(name string, e object.TreeEntry) error {
		if s := staged[name]; s != nil && s.Hash == e.Hash && s.Mode == e.Mode && s.Stage == 0 {
			same++
		}
		return nil
	})
	if err != nil {
		return err
	}
	errDirty := errors.New("git merge: there are changes that aren't committed: commit them first")
	if n := len(idx.Entries); same != n {
		return errDirty
	}
	err = gitTreeFiles(g.r, h, func(name string, _ object.TreeEntry) error {
		if staged[name] != nil {
			return nil
		}
		if _, err := g.wt.Lstat(name); err == nil {
			return fmt.Errorf("git merge: %s would be overwritten, and git doesn't know it: move or add it first", name)
		}
		return nil
	})
	if err != nil {
		return err
	}
	err = wt.Reset(&git.ResetOptions{Commit: h, Mode: git.MergeReset})
	if errors.Is(err, git.ErrUnstagedChanges) {
		return errDirty
	}
	return err
}

// gitTreeFiles calls fn for each file of a commit.
func gitTreeFiles(r *git.Repository, commit plumbing.Hash, fn func(name string, e object.TreeEntry) error) error {
	c, err := r.CommitObject(commit)
	if err != nil {
		return err
	}
	t, err := c.Tree()
	if err != nil {
		return err
	}
	w := object.NewTreeWalker(t, true, nil)
	defer w.Close()
	for {
		name, e, err := w.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if e.Mode == filemode.Dir {
			continue
		}
		if err := fn(name, e); err != nil {
			return err
		}
	}
}

// gitDescends reports whether ours is theirs or an ancestor of it, in a
// clone whose history may stop early (clone --depth).
func gitDescends(r *git.Repository, theirs, ours plumbing.Hash) (bool, error) {
	seen := map[plumbing.Hash]bool{theirs: true}
	for todo := []plumbing.Hash{theirs}; len(todo) > 0; {
		h := todo[0]
		todo = todo[1:]
		if h == ours {
			return true, nil
		}
		c, err := r.CommitObject(h)
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		for _, p := range c.ParentHashes {
			if !seen[p] {
				seen[p] = true
				todo = append(todo, p)
			}
		}
	}
	return false, nil
}

func gitMergeAbort(g *gitRepo, out io.Writer) error {
	if _, err := g.r.Reference(gitMergeHead, false); err != nil {
		return errors.New("git merge: there is no merge to abort")
	}
	wt, err := g.worktree()
	if err != nil {
		return err
	}
	head, err := g.r.Head()
	if err != nil {
		return err
	}
	if err := gitResolved(g.r, nil); err != nil {
		return err
	}
	if err := wt.Reset(&git.ResetOptions{Commit: head.Hash(), Mode: git.HardReset}); err != nil {
		return err
	}
	fmt.Fprintf(out, "HEAD is still at %s\n", head.Hash().String()[:7])
	return g.r.Storer.RemoveReference(gitMergeHead)
}

// gitUnmerged is the paths whose conflicts aren't resolved, sorted.
func gitUnmerged(r *git.Repository) ([]string, error) {
	idx, err := r.Storer.Index()
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, e := range idx.Entries {
		if e.Stage != 0 {
			paths = append(paths, e.Name)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

// gitResolved ends the conflicts of the paths match reports (nil: all). Each
// has one entry again, our version if there was one, so what the file is now
// shows as a change of it and add, rm and reset work.
func gitResolved(r *git.Repository, match func(string) bool) error {
	idx, err := r.Storer.Index()
	if err != nil {
		return err
	}
	kept := map[string]*index.Entry{}
	var entries []*index.Entry
	for _, e := range idx.Entries {
		if e.Stage == 0 || match != nil && !match(e.Name) {
			entries = append(entries, e)
		} else if kept[e.Name] == nil || e.Stage == index.OurMode {
			kept[e.Name] = e
		}
	}
	if len(kept) == 0 {
		return nil
	}
	for _, e := range kept {
		e.Stage = 0
		entries = append(entries, e)
	}
	idx.Entries = entries
	return r.Storer.SetIndex(idx)
}

// inPath reports whether name is p or in the directory p.
func inPath(name, p string) bool {
	return p == "." || name == p || strings.HasPrefix(name, p+"/")
}

// gitCommitMerge makes a commit the end of the merge with the commit merging
// ("": none is under way).
func gitCommitMerge(r *git.Repository, opts *git.CommitOptions, merging string) error {
	if opts.All {
		if err := gitResolved(r, nil); err != nil {
			return err
		}
	}
	unmerged, err := gitUnmerged(r)
	if err != nil {
		return err
	}
	if len(unmerged) > 0 {
		return fmt.Errorf("git commit: conflicts are not resolved: %s (`git add` each once it is fixed)", strings.Join(unmerged, ", "))
	}
	if merging == "" {
		return nil
	}
	head, err := r.Head()
	if err != nil {
		return err
	}
	opts.Parents = []plumbing.Hash{head.Hash(), plumbing.NewHash(merging)}
	opts.AllowEmptyCommits = true // ours as it was is a result too
	return nil
}

// gitPull fetches and merges the remote's branch.
func gitPull(ctx context.Context, env Env, g *gitRepo, wt *git.Worktree, out io.Writer, args []string) error {
	if _, err := g.r.Reference(gitMergeHead, false); err == nil {
		return errors.New("git pull: a merge is under way: commit it, or `git merge --abort`")
	}
	var names []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			names = append(names, a)
		}
	}
	remote, branch := "origin", ""
	if len(names) > 0 {
		remote = names[0]
	}
	if len(names) > 1 {
		branch = names[1]
	} else if head, err := g.r.Head(); err == nil && head.Name().IsBranch() {
		branch = head.Name().Short()
	}
	opts := &git.PullOptions{RemoteName: remote, Auth: gitAuthFor(ctx, env, gitRemoteURL(g.r, remote)), Progress: out}
	if branch != "" {
		opts.ReferenceName = plumbing.NewBranchReferenceName(branch)
	}
	if _, err := g.r.Head(); err != nil || branch == "" {
		return gitUpToDate(out, wt.PullContext(ctx, opts))
	}
	// Not PullContext: it moves the branch before it finds that files have
	// changes, and it can only move it forward.
	err := g.r.FetchContext(ctx, &git.FetchOptions{RemoteName: remote, Auth: opts.Auth, Progress: out})
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		return err
	}
	ref, err := g.r.Reference(plumbing.NewRemoteReferenceName(remote, branch), true)
	if err != nil {
		return fmt.Errorf("git pull: %s has no branch %s", remote, branch)
	}
	return gitMergeCommit(ctx, env, g, out, ref.Hash(), remote+"/"+branch, "Merge branch '"+branch+"' of "+gitRemoteURL(g.r, remote))
}

func dropFromIndex(idx *index.Index, name string) {
	idx.Entries = slices.DeleteFunc(idx.Entries, func(e *index.Entry) bool { return e.Name == name })
}

type treeConflict struct {
	path               string
	base, ours, theirs *object.TreeEntry // nil: not there
}

// treeMerge merges trees, writing the merged trees and files to s.
type treeMerge struct {
	ctx       context.Context
	s         storer.EncodedObjectStorer
	labels    merge3.Labels
	out       io.Writer // what the user should know; nil: nobody asked
	conflicts []treeConflict
}

// commits merges two commits. When they have several merge bases, those are
// merged first and the result is the base, conflicts included, as git does.
func (m *treeMerge) commits(ours, theirs *object.Commit, bases []*object.Commit) (plumbing.Hash, error) {
	base := bases[0].TreeHash
	for i, b := range bases[1:] {
		inner := &treeMerge{ctx: m.ctx, s: m.s, labels: merge3.Labels{Ours: "Temporary merge branch 1", Theirs: "Temporary merge branch 2"}}
		older, err := bases[i].MergeBase(b)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		var from plumbing.Hash
		if len(older) > 0 {
			from = older[0].TreeHash
		}
		if base, err = inner.dirs("", from, base, b.TreeHash); err != nil {
			return plumbing.ZeroHash, err
		}
	}
	return m.dirs("", base, ours.TreeHash, theirs.TreeHash)
}

func (m *treeMerge) entries(h plumbing.Hash) (map[string]object.TreeEntry, error) {
	es := map[string]object.TreeEntry{}
	if h.IsZero() {
		return es, nil
	}
	t, err := object.GetTree(m.s, h)
	if err != nil {
		return nil, err
	}
	for _, e := range t.Entries {
		es[e.Name] = e
	}
	return es, nil
}

// dirs merges one directory; a zero hash is a directory that isn't there. The
// result is zero when nothing is left in it.
func (m *treeMerge) dirs(dir string, base, ours, theirs plumbing.Hash) (plumbing.Hash, error) {
	if err := m.ctx.Err(); err != nil {
		return plumbing.ZeroHash, err
	}
	switch {
	case ours == theirs || base == theirs:
		return ours, nil
	case base == ours:
		return theirs, nil
	}
	var sides [3]map[string]object.TreeEntry
	names := map[string]bool{}
	for i, h := range []plumbing.Hash{base, ours, theirs} {
		es, err := m.entries(h)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		for n := range es {
			names[n] = true
		}
		sides[i] = es
	}
	var merged []object.TreeEntry
	for n := range names {
		var e [3]*object.TreeEntry
		for i := range sides {
			if x, ok := sides[i][n]; ok {
				e[i] = &x
			}
		}
		x, err := m.entry(path.Join(dir, n), e[0], e[1], e[2])
		if err != nil {
			return plumbing.ZeroHash, err
		}
		if x != nil {
			x.Name = n
			merged = append(merged, *x)
		}
	}
	if len(merged) == 0 && dir != "" {
		return plumbing.ZeroHash, nil
	}
	slices.SortFunc(merged, func(a, b object.TreeEntry) int { return strings.Compare(treeOrder(a), treeOrder(b)) })
	return storeObject(m.s, &object.Tree{Entries: merged})
}

// treeOrder is what git sorts a directory's entries by.
func treeOrder(e object.TreeEntry) string {
	if e.Mode == filemode.Dir {
		return e.Name + "/"
	}
	return e.Name
}

func sameEntry(a, b *object.TreeEntry) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Hash == b.Hash && a.Mode == b.Mode
}

// entry merges one name of a directory; nil: it isn't there.
func (m *treeMerge) entry(p string, base, ours, theirs *object.TreeEntry) (*object.TreeEntry, error) {
	switch {
	case sameEntry(ours, theirs) || sameEntry(base, theirs):
		return ours, nil
	case sameEntry(base, ours):
		return theirs, nil
	}
	isDir := func(e *object.TreeEntry) bool { return e != nil && e.Mode == filemode.Dir }
	dirOrNone := func(e *object.TreeEntry) bool { return e == nil || isDir(e) }
	if dirOrNone(ours) && dirOrNone(theirs) {
		hash := func(e *object.TreeEntry) plumbing.Hash {
			if isDir(e) {
				return e.Hash
			}
			return plumbing.ZeroHash
		}
		h, err := m.dirs(p, hash(base), hash(ours), hash(theirs))
		if err != nil || h.IsZero() {
			return nil, err
		}
		return &object.TreeEntry{Mode: filemode.Dir, Hash: h}, nil
	}
	if isDir(ours) || isDir(theirs) {
		return nil, fmt.Errorf("git merge: %s is a file on one side and a directory on the other: merge it on another machine", p)
	}
	if isDir(base) {
		base = nil
	}
	if ours == nil || theirs == nil {
		m.conflict(p, base, ours, theirs, "deleted on one side and changed on the other")
		if ours != nil {
			return ours, nil
		}
		return theirs, nil
	}
	return m.file(p, base, ours, theirs)
}

func (m *treeMerge) conflict(p string, base, ours, theirs *object.TreeEntry, why string) {
	m.conflicts = append(m.conflicts, treeConflict{p, base, ours, theirs})
	m.say("CONFLICT: %s: %s", p, why)
}

func (m *treeMerge) say(format string, args ...any) {
	if m.out != nil {
		fmt.Fprintf(m.out, format+"\n", args...)
	}
}

// file merges a file both sides changed or added.
func (m *treeMerge) file(p string, base, ours, theirs *object.TreeEntry) (*object.TreeEntry, error) {
	mode := ours.Mode
	if base != nil && base.Mode == ours.Mode {
		mode = theirs.Mode
	}
	if ours.Hash == theirs.Hash {
		return &object.TreeEntry{Mode: mode, Hash: ours.Hash}, nil
	}
	if base != nil && base.Hash == theirs.Hash {
		return &object.TreeEntry{Mode: mode, Hash: ours.Hash}, nil
	}
	if base != nil && base.Hash == ours.Hash {
		return &object.TreeEntry{Mode: mode, Hash: theirs.Hash}, nil
	}
	if !ours.Mode.IsFile() || !theirs.Mode.IsFile() || ours.Mode == filemode.Symlink || theirs.Mode == filemode.Symlink {
		m.conflict(p, base, ours, theirs, "a link or module changed on both sides; ours is kept")
		return ours, nil
	}
	var texts [3][]byte
	for i, e := range []*object.TreeEntry{base, ours, theirs} {
		if e == nil {
			continue
		}
		b, err := m.blob(e.Hash)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		texts[i] = b
	}
	b, o, t := texts[0], texts[1], texts[2]
	if sqlmerge.Is(b) && sqlmerge.Is(o) && sqlmerge.Is(t) {
		merged, notes, err := sqlmerge.Merge(m.ctx, b, o, t)
		if m.ctx.Err() != nil {
			return nil, m.ctx.Err()
		}
		if err != nil {
			m.conflict(p, base, ours, theirs, err.Error()+"; ours is kept")
			return ours, nil
		}
		for _, n := range notes {
			m.say("%s: %s", p, n)
		}
		return m.store(mode, merged)
	}
	if isBinary(b) || isBinary(o) || isBinary(t) {
		m.conflict(p, base, ours, theirs, "a binary file changed on both sides; ours is kept")
		return ours, nil
	}
	merged, n := merge3.Merge(b, o, t, m.labels)
	if n > 0 {
		m.conflict(p, base, ours, theirs, fmt.Sprintf("%d conflicts, marked in the file", n))
	} else {
		m.say("Auto-merging %s", p)
	}
	return m.store(mode, merged)
}

// isBinary is git's rule: a zero byte near the start.
func isBinary(b []byte) bool { return bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 }

func (m *treeMerge) blob(h plumbing.Hash) ([]byte, error) {
	b, err := object.GetBlob(m.s, h)
	if err != nil {
		return nil, err
	}
	r, err := b.Reader()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

func (m *treeMerge) store(mode filemode.FileMode, b []byte) (*object.TreeEntry, error) {
	o := m.s.NewEncodedObject()
	o.SetType(plumbing.BlobObject)
	w, err := o.Writer()
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(b); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	h, err := m.s.SetEncodedObject(o)
	return &object.TreeEntry{Mode: mode, Hash: h}, err
}

func storeObject(s storer.EncodedObjectStorer, v interface {
	Encode(plumbing.EncodedObject) error
}) (plumbing.Hash, error) {
	o := s.NewEncodedObject()
	if err := v.Encode(o); err != nil {
		return plumbing.ZeroHash, err
	}
	return s.SetEncodedObject(o)
}

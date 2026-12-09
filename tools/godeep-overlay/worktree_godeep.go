//go:build godeep

package git

// go-git/v5 defines isSymlinkWindowsNonAdmin per GOOS (worktree_linux.go,
// worktree_bsd.go, ...); GOOS=godeep has none of those files.
func isSymlinkWindowsNonAdmin(err error) bool {
	return false
}

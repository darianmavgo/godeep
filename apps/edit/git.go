package edit

import (
	"path"
	"strings"
)

// ParseGitHead extracts a human-readable branch name (or short detached commit
// hash) from the contents of a .git/HEAD file.
func ParseGitHead(data []byte) string {
	s := strings.TrimSpace(string(data))
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "ref:") {
		ref := strings.TrimSpace(strings.TrimPrefix(s, "ref:"))
		if strings.HasPrefix(ref, "refs/heads/") {
			return strings.TrimPrefix(ref, "refs/heads/")
		}
		if strings.HasPrefix(ref, "refs/tags/") {
			return strings.TrimPrefix(ref, "refs/tags/")
		}
		return ref
	}
	// Detached HEAD: accept a hex commit hash (7+ hex chars) and shorten to 7.
	if len(s) >= 7 && isHexString(s) {
		return s[:7]
	}
	return ""
}

// DetectGitBranch walks upward from rootDir (up to 8 levels) looking for a
// readable .git/HEAD file via readFile and returns the parsed branch name.
func DetectGitBranch(rootDir string, readFile func(string) ([]byte, error)) string {
	if readFile == nil {
		return ""
	}
	dir := strings.TrimSpace(rootDir)
	if dir == "" {
		return ""
	}
	dir = strings.TrimRight(strings.ReplaceAll(dir, "\\", "/"), "/")
	if dir == "" {
		return ""
	}
	for depth := 0; depth < 8; depth++ {
		headPath := path.Join(dir, ".git/HEAD")
		if data, err := readFile(headPath); err == nil {
			if branch := ParseGitHead(data); branch != "" {
				return branch
			}
		}
		parent := path.Dir(dir)
		if parent == dir || parent == "." || parent == "/" {
			break
		}
		dir = parent
	}
	return ""
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

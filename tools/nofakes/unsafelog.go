package nofakes

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go/parser"
	"go/token"
)

// auditLog lists what a security audit has to look at.
const auditLog = "docs/SecurityAuditLog.md"

var reLogged = regexp.MustCompile("`([^`]+)`")

// loggedPaths are the files, and the directories (they end in /), that the
// second column of the log's tables names.
func loggedPaths(log string) []string {
	var paths []string
	for _, line := range strings.Split(log, "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 4 {
			continue
		}
		for _, m := range reLogged.FindAllStringSubmatch(cells[2], -1) {
			paths = append(paths, m[1])
		}
	}
	return paths
}

// logged reports whether the file p has an entry. A directory stands for the
// files in it, and those below it if the entry ends in /...
func logged(p string, paths []string) bool {
	p = filepath.ToSlash(p)
	for _, l := range paths {
		dir, below := strings.CutSuffix(l, "...")
		if p == l || below && strings.HasPrefix(p, dir) || strings.HasSuffix(l, "/") && l+p[strings.LastIndex(p, "/")+1:] == p {
			return true
		}
	}
	return false
}

// importsUnsafe reports whether the Go file p imports the package unsafe.
func importsUnsafe(p string) bool {
	f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
	if err != nil {
		return false
	}
	for _, im := range f.Imports {
		if path, _ := strconv.Unquote(im.Path.Value); path == "unsafe" {
			return true
		}
	}
	return false
}

func readAuditLog() []string {
	b, _ := os.ReadFile(auditLog)
	return loggedPaths(string(b))
}

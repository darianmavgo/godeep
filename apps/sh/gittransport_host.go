//go:build !godeep && !aix && !plan9 && !wasip1

package sh

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"

	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/storage/filesystem"
)

// gitHostDial is the host's network, for git run without a shell network
// (tests, the hosted build's own tooling).
func gitHostDial(ctx context.Context, network, addr string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, network, addr)
}

// gitHostStorer opens a repository on the host's filesystem for a file://
// remote (or a plain path).
func gitHostStorer(p string) (storer.Storer, error) {
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:] // file:///C:/x
	}
	p = filepath.FromSlash(p)
	if fi, err := os.Stat(filepath.Join(p, ".git")); err == nil && fi.IsDir() {
		return filesystem.NewStorage(osfs.New(filepath.Join(p, ".git")), cache.NewObjectLRUDefault()), nil
	}
	if _, err := os.Stat(filepath.Join(p, "config")); err == nil {
		return filesystem.NewStorage(osfs.New(p), cache.NewObjectLRUDefault()), nil
	}
	return nil, fmt.Errorf("%s: %w", p, transport.ErrRepositoryNotFound)
}

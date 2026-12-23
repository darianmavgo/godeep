//go:build !aix && !plan9 && !wasip1

package sh

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/plumbing/transport/server"
	"github.com/go-git/go-git/v5/storage/filesystem"
)

// git's transports on godeep. go-git picks a transport by URL scheme from
// a package table (client.Protocols); the shell's capabilities reach it
// through the context of each fetch, push or clone (withGitEnv), so there
// is no global network or namespace:
//
//   - http, https: TCP through the shell's cap.Net, TLS checked against the
//     kernel's wall clock and the built-in Mozilla roots.
//   - file: go-git's own upload-pack/receive-pack server, in this process,
//     on the repository's volume. go-git's default runs git-upload-pack
//     with os/exec, which godeep doesn't have (and a Windows host may not).
//
// ssh and git:// keep go-git's defaults (net.Dial): on GOOS=godeep those
// fail with "no network"; use https.

type gitEnvKey struct{}

// withGitEnv gives git's transports the shell's network and files.
func withGitEnv(ctx context.Context, env Env) context.Context {
	return context.WithValue(ctx, gitEnvKey{}, env)
}

func gitEnvFromCtx(ctx context.Context) (Env, bool) {
	env, ok := ctx.Value(gitEnvKey{}).(Env)
	return env, ok
}

func init() {
	hc := githttp.NewClient(&http.Client{Transport: gitHTTPTransport()})
	client.InstallProtocol("http", hc)
	client.InstallProtocol("https", hc)
	client.InstallProtocol("file", gitFileTransport{})
}

func gitDial(ctx context.Context, proto, addr string) (net.Conn, error) {
	if env, ok := gitEnvFromCtx(ctx); ok && env.Net != nil {
		n, err := network(ctx, env)
		if err != nil {
			return nil, err
		}
		return n.Dial(ctx, proto, addr)
	}
	return gitHostDial(ctx, proto, addr)
}

// gitHTTPTransport is an *http.Transport (go-git clones it for per-remote
// TLS options, so it must be that type).
func gitHTTPTransport() *http.Transport {
	return &http.Transport{
		DialContext: gitDial,
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			raw, err := gitDial(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			host, _, _ := net.SplitHostPort(addr)
			now := time.Now
			if env, ok := gitEnvFromCtx(ctx); ok {
				now = wallNow(env)
			}
			c := tls.Client(raw, &tls.Config{ServerName: host, Time: now, NextProtos: []string{"http/1.1"}})
			if err := c.HandshakeContext(ctx); err != nil {
				raw.Close()
				return nil, err
			}
			return c, nil
		},
		ForceAttemptHTTP2:   false,
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     30 * time.Second,
	}
}

// gitFileTransport serves file:// remotes in process.
type gitFileTransport struct{}

func (gitFileTransport) NewUploadPackSession(ep *transport.Endpoint, _ transport.AuthMethod) (transport.UploadPackSession, error) {
	return &gitFileSession{ep: ep}, nil
}

func (gitFileTransport) NewReceivePackSession(ep *transport.Endpoint, _ transport.AuthMethod) (transport.ReceivePackSession, error) {
	return &gitFileSession{ep: ep, receive: true}, nil
}

// gitFileSession opens the repository at the first call that carries a
// context (go-git's session constructors don't get one).
type gitFileSession struct {
	ep      *transport.Endpoint
	receive bool

	mu  sync.Mutex
	sto storer.Storer
	up  transport.UploadPackSession
	rp  transport.ReceivePackSession
}

func (s *gitFileSession) open(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.up != nil || s.rp != nil {
		return nil
	}
	sto, err := gitFileStorer(ctx, s.ep.Path)
	if err != nil {
		return err
	}
	s.sto = sto
	t := server.NewClient(server.MapLoader{s.ep.String(): sto})
	if s.receive {
		s.rp, err = t.NewReceivePackSession(s.ep, nil)
	} else {
		s.up, err = t.NewUploadPackSession(s.ep, nil)
	}
	return err
}

func (s *gitFileSession) AdvertisedReferences() (*packp.AdvRefs, error) {
	return s.AdvertisedReferencesContext(context.Background())
}

func (s *gitFileSession) AdvertisedReferencesContext(ctx context.Context) (*packp.AdvRefs, error) {
	if err := s.open(ctx); err != nil {
		return nil, err
	}
	if s.receive {
		return s.rp.AdvertisedReferencesContext(ctx)
	}
	return s.up.AdvertisedReferencesContext(ctx)
}

func (s *gitFileSession) UploadPack(ctx context.Context, req *packp.UploadPackRequest) (*packp.UploadPackResponse, error) {
	if err := s.open(ctx); err != nil {
		return nil, err
	}
	// go-git's server fails on a commit it doesn't have: one of ours that
	// was never pushed.
	req.Haves = slices.DeleteFunc(req.Haves, func(h plumbing.Hash) bool { return s.sto.HasEncodedObject(h) != nil })
	return s.up.UploadPack(ctx, req)
}

func (s *gitFileSession) ReceivePack(ctx context.Context, req *packp.ReferenceUpdateRequest) (*packp.ReportStatus, error) {
	if err := s.open(ctx); err != nil {
		return nil, err
	}
	return s.rp.ReceivePack(ctx, req)
}

func (s *gitFileSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.up != nil:
		return s.up.Close()
	case s.rp != nil:
		return s.rp.Close()
	}
	return nil
}

// gitFileStorer opens the repository a file:// remote names: on a godeep
// volume when the shell has a namespace ("/ram/origin.git"), else on the
// host.
func gitFileStorer(ctx context.Context, p string) (storer.Storer, error) {
	env, ok := gitEnvFromCtx(ctx)
	if !ok || env.FS == nil {
		return gitHostStorer(p)
	}
	volName, rel, isRoot, err := resolveShellPath(env, p)
	if err != nil {
		return nil, err
	}
	if isRoot {
		return nil, transport.ErrRepositoryNotFound
	}
	vol, err := env.FS.Open(ctx, volName)
	if err != nil {
		return nil, err
	}
	b := newVFSBilly(vol, rel)
	if fi, err := b.Stat(".git"); err == nil && fi.IsDir() {
		dot, _ := b.Chroot(".git")
		return filesystem.NewStorage(dot, cache.NewObjectLRUDefault()), nil
	}
	if _, err := b.Stat("config"); err == nil {
		return filesystem.NewStorage(b, cache.NewObjectLRUDefault()), nil
	}
	return nil, fmt.Errorf("%s: %w", p, transport.ErrRepositoryNotFound)
}

// normalizeGitURL turns a godeep path (VOLUME:PATH, /VOLUME/PATH, or
// relative to the shell's directory) into a file:// URL go-git hands to
// gitFileTransport. URLs and scp-style addresses are left alone.
func normalizeGitURL(env Env, raw string) string {
	for _, s := range []string{"http://", "https://", "ssh://", "git://", "file://"} {
		if strings.HasPrefix(raw, s) {
			return raw
		}
	}
	if at := strings.IndexByte(raw, '@'); at > 0 && strings.Contains(raw[at:], ":") && !strings.HasPrefix(raw, "/") {
		return raw // user@host:path
	}
	if env.FS == nil {
		return raw // a host path, served by gitHostStorer
	}
	vol, rel, isRoot, err := resolveShellPath(env, raw)
	if err != nil || isRoot || vol == "" {
		return raw
	}
	if rel == "." {
		return "file:///" + vol
	}
	return "file:///" + vol + "/" + rel
}

var errNoHostFS = errors.New("no filesystems")

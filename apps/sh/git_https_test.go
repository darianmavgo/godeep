//go:build !godeep && !aix && !plan9 && !wasip1

package sh

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
	"godeep/net/hostnet"
)

func gitPkt(s string) string {
	return fmt.Sprintf("%04x%s", len(s)+4, s)
}

func TestGitLsRemoteHTTPSUsesToken(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	const token = "db-token"
	var sawAuth bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RequestURI(), "git-upload-pack") {
			http.NotFound(w, r)
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != "x-access-token" || pass != token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		sawAuth = true
		hash := strings.Repeat("ab", 20)
		head := hash + " HEAD\x00symref=HEAD:refs/heads/main agent=godeep\n"
		body := gitPkt("# service=git-upload-pack\n") + "0000" + gitPkt(head) + gitPkt(hash+" refs/heads/main\n") + "0000"
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	ns := vfs.New(context.Background(), nil)
	vol := memfs.New("GODEEPDATA")
	ns.Mount("GODEEPDATA", vol)
	ctx := context.Background()
	if err := settingsPutToken(ctx, vol, token); err != nil {
		t.Fatal(err)
	}
	env := Env{FS: ns, Net: hostnet.Net{}}
	var out strings.Builder
	if err := gitLsRemoteURL(withGitEnv(ctx, env), env, &out, srv.URL+"/repo.git"); err != nil {
		t.Fatal(err)
	}
	if !sawAuth {
		t.Fatal("ls-remote did not send the godeep.db token")
	}
	if !strings.Contains(out.String(), "refs/heads/main") {
		t.Fatalf("ls-remote:\n%s", out.String())
	}

	// The host path (no cap.Net) still sends the token.
	env.Net = nil
	out.Reset()
	if err := gitLsRemoteURL(withGitEnv(ctx, env), env, &out, srv.URL+"/repo.git"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "refs/heads/main") {
		t.Fatalf("host ls-remote:\n%s", out.String())
	}
}

func settingsPutToken(ctx context.Context, vol vfs.Volume, token string) error {
	env := Env{FS: vfsWith(vol)}
	st, err := ghStore(ctx, env)
	if err != nil {
		return err
	}
	return st.Put(ctx, ghNS, "token", token)
}

func vfsWith(vol vfs.Volume) *vfs.NS {
	ns := vfs.New(context.Background(), nil)
	ns.Mount("GODEEPDATA", vol)
	return ns
}

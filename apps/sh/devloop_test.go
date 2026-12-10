//go:build !godeep && !aix && !plan9 && !wasip1

package sh

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"

	"godeep/kernel/cap"
	"godeep/net/hostnet"
	"godeep/pkg/gooutside"
)

func TestTargetPeer(t *testing.T) {
	t.Setenv("TARGET", "")
	t.Setenv("TAILSCALE_PEER", "")
	if got := targetPeer(Env{}); got != gooutside.USBAddr {
		t.Fatalf("default = %q, want %s", got, gooutside.USBAddr)
	}
	if got := withTargetPort(targetPeer(Env{})); got != gooutside.USBAddr {
		t.Fatalf("default with port = %q", got)
	}

	peer := targetPeer(Env{EnvVars: []string{"TAILSCALE_PEER=darianpc"}})
	if peer != "darianpc" {
		t.Fatalf("TAILSCALE_PEER = %q", peer)
	}
	if got := withTargetPort(peer); got != "darianpc:5640" {
		t.Fatalf("peer with port = %q", got)
	}

	both := targetPeer(Env{EnvVars: []string{"TARGET=192.0.2.1:9", "TAILSCALE_PEER=darianpc"}})
	if both != "192.0.2.1:9" {
		t.Fatalf("TARGET = %q", both)
	}
	if got := withTargetPort(both); got != "192.0.2.1:9" {
		t.Fatalf("explicit port = %q", got)
	}

	t.Setenv("TAILSCALE_PEER", "from-env")
	if got := targetPeer(Env{EnvVars: []string{"TAILSCALE_PEER="}}); got != "from-env" {
		t.Fatalf("empty shell assignment = %q, want from-env", got)
	}
	if got := targetPeer(Env{EnvVars: []string{"TAILSCALE_PEER=darianpc"}}); got != "darianpc" {
		t.Fatalf("shell assignment = %q", got)
	}
}

func TestGitRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	bare := filepath.Join(tmp, "origin.git")
	if _, err := git.PlainInit(bare, true); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(tmp, "work")
	if err := os.Mkdir(work, 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := git.PlainInit(work, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{bare}}); err != nil {
		t.Fatal(err)
	}

	t.Chdir(work)
	if err := os.WriteFile("hello.txt", []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := gitRun(t, "commit", "hello"); err == nil {
		t.Fatal("git commit without -m")
	}
	mustGit(t, "add", "hello.txt")
	if sum := mustGit(t, "commit", "-m", "say one"); !strings.HasSuffix(strings.TrimSpace(sum), "] say one") {
		t.Fatalf("commit summary %q", sum)
	}
	hash := strings.TrimSpace(mustGit(t, "rev-parse", "HEAD"))
	if len(hash) != 40 {
		t.Fatalf("commit hash %q", hash)
	}
	if !strings.Contains(mustGit(t, "status"), "nothing to commit, working tree clean") {
		t.Fatal("status after commit")
	}
	mustGit(t, "push")
	if !strings.Contains(mustGit(t, "push"), "already up to date") {
		t.Fatal("second push")
	}
	remote := mustGit(t, "ls-remote")
	if !strings.Contains(remote, "refs/heads/master") || !strings.Contains(remote, hash) {
		t.Fatalf("ls-remote:\n%s", remote)
	}
	if strings.Contains(remote, "0000000000000000000000000000000000000000") {
		t.Fatalf("ls-remote printed an unresolved ref:\n%s", remote)
	}

	if err := os.WriteFile("hello.txt", []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("other.txt", []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diff := mustGit(t, "diff")
	if !strings.Contains(diff, "hello.txt") || !strings.Contains(diff, "two") {
		t.Fatalf("diff:\n%s", diff)
	}
	if strings.Contains(diff, "other.txt") {
		t.Fatalf("diff listed untracked file:\n%s", diff)
	}
	filtered := mustGit(t, "diff", "other.txt")
	if strings.Contains(filtered, "untracked") {
		t.Fatalf("path-filtered diff:\n%s", filtered)
	}

	clone := filepath.Join(tmp, "clone")
	mustGit(t, "clone", bare, clone)
	body, err := os.ReadFile(filepath.Join(clone, "hello.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "one\n" {
		t.Fatalf("clone hello.txt = %q", body)
	}

	mustGit(t, "add", "hello.txt")
	mustGit(t, "commit", "-m", "say two")
	mustGit(t, "push")

	t.Chdir(clone)
	mustGit(t, "fetch")
	still, err := os.ReadFile("hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(still) != "one\n" {
		t.Fatalf("fetch changed the worktree: %q", still)
	}
	mustGit(t, "pull")
	got, err := os.ReadFile("hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "one\ntwo\n" {
		t.Fatalf("pull hello.txt = %q", got)
	}
	if !strings.Contains(mustGit(t, "pull"), "already up to date") {
		t.Fatal("second pull")
	}
}

func TestGitLsRemoteGitHub(t *testing.T) {
	root := godeepRepo(t)
	t.Chdir(root)

	tok := os.Getenv("GH_TOKEN")
	if tok == "" {
		tok = os.Getenv("GITHUB_TOKEN")
	}
	if tok == "" {
		if out, err := exec.Command("gh", "auth", "token").Output(); err == nil {
			tok = strings.TrimSpace(string(out))
			if tok != "" {
				t.Setenv("GH_TOKEN", tok)
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmds := [][]string{{"ls-remote", "https://github.com/octocat/Hello-World.git"}}
	if tok != "" {
		cmds = append(cmds, []string{"ls-remote"})
	}
	for _, n := range []cap.Net{nil, hostnet.Net{}} {
		for _, args := range cmds {
			var buf bytes.Buffer
			err := gitCmd(ctx, Env{Out: &buf, Net: n}, nil, args)
			text := buf.String()
			if tok != "" {
				text = strings.ReplaceAll(text, tok, "[token]")
			}
			if err != nil {
				msg := err.Error()
				if tok != "" {
					msg = strings.ReplaceAll(msg, tok, "[token]")
				}
				t.Fatalf("git %s (godeep net %v): %s\n%s", strings.Join(args, " "), n != nil, msg, clip(text))
			}
			if tok != "" && strings.Contains(buf.String(), tok) {
				t.Fatal("ls-remote output included the token")
			}
			if len(args) == 1 {
				mainHash, ok := lsRemoteLine(text, "refs/heads/main")
				headHash, headOK := lsRemoteLine(text, "HEAD")
				if !ok || strings.Trim(mainHash, "0") == "" {
					t.Fatalf("ls-remote did not list refs/heads/main:\n%s", clip(text))
				}
				if !headOK || headHash != mainHash {
					t.Fatalf("ls-remote HEAD = %q, refs/heads/main = %s\n%s", headHash, mainHash, clip(text))
				}
				t.Logf("origin HEAD %s (godeep net %v)", mainHash[:12], n != nil)
				continue
			}
			if _, ok := lsRemoteLine(text, "HEAD"); !ok || !strings.Contains(text, "refs/heads/") {
				t.Fatalf("public ls-remote:\n%s", clip(text))
			}
			t.Logf("github public HEAD (godeep net %v)", n != nil)
		}
	}
}

func lsRemoteLine(text, name string) (string, bool) {
	for _, line := range strings.Split(text, "\n") {
		hash, ref, ok := strings.Cut(line, "\t")
		if ok && ref == name {
			return hash, hash != ""
		}
	}
	return "", false
}

func TestTailscaleNoNetwork(t *testing.T) {
	err := tailscalePing(context.Background(), Env{}, "100.94.4.124")
	if err == nil || err.Error() != "no network" {
		t.Fatalf("err = %v", err)
	}
}

func TestTailscaleStatusAndPing(t *testing.T) {
	// Live test: needs the tailscale CLI, a logged-in tailnet and the peer
	// darianpc. Machines without the CLI (a fresh Mac) skip it.
	if _, err := exec.LookPath("tailscale"); err != nil {
		t.Skipf("tailscale CLI not installed: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var status bytes.Buffer
	if err := tailscaleCmd(ctx, Env{Out: &status}, nil, []string{"status"}); err != nil {
		t.Fatalf("status: %v\n%s", err, status.String())
	}
	if !strings.Contains(status.String(), "darianpc") {
		t.Fatalf("status:\n%s", status.String())
	}

	var ip bytes.Buffer
	if err := tailscaleCmd(ctx, Env{Out: &ip}, nil, []string{"ip"}); err != nil {
		t.Fatalf("ip: %v\n%s", err, ip.String())
	}
	mine := strings.TrimSpace(ip.String())
	mine, _, _ = strings.Cut(mine, "\n")
	if net.ParseIP(mine) == nil || !strings.HasPrefix(mine, "100.") {
		t.Fatalf("tailscale ip = %q", ip.String())
	}

	var ping bytes.Buffer
	err := tailscaleCmd(ctx, Env{Out: &ping, Net: hostnet.Net{}}, nil, []string{"ping", "darianpc"})
	out := ping.String()
	if err != nil {
		t.Fatalf("ping: %v\n%s", err, out)
	}
	if !strings.Contains(out, ":5640") || (!strings.Contains(out, "probe sent") && !strings.Contains(out, "reply from")) {
		t.Fatalf("ping output:\n%s", out)
	}
	if strings.Contains(out, "from 127.0.0.1:") || strings.Contains(out, "from [::1]:") {
		t.Fatalf("probe bound to loopback:\n%s", out)
	}
	t.Log(strings.TrimSpace(out))
}

func TestBuildUsageAndHostGo(t *testing.T) {
	if err := buildCmd(context.Background(), Env{}, nil, nil); err == nil || !strings.Contains(err.Error(), "usage:") {
		t.Fatalf("build with no args: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var buf bytes.Buffer
	if err := runHostGo(ctx, Env{Out: &buf}, "version"); err == nil {
		t.Fatal("canceled go version ran")
	}

	ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	buf.Reset()
	if err := runHostGo(ctx, Env{Out: &buf}, "version"); err != nil {
		t.Fatalf("go version: %v\n%s", err, buf.String())
	}
	if !strings.Contains(buf.String(), "go version") {
		t.Fatalf("go version output: %q", buf.String())
	}
}

func gitRun(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	err := gitCmd(context.Background(), Env{Out: &buf}, nil, args)
	return buf.String(), err
}

func mustGit(t *testing.T, args ...string) string {
	t.Helper()
	out, err := gitRun(t, args...)
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

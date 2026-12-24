package sh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
)

func aHostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSecurityHostKeys(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ns.Mount("GODEEPDATA", memfs.New("GODEEPDATA"))
	env := Env{FS: ns}
	check := func(addr string, key ssh.PublicKey) (said string, err error) {
		t.Helper()
		k, err := readHostKeys(ctx, env)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err = k.callback(ctx, addr, &out)(addr, &net.TCPAddr{}, key)
		return out.String(), err
	}
	one, two, own := aHostKey(t), aHostKey(t), aHostKey(t)

	said, err := check("a.test:22", one)
	if err != nil || !strings.Contains(said, ssh.FingerprintSHA256(one)) {
		t.Fatalf("a new server: %q, %v", said, err)
	}
	if said, err = check("A.test:22", one); err != nil || said != "" {
		t.Errorf("a known one: %q, %v", said, err)
	}
	if _, err = check("a.test:22", two); err == nil || !strings.Contains(err.Error(), "HAS CHANGED") || !strings.Contains(err.Error(), ssh.FingerprintSHA256(two)) {
		t.Errorf("a changed key: %v", err)
	}
	if _, err = check("a.test:2222", two); err != nil { // another server
		t.Errorf("another port: %v", err)
	}
	if _, err = check("a.test:2222", one); err == nil {
		t.Error("another port's key is changed unseen")
	}

	// What godev or OpenSSH have written, there also hashed.
	if err := os.Mkdir(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	text := "# a comment\nnot a line\n" + knownhosts.Line([]string{knownhosts.HashHostname("b.test")}, own) + "\n" +
		knownhosts.Line([]string{"*.c.test", "!bad.c.test"}, own) + "\n@revoked * " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(two))) + "\n"
	if err := os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	for addr, ok := range map[string]bool{"b.test:22": true, "x.c.test:22": true} {
		if said, err := check(addr, own); (err == nil && said == "") != ok {
			t.Errorf("%s: %q, %v", addr, said, err)
		}
		if _, err := check(addr, one); err == nil {
			t.Errorf("%s takes another key", addr)
		}
	}
	if said, err := check("bad.c.test:22", one); err != nil || said == "" {
		t.Errorf("a name ruled out: %q, %v", said, err)
	}
	if _, err := check("new.test:22", two); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Errorf("a revoked key: %v", err)
	}

	// Forgotten: new again. The other port stays.
	k, err := readHostKeys(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := k.forget(ctx, "a.test:22"); n != 1 || err != nil {
		t.Errorf("%d forgotten, %v", n, err)
	}
	if said, err := check("a.test:22", own); err != nil || said == "" {
		t.Errorf("after ssh -R: %q, %v", said, err)
	}
	if _, err := check("a.test:2222", one); err == nil {
		t.Error("ssh -R forgets another port's key")
	}
	if got := k.algorithms("b.test:22"); len(got) == 0 || got[0] != ssh.KeyAlgoED25519 {
		t.Errorf("algorithms %q", got)
	}
}

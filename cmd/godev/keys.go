package godev

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/crypto/ssh"

	"godeep/pkg/settings"
)

// Dev SSH keys live in godeep.db (namespace dev.ssh), not in files:
//
//	host_ed25519, host_ed25519.pub   godeep's host key (built into every image)
//	id_ed25519, id_ed25519.pub       the key godev ssh, pdlook and the Parallels tests log in with
//	known_hosts                      hosts godev ssh has accepted
//	authorized_keys.extra            other machines' keys (tools/lan-ssh.sh)
//
// godev keys writes them out where files are still needed: apps/sshd/keys/
// (go:embed builds them into the image) and bin/ssh/ (programs that take a
// key file: ssh -i, tools/pdlook, tests/parallels). Lines other programs
// add to bin/ssh/known_hosts and authorized_keys.extra are merged back in.
// Keys from before the database (bin/ssh) are imported the first time.

const sshDir = "bin/ssh"

var (
	keyFiles  = []string{"host_ed25519", "host_ed25519.pub", "id_ed25519", "id_ed25519.pub"}
	lineFiles = []string{"known_hosts", "authorized_keys.extra"}
)

func init() {
	add("keys", "dev SSH keys (godeep.db dev.ssh) into apps/sshd/keys/ and bin/ssh/", func(r *Run, _ []string) error {
		_, err := r.sshKeys()
		return err
	})
}

// sshKeys makes, imports, merges and writes out the dev keys, once per
// Run, and returns them by name.
func (r *Run) sshKeys() (map[string]string, error) {
	if r.keys != nil {
		return r.keys, nil
	}
	st := r.vars.store
	if st == nil {
		return nil, errors.New("this host has no data directory for godeep.db")
	}
	items, err := st.List(r.ctx, settings.DevSSH)
	if err != nil {
		return nil, err
	}
	db := map[string]string{}
	for _, it := range items {
		var s string
		if json.Unmarshal(it.Value, &s) == nil {
			db[it.Key] = s
		}
	}
	changed := map[string]any{}
	for _, name := range keyFiles {
		f, err := os.ReadFile(r.Path(sshDir + "/" + name))
		switch {
		case err != nil:
		case db[name] == "":
			db[name] = string(f) // from before the database
			changed[name] = db[name]
		case db[name] != string(f):
			fmt.Fprintf(os.Stderr, "keys: %s/%s differs from godeep.db's; godeep.db's wins\n", sshDir, name)
		}
	}
	for _, name := range lineFiles {
		f, _ := os.ReadFile(r.Path(sshDir + "/" + name))
		if m := mergeLines(db[name], string(f)); m != db[name] {
			db[name] = m
			changed[name] = m
		}
	}
	for _, k := range []string{"host_ed25519", "id_ed25519"} {
		if db[k] != "" && db[k+".pub"] != "" {
			continue
		}
		priv, pub, err := newKey("godeep-" + k)
		if err != nil {
			return nil, err
		}
		db[k], db[k+".pub"] = priv, pub
		changed[k], changed[k+".pub"] = priv, pub
		fmt.Fprintf(os.Stderr, "keys: made %s\n", k)
	}
	if len(changed) > 0 {
		if err := st.PutAll(r.ctx, settings.DevSSH, changed); err != nil {
			return nil, err
		}
	}
	// Out to files.
	for _, name := range append(append([]string{}, keyFiles...), lineFiles...) {
		if db[name] == "" {
			continue
		}
		mode := os.FileMode(0o644)
		if !strings.HasSuffix(name, ".pub") && strings.HasSuffix(name, "_ed25519") {
			mode = 0o600
		}
		if err := writeIfChanged(r.Path(sshDir+"/"+name), []byte(db[name]), mode); err != nil {
			return nil, err
		}
	}
	auth := db["id_ed25519.pub"] + db["authorized_keys.extra"]
	for _, f := range strings.Fields(r.V("SSH_AUTHORIZED_KEYS")) {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, fmt.Errorf("SSH_AUTHORIZED_KEYS: %w", err)
		}
		auth += ensureNL(string(b))
	}
	if err := writeIfChanged(r.Path("apps/sshd/keys/host_ed25519"), []byte(db["host_ed25519"]), 0o600); err != nil {
		return nil, err
	}
	if err := writeIfChanged(r.Path("apps/sshd/keys/authorized_keys"), []byte(auth), 0o644); err != nil {
		return nil, err
	}
	r.keys = db
	return db, nil
}

// newKey is an ed25519 key pair as ssh-keygen writes it: an OpenSSH
// private key and an authorized_keys line ending in comment.
func newKey(comment string) (priv, pub string, err error) {
	pk, sk, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	block, err := ssh.MarshalPrivateKey(sk, comment)
	if err != nil {
		return "", "", err
	}
	spk, err := ssh.NewPublicKey(pk)
	if err != nil {
		return "", "", err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(spk))) + " " + comment + "\n"
	return string(pem.EncodeToMemory(block)), line, nil
}

// mergeLines is a's lines then b's lines a doesn't have; blank lines go.
func mergeLines(a, b string) string {
	seen := map[string]bool{}
	var out []string
	for _, l := range strings.Split(a+"\n"+b, "\n") {
		l = strings.TrimRight(l, "\r")
		if strings.TrimSpace(l) == "" || seen[l] {
			continue
		}
		seen[l] = true
		out = append(out, l)
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}

func ensureNL(s string) string {
	if s != "" && !strings.HasSuffix(s, "\n") {
		return s + "\n"
	}
	return s
}

// keyFile is where a key is written out in bin/ssh.
func (r *Run) keyFile(name string) string { return r.Path(filepath.Join(sshDir, name)) }

// sortedKeys is m's keys in order.
func sortedKeys(m map[string]string) []string {
	k := make([]string, 0, len(m))
	for n := range m {
		k = append(k, n)
	}
	sort.Strings(k)
	return k
}

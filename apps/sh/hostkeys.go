package sh

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"

	"godeep/pkg/settings"
)

// The keys by which ssh servers are known again. They are kept in godeep.db, in
// the row that godev's ssh uses, as the text of an OpenSSH known_hosts file.
// What the user's own OpenSSH knows (~/.ssh/known_hosts) counts too, and is
// never written.

const knownHostsKey = "known_hosts"

// hostKeys is what is known of servers.
type hostKeys struct {
	st    *settings.Store // nil: nothing is remembered
	why   error           // why st is nil
	texts []string
}

func readHostKeys(ctx context.Context, env Env) (*hostKeys, error) {
	k := &hostKeys{}
	if k.st, k.why = godeepDB(ctx, env); k.why == nil {
		var text string
		if _, err := k.st.Get(ctx, settings.DevSSH, knownHostsKey, &text); err != nil {
			return nil, fmt.Errorf("the known servers can't be read: %w", err)
		}
		k.texts = append(k.texts, text)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if b, err := os.ReadFile(filepath.Join(home, ".ssh", "known_hosts")); err == nil {
			k.texts = append(k.texts, string(b))
		}
	}
	return k, nil
}

// of are the keys known for the server at addr (HOST:PORT), and those that are
// not to be trusted anywhere.
func (k *hostKeys) of(addr string) (known, revoked []ssh.PublicKey) {
	name := hostName(addr)
	for _, text := range k.texts {
		for line := range strings.Lines(text) {
			// A line at a time: one that can't be read doesn't hide the others.
			marker, hosts, key, _, _, err := ssh.ParseKnownHosts([]byte(line))
			if err != nil || !matchHosts(hosts, name) {
				continue
			}
			switch marker {
			case "":
				known = append(known, key)
			case "revoked":
				revoked = append(revoked, key)
			}
		}
	}
	return known, revoked
}

// hostName is a server's name in a known_hosts file: the host, with the port if
// that isn't 22.
func hostName(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return strings.ToLower(addr)
	}
	host = strings.ToLower(host)
	if port == "22" {
		return host
	}
	return "[" + host + "]:" + port
}

// matchHosts reports whether a line's patterns mean name. One with a "!" that
// does rules the line out.
func matchHosts(patterns []string, name string) bool {
	found := false
	for _, p := range patterns {
		p, not := strings.CutPrefix(p, "!")
		if matchHost(p, name) {
			if not {
				return false
			}
			found = true
		}
	}
	return found
}

func matchHost(pattern, name string) bool {
	if hashed, ok := strings.CutPrefix(pattern, "|1|"); ok { // |1|SALT|HMAC-SHA1 of the name
		s, h, _ := strings.Cut(hashed, "|")
		salt, err1 := base64.StdEncoding.DecodeString(s)
		want, err2 := base64.StdEncoding.DecodeString(h)
		if err1 != nil || err2 != nil {
			return false
		}
		mac := hmac.New(sha1.New, salt)
		mac.Write([]byte(name))
		return hmac.Equal(mac.Sum(nil), want)
	}
	// * and ? are the only wildcards; [ is a part of the name.
	esc := strings.NewReplacer(`\`, `\\`, `[`, `\[`, `/`, "\x00").Replace(strings.ToLower(pattern))
	ok, err := path.Match(esc, name)
	return err == nil && ok
}

// callback checks a server's key against the known ones. A server that nothing
// is known of is remembered, and out told so; one with another key than before is
// refused.
func (k *hostKeys) callback(ctx context.Context, addr string, out io.Writer) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		same := func(o ssh.PublicKey) bool { return bytes.Equal(o.Marshal(), key.Marshal()) }
		known, revoked := k.of(addr)
		name, print := hostName(addr), ssh.FingerprintSHA256(key)
		if slices.ContainsFunc(revoked, same) {
			return fmt.Errorf("the key of %s (%s) is marked as revoked", name, print)
		}
		if slices.ContainsFunc(known, same) {
			return nil
		}
		if len(known) > 0 {
			var were []string
			for _, o := range known {
				were = append(were, o.Type()+" "+ssh.FingerprintSHA256(o))
			}
			return fmt.Errorf(`THE KEY OF %s HAS CHANGED, so nothing was sent to it.
Either the server was set up again, or something else answers in its place.
  its key now:  %s %s
  known so far: %s
If you know why it changed, forget the old key and connect again: ssh -R %s`,
				name, key.Type(), print, strings.Join(were, "\n                "), name)
		}
		if k.st == nil {
			fmt.Fprintf(out, "ssh: %s is new, its key is %s %s. It can't be remembered: %v\n", name, key.Type(), print, k.why)
			return nil
		}
		line := name + " " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) + "\n"
		err := k.change(ctx, func(text string) string {
			if text != "" && !strings.HasSuffix(text, "\n") {
				text += "\n"
			}
			return text + line
		})
		if err != nil {
			return fmt.Errorf("the key of %s can't be remembered: %w", name, err)
		}
		fmt.Fprintf(out, "ssh: %s is new, its key is remembered: %s %s\n", name, key.Type(), print)
		return nil
	}
}

func (k *hostKeys) change(ctx context.Context, edit func(string) string) error {
	var text string
	if _, err := k.st.Get(ctx, settings.DevSSH, knownHostsKey, &text); err != nil {
		return err
	}
	return k.st.Put(ctx, settings.DevSSH, knownHostsKey, edit(text))
}

// forget removes what godeep.db knows of the server at addr, and says how many
// keys those were. A line for other servers too loses only this one's name.
func (k *hostKeys) forget(ctx context.Context, addr string) (n int, err error) {
	if k.st == nil {
		return 0, k.why
	}
	name := hostName(addr)
	err = k.change(ctx, func(text string) string {
		var b strings.Builder
		n = 0
		for line := range strings.Lines(text) {
			marker, hosts, _, _, _, err := ssh.ParseKnownHosts([]byte(line))
			if err != nil || marker != "" || !matchHosts(hosts, name) {
				b.WriteString(line)
				continue
			}
			n++
			left := slices.DeleteFunc(slices.Clone(hosts), func(h string) bool { return matchHost(h, name) })
			if len(left) > 0 {
				_, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
				b.WriteString(strings.Join(left, ",") + " " + rest + "\n")
			}
		}
		return b.String()
	})
	return n, err
}

// algorithms has the server show a key of a type that is known of it, if it has
// one; nil leaves it to the server.
func (k *hostKeys) algorithms(addr string) []string {
	known, _ := k.of(addr)
	if len(known) == 0 {
		return nil
	}
	var first []string
	for _, key := range known {
		if key.Type() == ssh.KeyAlgoRSA {
			first = append(first, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSASHA512)
		} else {
			first = append(first, key.Type())
		}
	}
	for _, a := range ssh.SupportedAlgorithms().HostKeys {
		if !slices.Contains(first, a) {
			first = append(first, a)
		}
	}
	return first
}

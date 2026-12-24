package godev

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"golang.org/x/term"

	"godeep/pkg/settings"
)

func init() {
	add("ssh", "ssh into godeep: hosted-run on 127.0.0.1:$SSH_PORT if it's running, else the Parallels VM (CMD='ps': one command)", func(r *Run, _ []string) error {
		addr := net.JoinHostPort("127.0.0.1", r.V("SSH_PORT"))
		if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			c.Close()
			return sshTo(r, addr)
		}
		if pdRunning(r) {
			ip, err := pdIP(r)
			if err != nil {
				return err
			}
			return sshTo(r, net.JoinHostPort(ip, "22"))
		}
		return errors.New("nothing to connect to: run godev hosted-run or godev parallels")
	})
	add("ssh-parallels", "ssh into the GoDeep VM in Parallels (CMD='lsdev net0': one command)", func(r *Run, _ []string) error {
		ip, err := pdIP(r)
		if err != nil {
			return err
		}
		return sshTo(r, net.JoinHostPort(ip, "22"))
	})
}

// sshTo logs in as root at addr with the dev key: CMD if set, else an
// interactive shell. An unknown host key is accepted and remembered in
// godeep.db's known_hosts; a changed one is refused (ssh's accept-new).
func sshTo(r *Run, addr string) error {
	keys, err := r.sshKeys()
	if err != nil {
		return err
	}
	signer, err := ssh.ParsePrivateKey([]byte(keys["id_ed25519"]))
	if err != nil {
		return fmt.Errorf("id_ed25519: %w", err)
	}
	known, err := knownhosts.New(r.keyFile("known_hosts"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	cfg := &ssh.ClientConfig{
		User:    "root",
		Auth:    []ssh.AuthMethod{ssh.PublicKeys(signer)},
		Timeout: 5 * time.Second,
		HostKeyCallback: func(host string, remote net.Addr, key ssh.PublicKey) error {
			if known != nil {
				err := known(host, remote, key)
				var ke *knownhosts.KeyError
				if err == nil || !errors.As(err, &ke) || len(ke.Want) > 0 {
					return err // known, or changed: refused
				}
			}
			line := knownhosts.Line([]string{knownhosts.Normalize(host)}, key) + "\n"
			kh := mergeLines(keys["known_hosts"], line)
			keys["known_hosts"] = kh
			if err := r.vars.store.Put(r.ctx, settings.DevSSH, "known_hosts", kh); err != nil {
				return err
			}
			fmt.Fprintf(os.Stderr, "ssh: %s's host key %s remembered\n", host, ssh.FingerprintSHA256(key))
			return writeIfChanged(r.keyFile("known_hosts"), []byte(kh), 0o644)
		},
	}
	client, err := ssh.Dial("tcp", addr, cfg)
	if err != nil {
		return err
	}
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	go func() { // the session ends when the context does (^C)
		<-r.ctx.Done()
		client.Close()
	}()
	if cmd := r.V("CMD"); cmd != "" {
		sess.Stdout, sess.Stderr = os.Stdout, os.Stderr
		return sess.Run(cmd)
	}
	return interactive(r, sess)
}

// interactive is a shell on a pty, this terminal in raw mode.
func interactive(r *Run, sess *ssh.Session) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		sess.Stdin, sess.Stdout, sess.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := sess.Shell(); err != nil {
			return err
		}
		return sess.Wait()
	}
	w, h, err := term.GetSize(fd)
	if err != nil {
		w, h = 80, 24
	}
	termType := os.Getenv("TERM")
	if termType == "" {
		termType = "xterm-256color"
	}
	if err := sess.RequestPty(termType, h, w, ssh.TerminalModes{ssh.ECHO: 1}); err != nil {
		return err
	}
	old, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer term.Restore(fd, old)
	stdin, err := sess.StdinPipe()
	if err != nil {
		return err
	}
	sess.Stdout, sess.Stderr = os.Stdout, os.Stderr
	if err := sess.Shell(); err != nil {
		return err
	}
	go io.Copy(stdin, os.Stdin)
	stop := watchResize(fd, sess)
	defer stop()
	err = sess.Wait()
	var exit *ssh.ExitMissingError
	if errors.As(err, &exit) {
		return nil // the connection closed: the shell is gone
	}
	var ended *ssh.ExitError
	if errors.As(err, &ended) && ended.Signal() == "KILL" {
		return nil // the same, said first: godeep rebooted, or sshd was killed
	}
	return err
}

// pdRunning: the Parallels VM is running.
func pdRunning(r *Run) bool {
	out, err := r.Output("prlctl", "list", r.V("PD_VM"))
	return err == nil && strings.Contains(out, "running")
}

// pdLeases is where Parallels' shared network keeps its DHCP leases (macOS).
const pdLeases = "/Library/Preferences/Parallels/parallels_dhcp_leases"

// pdIP is the VM's address on Parallels' shared network (10.211.55.x): the
// newest DHCP lease for its net0 MAC. godeep answers ssh there directly.
func pdIP(r *Run) (string, error) {
	vm := r.V("PD_VM")
	out, err := r.Output("prlctl", "list", "-i", vm)
	if err != nil {
		return "", fmt.Errorf("prlctl list -i %s: %w", vm, err)
	}
	mac := ""
	for _, l := range strings.Split(out, "\n") {
		if !strings.Contains(l, "net0 ") {
			continue
		}
		if _, rest, ok := strings.Cut(l, "mac="); ok {
			mac = strings.ToLower(strings.FieldsFunc(rest, func(c rune) bool { return c == ' ' || c == ',' })[0])
		}
	}
	if mac == "" {
		return "", fmt.Errorf("%s has no net0 MAC", vm)
	}
	b, err := os.ReadFile(pdLeases)
	if err != nil {
		return "", err
	}
	return leaseIP(string(b), mac, vm)
}

// leaseIP is the last lease in leases (IP="...mac...") for mac.
func leaseIP(leases, mac, vm string) (string, error) {
	ip := ""
	for _, l := range strings.Split(leases, "\n") {
		if strings.Contains(strings.ToLower(l), mac) {
			ip, _, _ = strings.Cut(l, "=")
		}
	}
	if ip = strings.TrimSpace(ip); ip == "" {
		return "", fmt.Errorf("%s is running but has no DHCP lease yet", vm)
	}
	return ip, nil
}

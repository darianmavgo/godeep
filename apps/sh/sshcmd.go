package sh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"godeep/kernel/proc"
)

func init() {
	builtins["ssh"] = builtin{
		"ssh [-p PORT] [-l USER] [-i KEY] [USER@]HOST [CMD...]: connect to a remote SSH server; ssh -R HOST: forget its key",
		sshCmd,
	}
}

func sshCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	var (
		port     = "22"
		user     = ""
		keyPath  = ""
		password = ""
		target   = ""
		cmdArgs  []string
	)

	for i := 0; i < len(args); i++ {
		a := args[i]
		if target != "" {
			cmdArgs = append(cmdArgs, a)
			continue
		}
		switch a {
		case "-p":
			if i+1 >= len(args) {
				return errors.New("ssh: -p requires a port")
			}
			i++
			port = args[i]
		case "-l":
			if i+1 >= len(args) {
				return errors.New("ssh: -l requires a username")
			}
			i++
			user = args[i]
		case "-i":
			if i+1 >= len(args) {
				return errors.New("ssh: -i requires a key path")
			}
			i++
			keyPath = args[i]
		case "-R":
			if i+1 >= len(args) {
				return errors.New("ssh: -R requires a host, or [HOST]:PORT")
			}
			return forgetHost(ctx, env, args[i+1])
		case "-pw":
			if i+1 >= len(args) {
				return errors.New("ssh: -pw requires a password")
			}
			i++
			password = args[i]
		case "--":
			if i+1 < len(args) {
				target = args[i+1]
				cmdArgs = args[i+2:]
			}
			i = len(args)
		default:
			if strings.HasPrefix(a, "-") && len(a) > 1 {
				return fmt.Errorf("ssh: unknown option %s", a)
			}
			target = a
		}
	}

	if target == "" {
		return errors.New("usage: ssh [-p PORT] [-l USER] [-i KEY] [USER@]HOST [CMD...]")
	}

	host := target
	if u, h, ok := strings.Cut(target, "@"); ok {
		if user == "" {
			user = u
		}
		host = h
	}
	if user == "" {
		user = "root"
	}

	var auths []ssh.AuthMethod
	if keyPath != "" {
		f, rel, err := openPath(ctx, env, keyPath)
		if err != nil {
			return fmt.Errorf("ssh: key %s: %w", keyPath, err)
		}
		pemBytes, err := fs.ReadFile(f, rel)
		if err != nil {
			return fmt.Errorf("ssh: read key %s: %w", keyPath, err)
		}
		signer, err := ssh.ParsePrivateKey(pemBytes)
		if err != nil {
			return fmt.Errorf("ssh: parse key %s: %w", keyPath, err)
		}
		auths = append(auths, ssh.PublicKeys(signer))
	}
	if password != "" {
		pw := password
		auths = append(auths,
			ssh.Password(pw),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				ans := make([]string, len(questions))
				for i := range questions {
					ans[i] = pw
				}
				return ans, nil
			}),
		)
	} else if env.TTY != nil {
		// Prompt interactively when the server asks for password or keyboard-interactive auth.
		auths = append(auths,
			ssh.PasswordCallback(func() (string, error) {
				return readSSHPassword(ctx, env, fmt.Sprintf("%s@%s's password: ", user, host))
			}),
			ssh.KeyboardInteractive(func(_, instruction string, questions []string, echos []bool) ([]string, error) {
				if instruction != "" {
					fmt.Fprintln(env.out(), instruction)
				}
				ans := make([]string, len(questions))
				for i, q := range questions {
					s, err := readSSHPassword(ctx, env, q)
					if err != nil {
						return nil, err
					}
					ans[i] = s
				}
				return ans, nil
			}),
		)
	}

	n, err := network(ctx, env)
	if err != nil {
		return err
	}

	addr := net.JoinHostPort(host, port)
	dialCtx, dialCancel := context.WithTimeout(ctx, 15*time.Second)
	defer dialCancel()
	rawConn, err := n.Dial(dialCtx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("connect %s: %w", addr, err)
	}

	// Ensure context cancellation tears down the TCP connection promptly.
	done := make(chan struct{})
	defer close(done)
	cancelWatch := func(c context.Context) {
		select {
		case <-c.Done():
			rawConn.Close()
		case <-done:
		}
	}
	if p != nil {
		p.Go(cancelWatch)
	} else {
		go cancelWatch(ctx)
	}

	known, err := readHostKeys(ctx, env)
	if err != nil {
		rawConn.Close()
		return fmt.Errorf("ssh: %w", err)
	}
	cfg := &ssh.ClientConfig{
		User:              user,
		Auth:              auths,
		HostKeyCallback:   known.callback(ctx, addr, env.errOut()),
		HostKeyAlgorithms: known.algorithms(addr),
		Timeout:           15 * time.Second,
	}

	cc, chans, reqs, err := ssh.NewClientConn(rawConn, addr, cfg)
	if err != nil {
		rawConn.Close()
		return fmt.Errorf("handshake %s: %w", addr, err)
	}
	client := ssh.NewClient(cc, chans, reqs)
	defer client.Close()

	sess, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("ssh: session: %w", err)
	}
	defer sess.Close()

	out := &syncWriter{w: env.out()}
	sess.Stdout = out
	sess.Stderr = out

	// Non-interactive command execution.
	if len(cmdArgs) > 0 {
		if env.In != nil {
			sess.Stdin = env.In
		}
		if err := sess.Run(strings.Join(cmdArgs, " ")); err != nil {
			var exitErr *ssh.ExitError
			if errors.As(err, &exitErr) {
				return fmt.Errorf("exit status %d", exitErr.ExitStatus())
			}
			return err
		}
		return nil
	}

	// Interactive shell session.
	cols, rows := 80, 24
	if env.TTY != nil {
		if c, r := env.TTY.Size(); c > 0 && r > 0 {
			cols, rows = c, r
		}
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := sess.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		return fmt.Errorf("ssh: pty: %w", err)
	}

	stdinPipe, err := sess.StdinPipe()
	if err != nil {
		return fmt.Errorf("ssh: stdin pipe: %w", err)
	}

	if env.TTY != nil {
		raw, release, err := env.TTY.Raw()
		if err != nil {
			return err
		}
		defer release()

		pumpDone := make(chan struct{})
		defer close(pumpDone)
		pump := func(c context.Context) {
			defer stdinPipe.Close()
			atLineStart := true
			sawTilde := false
			var buf [1]byte
			for {
				select {
				case <-c.Done():
					return
				case <-pumpDone:
					return
				case b, ok := <-raw:
					if !ok {
						return
					}
					if sawTilde {
						sawTilde = false
						if b == '.' {
							sess.Close()
							return
						}
						buf[0] = '~'
						_, _ = stdinPipe.Write(buf[:])
					} else if atLineStart && b == '~' {
						sawTilde = true
						atLineStart = false
						continue
					}
					atLineStart = (b == '\r' || b == '\n')
					buf[0] = b
					if _, err := stdinPipe.Write(buf[:]); err != nil {
						return
					}
				}
			}
		}
		if p != nil {
			p.Go(pump)
		} else {
			go pump(ctx)
		}
	} else if env.In != nil {
		copyIn := func(c context.Context) {
			defer stdinPipe.Close()
			_, _ = io.Copy(stdinPipe, ctxReader{c, env.In})
		}
		if p != nil {
			p.Go(copyIn)
		} else {
			go copyIn(ctx)
		}
	}

	if err := sess.Shell(); err != nil {
		return fmt.Errorf("ssh: shell: %w", err)
	}
	if err := sess.Wait(); err != nil {
		var exitErr *ssh.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("exit status %d", exitErr.ExitStatus())
		}
		if errors.Is(err, io.EOF) || ctx.Err() != nil {
			return nil
		}
		return err
	}
	return nil
}

// forgetHost is ssh -R.
func forgetHost(ctx context.Context, env Env, name string) error {
	addr := name
	if _, _, err := net.SplitHostPort(name); err != nil {
		addr = net.JoinHostPort(strings.Trim(name, "[]"), "22")
	}
	known, err := readHostKeys(ctx, env)
	if err != nil {
		return fmt.Errorf("ssh: %w", err)
	}
	n, err := known.forget(ctx, addr)
	if err != nil {
		return fmt.Errorf("ssh: %w", err)
	}
	fmt.Fprintf(env.out(), "ssh: %d key(s) of %s forgotten\n", n, hostName(addr))
	if known, err = readHostKeys(ctx, env); err == nil {
		if left, _ := known.of(addr); len(left) > 0 {
			fmt.Fprintln(env.out(), "ssh: this computer's own .ssh/known_hosts still knows it: ssh-keygen -R removes it there")
		}
	}
	return nil
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// readSSHPassword reads a line from env.TTY without echoing characters.
func readSSHPassword(ctx context.Context, env Env, prompt string) (string, error) {
	fmt.Fprint(env.out(), prompt)
	raw, release, err := env.TTY.Raw()
	if err != nil {
		return "", err
	}
	defer release()

	var buf []byte
	for {
		select {
		case <-ctx.Done():
			fmt.Fprintln(env.out())
			return "", ctx.Err()
		case b, ok := <-raw:
			if !ok {
				fmt.Fprintln(env.out())
				return "", io.EOF
			}
			switch b {
			case '\r', '\n':
				fmt.Fprintln(env.out())
				return string(buf), nil
			case 0x03: // ^C
				fmt.Fprintln(env.out())
				return "", context.Canceled
			case 0x7f, 0x08: // backspace / delete
				if len(buf) > 0 {
					buf = buf[:len(buf)-1]
				}
			default:
				if b >= 0x20 {
					buf = append(buf, b)
				}
			}
		}
	}
}

package sh

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

// The shell git's global settings and its GitHub token live in godeep.db
// (namespace dev.git: user.name, user.email, token). There is no
// ~/.gitconfig and no gh keyring on godeep. gh auth login stores the token
// git's HTTPS transport uses when GH_TOKEN and GITHUB_TOKEN are unset.

const ghNS = settings.DevGit

func init() {
	builtins["gh"] = builtin{
		"gh auth [status | login [TOKEN] | logout]: the GitHub token the shell's git uses for HTTPS (kept in godeep.db dev.git; GH_TOKEN or GITHUB_TOKEN win)",
		ghCmd,
	}
}

// shellEnvVar is the shell's value of name: the command's environment,
// then the shell's variables, then the process environment (a host).
func shellEnvVar(env Env, name string) string {
	for i := len(env.EnvVars) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(env.EnvVars[i], "="); ok && k == name && v != "" {
			return v
		}
	}
	if env.Sh != nil {
		if v := env.Sh.lookup(name); v != "" {
			return v
		}
	}
	return strings.TrimSpace(os.Getenv(name))
}

// ghStore is the godeep.db git's settings go in: the shell's GODEEPDATA
// volume, or the host's user data on a host with no volumes.
func ghStore(ctx context.Context, env Env) (*settings.Store, error) {
	stores, err := claudeStores(ctx, env)
	if err != nil {
		return nil, err
	}
	if len(stores) == 0 {
		return nil, errors.New("git: no godeep.db")
	}
	return stores[0], nil
}

// ghToken is the GitHub token for HTTPS remotes and where it came from:
// GH_TOKEN, GITHUB_TOKEN, else gh auth login's in godeep.db.
func ghToken(ctx context.Context, env Env) (string, string) {
	for _, k := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if v := shellEnvVar(env, k); v != "" {
			return v, "env " + k
		}
	}
	st, err := ghStore(ctx, env)
	if err != nil {
		return "", ""
	}
	var tok string
	if ok, err := st.Get(ctx, ghNS, "token", &tok); err == nil && ok && tok != "" {
		return tok, st.Path() + " dev.git"
	}
	return "", ""
}

func ghCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	const usage = "usage: gh auth [status | login [TOKEN] | logout]"
	if len(args) == 0 || args[0] != "auth" {
		return errors.New(usage)
	}
	args = args[1:]
	if len(args) == 0 {
		args = []string{"status"}
	}
	switch args[0] {
	case "status":
		tok, src := ghToken(ctx, env)
		if tok == "" {
			return errors.New("gh: not logged in (gh auth login TOKEN, or set GH_TOKEN)")
		}
		fmt.Fprintf(env.out(), "gh: token from %s (%d chars)\n", src, len(tok))
		return nil
	case "login":
		var tok string
		switch {
		case len(args) == 2:
			tok = strings.TrimSpace(args[1])
		case len(args) == 1 && env.TTY != nil:
			fmt.Fprint(env.out(), "GitHub token: ")
			line, err := env.TTY.ReadLine(ctx)
			if err != nil {
				return err
			}
			tok = strings.TrimSpace(line)
		default:
			return errors.New("usage: gh auth login TOKEN")
		}
		if tok == "" {
			return errors.New("gh auth login: empty token")
		}
		st, err := ghStore(ctx, env)
		if err != nil {
			return err
		}
		if err := st.Put(ctx, ghNS, "token", tok); err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "gh: stored token in %s (%d chars)\n", st.Path(), len(tok))
		return nil
	case "logout":
		st, err := ghStore(ctx, env)
		if err != nil {
			return err
		}
		return st.Delete(ctx, ghNS, "token")
	default:
		return errors.New(usage)
	}
}

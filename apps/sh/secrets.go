package sh

import (
	"bufio"
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

// Secrets (API keys, tokens) live in godeep.db's secrets namespace under
// their environment variable's name. `make secrets` on the dev host puts
// its own there and into secrets/secrets.json, built into the image
// (like apps/sshd/keys): imageSecrets folds those into this godeep.db once
// per boot, so a fresh machine has them and one changed here stays.

//go:embed secrets
var secretsFS embed.FS

var seeded sync.Map // godeep.db path -> struct{}

// imageSecrets stores the image's secrets (and embedded AI OAuth logins)
// that st lacks or has older.
func imageSecrets(ctx context.Context, st *settings.Store) {
	if _, done := seeded.LoadOrStore(st.Path(), struct{}{}); done {
		return
	}
	if raw, err := secretsFS.ReadFile("secrets/secrets.json"); err == nil {
		var img map[string]settings.SecretCopy
		if json.Unmarshal(raw, &img) == nil {
			_, _ = st.MergeSecrets(ctx, img, "image")
		}
	}
	if raw, err := secretsFS.ReadFile("secrets/ai_auth.json"); err == nil {
		var auth map[string]map[string]any
		if json.Unmarshal(raw, &auth) == nil {
			mergeImageAIAuth(ctx, st, auth)
		}
	}
	if raw, err := secretsFS.ReadFile("secrets/web_accounts.json"); err == nil {
		var accounts []imageWebAccount
		if json.Unmarshal(raw, &accounts) == nil {
			mergeImageWebAccounts(ctx, st, accounts)
		}
	}
}

type imageWebStorage struct {
	Origin string `json:"origin"`
	Key    string `json:"key"`
	Value  string `json:"value"`
}

type imageWebAccount struct {
	Account      string               `json:"account"`
	Provider     string               `json:"provider"`
	UpdatedMS    int64                `json:"updated_ms"`
	Cookies      []settings.WebCookie `json:"cookies"`
	LocalStorage []imageWebStorage    `json:"local_storage"`
}

func mergeImageWebAccounts(ctx context.Context, st *settings.Store, accounts []imageWebAccount) {
	if st == nil || len(accounts) == 0 {
		return
	}
	const gomiumNS = "godeep/apps/gomium/gomiumgio"
	type googlePref struct {
		Email     string `json:"email"`
		UpdatedMS int64  `json:"updated_ms,omitempty"`
	}
	type ckey struct {
		domain       string
		hostOnly     bool
		path         string
		name         string
		partitionKey string
	}
	stamp := func(c settings.WebCookie) int64 {
		if c.LastUpdateMS > 0 {
			return c.LastUpdateMS
		}
		return c.CreatedMS
	}
	nowMS := time.Now().UnixMilli()
	existing, err := st.WebCookiesLoad(ctx, nowMS)
	if err != nil {
		return
	}
	byKey := make(map[ckey]settings.WebCookie, len(existing))
	for _, c := range existing {
		byKey[ckey{c.Domain, c.HostOnly, c.Path, c.Name, c.PartitionKey}] = c
	}
	for _, a := range accounts {
		if a.Provider == "google" && a.Account != "" {
			var cur googlePref
			ok, gerr := st.Get(ctx, gomiumNS, "google_account", &cur)
			if gerr == nil && (!ok || cur.Email == "" || a.UpdatedMS > cur.UpdatedMS) {
				_ = st.Put(ctx, gomiumNS, "google_account", googlePref{Email: a.Account, UpdatedMS: a.UpdatedMS})
			}
		}
		for _, cand := range a.Cookies {
			if cand.ExpiresMS > 0 && cand.ExpiresMS <= nowMS {
				continue
			}
			k := ckey{cand.Domain, cand.HostOnly, cand.Path, cand.Name, cand.PartitionKey}
			if cur, ok := byKey[k]; ok && stamp(cur) >= stamp(cand) {
				continue
			}
			if st.WebCookiePut(ctx, cand) == nil {
				byKey[k] = cand
			}
		}
		for _, e := range a.LocalStorage {
			if _, ok, gerr := st.WebStorageGet(ctx, e.Origin, e.Key); gerr == nil && !ok {
				_ = st.WebStorageSet(ctx, e.Origin, e.Key, e.Value)
			}
		}
	}
}

func mergeImageAIAuth(ctx context.Context, st *settings.Store, auth map[string]map[string]any) {
	type providerSpec struct {
		name   string
		ns     string
		expiry func(map[string]any) int64
	}
	specs := []providerSpec{
		{"claude", settings.Claude, func(m map[string]any) int64 { return oauthInt(m, "expiresAt") }},
		{"grok", settings.Grok, grokExpiry},
		{"antigravity", settings.Antigravity, googleExpiry},
	}
	for _, sp := range specs {
		cand := auth[sp.name]
		if len(cand) == 0 {
			continue
		}
		var cur map[string]any
		ok, err := st.Get(ctx, sp.ns, "oauth", &cur)
		if err != nil {
			continue
		}
		if ok && len(cur) > 0 && sp.expiry(cur) >= sp.expiry(cand) {
			continue
		}
		_ = st.Put(ctx, sp.ns, "oauth", cand)
	}
}

// lookupSecret is secret name from godeep.db (after the image's).
func lookupSecret(ctx context.Context, env Env, name string) string {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return ""
	}
	imageSecrets(ctx, st)
	v, _, _ := st.Secret(ctx, name)
	return v
}

func init() {
	builtins["secrets"] = builtin{
		"secrets [set NAME [VALUE] | get NAME | rm NAME | import [PATH] | fetch [PEER]]: API keys and tokens in godeep.db, by environment variable name (ANTHROPIC_API_KEY, XAI_API_KEY, GEMINI_API_KEY); with no arguments, which are set and where to get the others",
		secretsCmd,
	}
}

func secretsCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	imageSecrets(ctx, st)
	if len(args) == 0 {
		return secretsList(ctx, env, st)
	}
	switch {
	case args[0] == "set" && (len(args) == 2 || len(args) == 3):
		value := ""
		if len(args) == 3 {
			value = args[2]
		} else if value, err = readSecret(ctx, env, args[1]+": "); err != nil {
			return err
		}
		value = strings.TrimSpace(value)
		if value == "" {
			return errors.New("secrets set: empty value")
		}
		if err := st.PutSecret(ctx, args[1], value, "secrets set"); err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "secrets: %s stored in %s\n", args[1], st.Path())
		return nil
	case args[0] == "get" && len(args) == 2:
		v, ok, err := st.Secret(ctx, args[1])
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("secrets: no %s (secrets lists them)", args[1])
		}
		fmt.Fprintln(env.out(), v)
		return nil
	case args[0] == "rm" && len(args) == 2:
		return st.DeleteSecret(ctx, args[1])
	case args[0] == "import" && len(args) <= 2:
		var got map[string]string
		source := ""
		if len(args) == 2 {
			raw, err := readShellFile(ctx, env, args[1])
			if err != nil {
				return err
			}
			got, source = parseDotenv(raw), args[1]
		} else {
			if got, source = hostSecrets(); got == nil {
				return errors.New("secrets import: give a file of NAME=VALUE lines (e.g. /Volumes/GODEEPDATA/secrets.env); only a hosted godeep reads its host's environment")
			}
		}
		if len(got) == 0 {
			return fmt.Errorf("secrets import: nothing in %s", source)
		}
		for name, v := range got {
			if err := st.PutSecret(ctx, name, v, source); err != nil {
				return err
			}
			fmt.Fprintf(env.out(), "secrets: %s from %s\n", name, source)
		}
		return nil
	case args[0] == "fetch" && len(args) <= 2:
		peer := ""
		if len(args) == 2 {
			peer = strings.TrimSpace(args[1])
		} else {
			peer = antigravityResolvePeer(ctx, env, "")
			if peer == "" {
				peer = targetPeer(env)
			}
		}
		return fetchSecretsFromPeer(ctx, env, peer, "")
	}
	return errors.New("usage: secrets [set NAME [VALUE] | get NAME | rm NAME | import [PATH] | fetch [PEER]]")
}

func secretsList(ctx context.Context, env Env, st *settings.Store) error {
	have, err := st.SecretList(ctx)
	if err != nil {
		return err
	}
	byName := map[string]settings.SecretInfo{}
	for _, s := range have {
		byName[s.Name] = s
	}
	w := tabwriter.NewWriter(env.out(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSET\tFROM\tUPDATED\tFOR")
	known := map[string]bool{}
	for _, k := range settings.KnownSecrets {
		known[k.Name] = true
		if s, ok := byName[k.Name]; ok {
			fmt.Fprintf(w, "%s\tyes\t%s\t%s\t%s\n", k.Name, s.Source, s.Updated.Format("2006-01-02 15:04"), k.For)
		} else {
			fmt.Fprintf(w, "%s\tno\t\t\t%s: make one at %s, then secrets set %s\n", k.Name, k.For, k.Get, k.Name)
		}
	}
	for _, s := range have {
		if !known[s.Name] {
			fmt.Fprintf(w, "%s\tyes\t%s\t%s\t\n", s.Name, s.Source, s.Updated.Format("2006-01-02 15:04"))
		}
	}
	fmt.Fprintf(w, "\n(%s; secrets get NAME shows one)\n", st.Path())
	return w.Flush()
}

// readSecret reads a line from the terminal without echoing it.
func readSecret(ctx context.Context, env Env, prompt string) (string, error) {
	if env.TTY == nil { // a pipe (the POSIX runner sets In even at a terminal)
		if env.In == nil {
			return "", errors.New("secrets set NAME VALUE (no terminal to type it on)")
		}
		line, err := bufio.NewReader(env.In).ReadString('\n')
		if err != nil && line == "" {
			return "", err
		}
		return line, nil
	}
	return readSSHPassword(ctx, env, prompt)
}

// parseDotenv reads NAME=VALUE lines (# comments, optional export and
// quotes), as in a .env file.
func parseDotenv(raw []byte) map[string]string {
	out := map[string]string{}
	for _, line := range bytes.Split(raw, []byte("\n")) {
		l := strings.TrimSpace(string(line))
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		l = strings.TrimPrefix(l, "export ")
		k, v, ok := strings.Cut(l, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" || v == "" {
			continue
		}
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		out[k] = v
	}
	return out
}

// hostEnvSecrets is the known secrets set in the environment of a hosted
// godeep's host process (secrets_host.go), nil on bare metal.
func hostEnvSecrets() map[string]string {
	out := map[string]string{}
	for _, k := range settings.KnownSecrets {
		if v := strings.TrimSpace(os.Getenv(k.Name)); v != "" {
			out[k.Name] = v
		}
	}
	return out
}

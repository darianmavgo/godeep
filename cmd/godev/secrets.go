package godev

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

// secrets is to API keys what keys is to the dev SSH keys: this host's
// godeep.db (namespace secrets) is where they live. It takes keys from
// PRIVATE_DIR/secrets.env (default ../godeep-private/secrets.env) and the
// host's environment, syncs AI CLI auth files from PRIVATE_DIR/ai/ when
// present, writes them into the image (apps/sh/secrets/{secrets,ai_auth}.json,
// gitignored, embedded; godeep folds them into its own godeep.db), and into
// GODEEPDATA's godeep.db when it is mounted here. Newer wins everywhere, so a
// key changed in godeep stays.
func init() {
	add("secrets", "API keys (ANTHROPIC_API_KEY, XAI_API_KEY, GEMINI_API_KEY) and PRIVATE_DIR/ai/ CLI auth from PRIVATE_DIR (../godeep-private) and this host's environment into godeep.db, the image (apps/sh/secrets/) and GODEEPDATA's godeep.db; names only are printed", func(r *Run, _ []string) error {
		_, err := r.secrets()
		return err
	})
}

const (
	imageSecretsFile = "apps/sh/secrets/secrets.json"
	imageAIAuthFile  = "apps/sh/secrets/ai_auth.json"
)

func (r *Run) secrets() (map[string]settings.SecretCopy, error) {
	st := r.vars.store
	if st == nil {
		return nil, errors.New("this host has no data directory for godeep.db")
	}
	privateDir := strings.TrimSpace(r.V("PRIVATE_DIR"))
	if privateDir != "" {
		envFile := filepath.Join(privateDir, "secrets.env")
		if raw, err := os.ReadFile(envFile); err == nil {
			mtime := time.Now()
			if fi, serr := os.Stat(envFile); serr == nil {
				mtime = fi.ModTime()
			}
			parsed := parseDotenvBytes(raw)
			if len(parsed) > 0 {
				fromPrivate := make(map[string]settings.SecretCopy, len(parsed))
				for k, v := range parsed {
					fromPrivate[k] = settings.SecretCopy{
						Value:   v,
						Source:  "godeep-private/secrets.env",
						Updated: mtime,
					}
				}
				if got, err := st.MergeSecrets(r.ctx, fromPrivate, ""); err != nil {
					return nil, err
				} else if len(got) > 0 {
					fmt.Fprintf(os.Stderr, "secrets: %s from %s\n", strings.Join(got, ", "), envFile)
				}
			}
		}
	}
	host, _ := os.Hostname()
	for _, k := range settings.KnownSecrets {
		v := strings.TrimSpace(os.Getenv(k.Name))
		if v == "" {
			continue
		}
		cur, _, err := st.Secret(r.ctx, k.Name)
		if err != nil {
			return nil, err
		}
		if cur != v {
			if err := st.PutSecret(r.ctx, k.Name, v, "env on "+host); err != nil {
				return nil, err
			}
			fmt.Fprintf(os.Stderr, "secrets: %s from the environment\n", k.Name)
		}
	}
	// GODEEPDATA first: one changed in godeep there (secrets set) comes
	// back here before going out again.
	data, done := r.godeepDataStore()
	defer done()
	if data != nil {
		theirs, err := data.ExportSecrets(r.ctx)
		if err != nil {
			return nil, err
		}
		if got, err := st.MergeSecrets(r.ctx, theirs, ""); err != nil {
			return nil, err
		} else if len(got) > 0 {
			fmt.Fprintf(os.Stderr, "secrets: %s from %s\n", strings.Join(got, ", "), data.Path())
		}
	}
	all, err := st.ExportSecrets(r.ctx)
	if err != nil {
		return nil, err
	}
	if data != nil {
		if got, err := data.MergeSecrets(r.ctx, all, ""); err != nil {
			return nil, err
		} else if len(got) > 0 {
			fmt.Fprintf(os.Stderr, "secrets: %s into %s\n", strings.Join(got, ", "), data.Path())
		}
	}
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		b = []byte("{}")
	}
	if err := writeIfChanged(r.Path(imageSecretsFile), append(b, '\n'), 0o600); err != nil {
		return nil, err
	}
	if err := r.syncAIAuth(st, data, privateDir); err != nil {
		return nil, err
	}
	if err := r.syncWebAccounts(st, data, privateDir); err != nil {
		return nil, err
	}
	var names []string
	for _, k := range settings.KnownSecrets {
		if _, ok := all[k.Name]; ok {
			names = append(names, k.Name)
		} else {
			names = append(names, k.Name+" (not set: "+k.Get+")")
		}
	}
	fmt.Fprintf(os.Stderr, "secrets: %s\n", strings.Join(names, ", "))
	return all, nil
}

type aiAuthSpec struct {
	name   string
	ns     string
	file   string
	parse  func([]byte) (map[string]any, error)
	expiry func(map[string]any) int64
}

var aiAuthSpecs = []aiAuthSpec{
	{"claude", settings.Claude, "claude.credentials.json", parsePrivateClaudeAuth, oauthExpiryMS},
	{"grok", settings.Grok, "grok.auth.json", parsePrivateGrokAuth, oauthExpiryMS},
	{"antigravity", settings.Antigravity, "antigravity.oauth_creds.json", parsePrivateAntigravityAuth, oauthExpiryMS},
}

// syncAIAuth merges CLI OAuth/OIDC files from PRIVATE_DIR/ai/ with host and
// GODEEPDATA godeep.db (freshest expiry wins) and writes apps/sh/secrets/ai_auth.json.
func (r *Run) syncAIAuth(st, data *settings.Store, privateDir string) error {
	out := map[string]map[string]any{}
	var present []string
	for _, sp := range aiAuthSpecs {
		var best map[string]any
		var bestExp int64
		consider := func(m map[string]any) {
			if len(m) == 0 {
				return
			}
			exp := sp.expiry(m)
			if best == nil || exp > bestExp {
				best = m
				bestExp = exp
			}
		}
		var hostCur map[string]any
		if ok, err := st.Get(r.ctx, sp.ns, "oauth", &hostCur); err == nil && ok {
			consider(hostCur)
		}
		var dataCur map[string]any
		if data != nil {
			if ok, err := data.Get(r.ctx, sp.ns, "oauth", &dataCur); err == nil && ok {
				consider(dataCur)
			}
		}
		if privateDir != "" {
			p := filepath.Join(privateDir, "ai", sp.file)
			if raw, err := os.ReadFile(p); err == nil {
				if parsed, perr := sp.parse(raw); perr == nil {
					consider(parsed)
				} else {
					fmt.Fprintf(os.Stderr, "secrets: %s: %v\n", p, perr)
				}
			}
		}
		if best == nil {
			continue
		}
		if len(hostCur) == 0 || sp.expiry(best) > sp.expiry(hostCur) {
			if err := st.Put(r.ctx, sp.ns, "oauth", best); err != nil {
				return err
			}
			fmt.Fprintf(os.Stderr, "secrets: %s oauth into %s\n", sp.name, st.Path())
		}
		if data != nil && (len(dataCur) == 0 || sp.expiry(best) > sp.expiry(dataCur)) {
			if err := data.Put(r.ctx, sp.ns, "oauth", best); err != nil {
				return err
			}
			fmt.Fprintf(os.Stderr, "secrets: %s oauth into %s\n", sp.name, data.Path())
		}
		out[sp.name] = best
		present = append(present, sp.name)
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	if len(out) == 0 {
		b = []byte("{}")
	}
	if err := writeIfChanged(r.Path(imageAIAuthFile), append(b, '\n'), 0o600); err != nil {
		return err
	}
	sort.Strings(present)
	if len(present) > 0 {
		fmt.Fprintf(os.Stderr, "secrets: ai auth: %s\n", strings.Join(present, ", "))
	}
	return nil
}

func parseDotenvBytes(raw []byte) map[string]string {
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

func parsePrivateClaudeAuth(raw []byte) (map[string]any, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if sub, ok := doc["claudeAiOauth"].(map[string]any); ok {
		doc = sub
	}
	if mapFirstStr(doc, "accessToken", "access_token") == "" {
		return nil, errors.New("missing accessToken")
	}
	if ms := oauthExpiryMS(doc); ms > 0 {
		doc["expiresAt"] = ms
	}
	return doc, nil
}

func parsePrivateGrokAuth(raw []byte) (map[string]any, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if mapFirstStr(doc, "key", "access_token", "accessToken") != "" {
		if ms := oauthExpiryMS(doc); ms > 0 {
			doc["expiresAt"] = ms
		}
		return doc, nil
	}
	var best map[string]any
	for _, v := range doc {
		sub, ok := v.(map[string]any)
		if !ok || mapFirstStr(sub, "key", "access_token", "accessToken") == "" {
			continue
		}
		if best == nil || oauthExpiryMS(sub) > oauthExpiryMS(best) {
			best = sub
		}
	}
	if best == nil {
		return nil, errors.New("missing key")
	}
	if ms := oauthExpiryMS(best); ms > 0 {
		best["expiresAt"] = ms
	}
	return best, nil
}

func parsePrivateAntigravityAuth(raw []byte) (map[string]any, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if sub, ok := doc["installed"].(map[string]any); ok {
		doc = sub
	} else if sub, ok := doc["web"].(map[string]any); ok {
		doc = sub
	}
	hasAccess := mapFirstStr(doc, "access_token", "accessToken") != ""
	hasRefresh := mapFirstStr(doc, "refresh_token", "refreshToken") != "" && mapFirstStr(doc, "client_id", "clientId") != ""
	if !hasAccess && !hasRefresh {
		return nil, errors.New("missing access_token (or refresh_token + client_id)")
	}
	if ms := oauthExpiryMS(doc); ms > 0 {
		doc["expiry_date"] = ms
	}
	return doc, nil
}

func mapFirstStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func oauthExpiryMS(m map[string]any) int64 {
	for _, k := range []string{"expiresAt", "expiry_date", "expires_at"} {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case int64:
			if t > 0 && t < 1e12 {
				return t * 1000
			}
			return t
		case float64:
			n := int64(t)
			if n > 0 && n < 1e12 {
				return n * 1000
			}
			return n
		case json.Number:
			if n, err := t.Int64(); err == nil && n > 0 {
				if n < 1e12 {
					return n * 1000
				}
				return n
			}
		case string:
			s := strings.TrimSpace(t)
			if s == "" {
				continue
			}
			if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
				if n < 1e12 {
					return n * 1000
				}
				return n
			}
			if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
				return ts.UnixMilli()
			}
			if ts, err := time.Parse(time.RFC3339, s); err == nil {
				return ts.UnixMilli()
			}
		}
	}
	return 0
}

// godeepDataStore is GODEEPDATA's godeep.db when the volume is mounted
// here, else nil: at GODEEPDATA_MNT when it is set, otherwise at its
// default (/Volumes/GODEEPDATA) or /mnt/godeepdata (Omarchy). Call done
// when finished with it: a volume held open can't be removed or ejected.
func (r *Run) godeepDataStore() (st *settings.Store, done func()) {
	mnt, from := r.vars.lookup(r, "GODEEPDATA_MNT")
	places := []string{mnt}
	if from == "default" {
		places = append(places, "/mnt/godeepdata")
	}
	for _, mnt := range places {
		if mnt == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(mnt, settings.File)); err != nil {
			continue
		}
		vol, err := hostdir.Open(mnt)
		if err != nil {
			continue
		}
		return settings.Open(vol), func() { vol.Close() }
	}
	return nil, func() {}
}

package sh

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"godeep/pkg/ai"
	"godeep/pkg/settings"
)

func aiNamespace(p ai.Provider) string {
	switch p {
	case ai.ProviderClaude:
		return settings.Claude
	case ai.ProviderGrok:
		return settings.Grok
	case ai.ProviderAntigravity:
		return settings.Antigravity
	default:
		return string(p)
	}
}

func lookupShellEnv(ctx context.Context, env Env, names ...string) string {
	for _, name := range names {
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
	}
	if st, err := godeepDB(ctx, env); err == nil {
		if m, err := st.Env(ctx); err == nil {
			for _, name := range names {
				if v := m[name]; v != "" {
					return v
				}
			}
		}
	}
	for _, name := range names { // secrets in godeep.db (secrets.go)
		if v := lookupSecret(ctx, env, name); v != "" {
			return v
		}
	}
	for _, name := range names {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v
		}
	}
	return ""
}

func aiHTTPClient(ctx context.Context, env Env) (*http.Client, func(), error) {
	n, err := network(ctx, env)
	if err != nil {
		return nil, nil, err
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return n.Dial(ctx, "tcp", addr)
		},
		TLSClientConfig: &tls.Config{Time: wallNow(env)},
	}
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, tr.CloseIdleConnections, nil
}

func aiResolveModel(ctx context.Context, env Env, p ai.Provider, flagModel string) string {
	if flagModel != "" {
		return flagModel
	}
	switch p {
	case ai.ProviderClaude:
		if v := lookupShellEnv(ctx, env, "CLAUDE_MODEL"); v != "" {
			return v
		}
	case ai.ProviderGrok:
		if v := lookupShellEnv(ctx, env, "GROK_MODEL", "XAI_MODEL"); v != "" {
			return v
		}
	case ai.ProviderAntigravity:
		if v := lookupShellEnv(ctx, env, "ANTIGRAVITY_MODEL", "GEMINI_MODEL"); v != "" {
			return v
		}
	}
	if stores, err := claudeStores(ctx, env); err == nil {
		for _, st := range stores {
			var model string
			if ok, err := st.Get(ctx, aiNamespace(p), "model", &model); err == nil && ok && model != "" {
				return model
			}
		}
	}
	if p == ai.ProviderClaude && aiClaudeUsesOAuth(ctx, env) {
		return ai.DefaultOAuthModel(p)
	}
	return ai.DefaultModel(p)
}

// aiClaudeUsesOAuth reports whether Claude will authenticate using an OAuth
// subscription token rather than an Anthropic API key.
func aiClaudeUsesOAuth(ctx context.Context, env Env) bool {
	if lookupShellEnv(ctx, env, "ANTHROPIC_API_KEY") != "" {
		return false
	}
	oauth, apiKey, err := claudeLoad(ctx, env)
	return err == nil && apiKey == "" && oauth != nil
}

func aiResolveBaseURL(ctx context.Context, env Env, p ai.Provider) string {
	switch p {
	case ai.ProviderClaude:
		if v := lookupShellEnv(ctx, env, "ANTHROPIC_BASE_URL"); v != "" {
			return v
		}
	case ai.ProviderGrok:
		if v := lookupShellEnv(ctx, env, "XAI_BASE_URL", "GROK_BASE_URL"); v != "" {
			return v
		}
	case ai.ProviderAntigravity:
		if v := lookupShellEnv(ctx, env, "GEMINI_BASE_URL", "ANTIGRAVITY_BASE_URL"); v != "" {
			return v
		}
	}
	if stores, err := claudeStores(ctx, env); err == nil {
		for _, st := range stores {
			var base string
			if ok, err := st.Get(ctx, aiNamespace(p), "base_url", &base); err == nil && ok && base != "" {
				return base
			}
		}
	}
	return ai.DefaultBaseURL(p)
}

func aiLoadCredential(ctx context.Context, env Env, p ai.Provider) (ai.Credential, string, error) {
	switch p {
	case ai.ProviderClaude:
		return aiLoadClaude(ctx, env)
	case ai.ProviderGrok:
		return aiLoadGrok(ctx, env)
	case ai.ProviderAntigravity:
		return aiLoadAntigravity(ctx, env)
	default:
		return ai.Credential{}, "", fmt.Errorf("unknown provider %q", p)
	}
}

func aiLoadClaude(ctx context.Context, env Env) (ai.Credential, string, error) {
	if k := lookupShellEnv(ctx, env, "ANTHROPIC_API_KEY"); k != "" {
		return ai.Credential{Kind: "api_key", Token: k}, "ANTHROPIC_API_KEY (secrets)", nil
	}
	oauth, apiKey, err := claudeLoad(ctx, env)
	if err == nil {
		if apiKey != "" {
			return ai.Credential{Kind: "api_key", Token: apiKey}, "api_key (godeep.db)", nil
		}
		if !claudeTokenFresh(oauth, wallNow(env)()) {
			if rerr := claudeRefresh(ctx, env, oauth); rerr != nil {
				return ai.Credential{}, "", fmt.Errorf("%w\nclaude: the login copied from Claude Code expired and can't be renewed here: Claude Code renews it itself, which cancels godeep's copy. Store an API key instead: secrets set ANTHROPIC_API_KEY (%s)", rerr, knownSecretGet("ANTHROPIC_API_KEY"))
			}
			if serr := claudeSave(ctx, env, oauth); serr != nil {
				return ai.Credential{}, "", serr
			}
		}
		tok := oauthString(oauth, "accessToken")
		sub := oauthString(oauth, "subscriptionType")
		if sub == "" {
			sub = "oauth"
		}
		return ai.Credential{
			Kind:    "oauth",
			Token:   tok,
			Secrets: []string{tok, oauthString(oauth, "refreshToken")},
		}, "oauth (" + sub + ")", nil
	}
	return ai.Credential{}, "", fmt.Errorf("no credentials: secrets set ANTHROPIC_API_KEY (%s)", knownSecretGet("ANTHROPIC_API_KEY"))
}

func aiLoadGrok(ctx context.Context, env Env) (ai.Credential, string, error) {
	if k := lookupShellEnv(ctx, env, "XAI_API_KEY", "GROK_API_KEY"); k != "" {
		return ai.Credential{Kind: "api_key", Token: k}, "XAI_API_KEY (secrets)", nil
	}
	var best map[string]any
	var bestSrc string
	consider := func(m map[string]any, src string) {
		if firstString(m, "key", "access_token", "accessToken") == "" {
			return
		}
		if best == nil || grokExpiry(m) > grokExpiry(best) {
			best = m
			bestSrc = src
		}
	}
	if stores, err := claudeStores(ctx, env); err == nil {
		for _, st := range stores {
			imageSecrets(ctx, st)
			var key string
			if ok, err := st.Get(ctx, settings.Grok, "api_key", &key); err == nil && ok && key != "" {
				return ai.Credential{Kind: "api_key", Token: key}, "api_key (" + st.Path() + ")", nil
			}
			var m map[string]any
			if ok, err := st.Get(ctx, settings.Grok, "oauth", &m); err == nil && ok {
				consider(m, "oauth ("+st.Path()+")")
			}
		}
	}
	if k, src, err := readGrokHostKey(); err == nil && k != "" {
		return ai.Credential{Kind: "api_key", Token: k}, src, nil
	}
	if raw, err := readGrokHostOAuth(); err == nil {
		if m, perr := parseGrokOAuth(raw); perr == nil {
			consider(m, "oauth (~/.grok/auth.json)")
		}
	}
	if best != nil {
		tok := firstString(best, "key", "access_token", "accessToken")
		return ai.Credential{
			Kind:    "oauth",
			Token:   tok,
			Secrets: []string{tok, firstString(best, "refresh_token", "refreshToken")},
		}, bestSrc, nil
	}
	return ai.Credential{}, "", fmt.Errorf("no credentials: secrets set XAI_API_KEY (%s)", knownSecretGet("XAI_API_KEY"))
}

func aiLoadAntigravity(ctx context.Context, env Env) (ai.Credential, string, error) {
	if k := lookupShellEnv(ctx, env, "GEMINI_API_KEY", "GOOGLE_API_KEY", "ANTIGRAVITY_API_KEY"); k != "" {
		return ai.Credential{Kind: "api_key", Token: k}, "GEMINI_API_KEY (secrets)", nil
	}
	var best map[string]any
	consider := func(m map[string]any) {
		if firstString(m, "access_token", "accessToken") == "" {
			return
		}
		if best == nil || googleExpiry(m) > googleExpiry(best) {
			best = m
		}
	}
	var dbKey, dbKeyPath string
	if stores, err := claudeStores(ctx, env); err == nil {
		for _, st := range stores {
			imageSecrets(ctx, st)
			var m map[string]any
			if ok, err := st.Get(ctx, settings.Antigravity, "oauth", &m); err == nil && ok {
				consider(m)
			}
			var k string
			if ok, err := st.Get(ctx, settings.Antigravity, "api_key", &k); err == nil && ok && k != "" && dbKey == "" {
				dbKey = k
				dbKeyPath = st.Path()
			}
		}
	}
	if raw, err := readAntigravityHostOAuth(); err == nil {
		if m, err := parseGoogleOAuth(raw); err == nil {
			consider(m)
		}
	}
	if best != nil {
		if !googleTokenFresh(best, wallNow(env)()) {
			cl, cleanup, cerr := aiHTTPClient(ctx, env)
			var rerr error
			if cerr != nil {
				rerr = cerr
			} else {
				rerr = ai.RefreshGoogleOAuth(ctx, cl, "", best)
				cleanup()
			}
			if rerr != nil {
				if dbKey == "" {
					if k, src, kerr := readAntigravityHostKey(); kerr == nil && k != "" {
						return ai.Credential{Kind: "api_key", Token: k}, src, nil
					}
					return ai.Credential{}, "", fmt.Errorf("%w\nagy: stored Google OAuth expired and cannot be refreshed here; store a Gemini API key instead: secrets set GEMINI_API_KEY (%s)", rerr, knownSecretGet("GEMINI_API_KEY"))
				}
				best = nil
			} else {
				_ = saveAntigravityOAuth(ctx, env, best)
			}
		}
		if best != nil {
			tok := firstString(best, "access_token", "accessToken")
			return ai.Credential{
				Kind:    "oauth",
				Token:   tok,
				Secrets: []string{tok, firstString(best, "refresh_token", "refreshToken"), firstString(best, "client_secret", "clientSecret")},
			}, "oauth", nil
		}
	}
	if dbKey != "" {
		return ai.Credential{Kind: "api_key", Token: dbKey}, "api_key (" + dbKeyPath + ")", nil
	}
	if k, src, err := readAntigravityHostKey(); err == nil && k != "" {
		return ai.Credential{Kind: "api_key", Token: k}, src, nil
	}
	return ai.Credential{}, "", fmt.Errorf("no credentials: secrets set GEMINI_API_KEY (%s)", knownSecretGet("GEMINI_API_KEY"))
}

func parseGrokOAuth(raw []byte) (map[string]any, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("grok: oauth credentials: %w", err)
	}
	normalize := func(m map[string]any) map[string]any {
		if ms := grokExpiry(m); ms > 0 {
			m["expiresAt"] = ms
		}
		return m
	}
	if firstString(doc, "key", "access_token", "accessToken") != "" {
		return normalize(doc), nil
	}
	var best map[string]any
	for _, v := range doc {
		sub, ok := v.(map[string]any)
		if !ok || firstString(sub, "key", "access_token", "accessToken") == "" {
			continue
		}
		if best == nil || grokExpiry(sub) > grokExpiry(best) {
			best = sub
		}
	}
	if best == nil {
		return nil, errors.New("grok: credentials missing key")
	}
	return normalize(best), nil
}

func grokExpiry(m map[string]any) int64 {
	if n := firstInt(m, "expiresAt", "expiry_date", "expires_at"); n > 0 {
		if n < 1e12 {
			n *= 1000
		}
		return n
	}
	if s := firstString(m, "expires_at", "expiresAt"); s != "" {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.UnixMilli()
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

func parseGoogleOAuth(raw []byte) (map[string]any, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("antigravity: oauth credentials: %w", err)
	}
	if inner, ok := doc["installed"].(map[string]any); ok {
		doc = inner
	} else if inner, ok := doc["web"].(map[string]any); ok {
		doc = inner
	}
	if firstString(doc, "access_token", "accessToken") == "" {
		return nil, errors.New("antigravity: credentials missing access_token")
	}
	return doc, nil
}

func googleExpiry(m map[string]any) int64 {
	n := firstInt(m, "expiry_date", "expires_at", "expiresAt")
	if n > 0 && n < 1e12 {
		n *= 1000
	}
	return n
}

func googleTokenFresh(m map[string]any, now time.Time) bool {
	ms := googleExpiry(m)
	if ms <= 0 {
		return true // no expiry recorded; attempt use directly
	}
	return time.UnixMilli(ms).After(now.Add(5 * time.Minute))
}

func googleExpiryText(m map[string]any, now time.Time) string {
	ms := googleExpiry(m)
	if ms <= 0 {
		return "no expiry"
	}
	exp := time.UnixMilli(ms)
	if exp.After(now) {
		return "valid for " + exp.Sub(now).Round(time.Minute).String()
	}
	return "expired " + now.Sub(exp).Round(time.Minute).String() + " ago"
}

func saveAntigravityOAuth(ctx context.Context, env Env, oauth map[string]any) error {
	if err := aiSaveKey(ctx, env, settings.Antigravity, "oauth", oauth); err != nil {
		return err
	}
	return writeAntigravityHostOAuth(oauth)
}

func aiSaveKey(ctx context.Context, env Env, ns, key string, val any) error {
	stores, err := claudeStores(ctx, env)
	if err != nil {
		return err
	}
	if len(stores) == 0 {
		return errors.New("no godeep.db to write")
	}
	for _, st := range stores {
		if err := st.Put(ctx, ns, key, val); err != nil {
			return fmt.Errorf("%s: %s: %w", ns, st.Path(), err)
		}
	}
	return nil
}

func aiDeleteKey(ctx context.Context, env Env, ns, key string) error {
	stores, err := claudeStores(ctx, env)
	if err != nil {
		return err
	}
	for _, st := range stores {
		if err := st.Delete(ctx, ns, key); err != nil {
			return fmt.Errorf("%s: %s: %w", ns, st.Path(), err)
		}
	}
	return nil
}

func aiAuthCmd(ctx context.Context, env Env, p ai.Provider, args []string) error {
	cmd := string(p)
	if len(args) == 0 {
		return aiAuthStatus(ctx, env, p)
	}
	switch args[0] {
	case "key":
		var key string
		if len(args) == 2 {
			key = strings.TrimSpace(args[1])
		} else if len(args) == 1 {
			switch p {
			case ai.ProviderClaude:
				key, _, _ = readClaudeHostAPIKey()
				if key == "" {
					key = lookupShellEnv(ctx, env, "ANTHROPIC_API_KEY")
				}
			case ai.ProviderGrok:
				key, _, _ = readGrokHostKey()
				if key == "" {
					key = lookupShellEnv(ctx, env, "XAI_API_KEY", "GROK_API_KEY")
				}
			case ai.ProviderAntigravity:
				key, _, _ = readAntigravityHostKey()
				if key == "" {
					key = lookupShellEnv(ctx, env, "GEMINI_API_KEY", "GOOGLE_API_KEY", "ANTIGRAVITY_API_KEY")
				}
			}
			if key == "" && env.TTY != nil {
				fmt.Fprintf(env.out(), "Enter %s API key: ", ai.DisplayName(p))
				line, err := env.TTY.ReadLine(ctx)
				if err != nil {
					return err
				}
				key = strings.TrimSpace(line)
			}
		} else {
			return fmt.Errorf("usage: %s auth key [API_KEY]", cmd)
		}
		if key == "" {
			return fmt.Errorf("%s auth key: empty key", cmd)
		}
		if err := aiSaveKey(ctx, env, aiNamespace(p), "api_key", key); err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "%s: stored api_key in godeep.db (%d chars)\n", cmd, len(key))
		return nil

	case "model":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return fmt.Errorf("usage: %s auth model MODEL", cmd)
		}
		model := strings.TrimSpace(args[1])
		if err := aiSaveKey(ctx, env, aiNamespace(p), "model", model); err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "%s: default model set to %s\n", cmd, model)
		return nil

	case "base":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return fmt.Errorf("usage: %s auth base URL", cmd)
		}
		base := strings.TrimSpace(args[1])
		if err := aiSaveKey(ctx, env, aiNamespace(p), "base_url", base); err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "%s: base URL set to %s\n", cmd, base)
		return nil

	case "clear":
		if len(args) != 1 {
			return fmt.Errorf("usage: %s auth clear", cmd)
		}
		ns := aiNamespace(p)
		_ = aiDeleteKey(ctx, env, ns, "oauth")
		_ = aiDeleteKey(ctx, env, ns, "api_key")
		fmt.Fprintf(env.out(), "%s: cleared stored credentials\n", cmd)
		return nil

	case "import":
		return aiAuthImport(ctx, env, p, args[1:])

	default:
		return fmt.Errorf("usage: %s auth [import [VOLUME:PATH] | key [KEY] | model MODEL | clear]", cmd)
	}
}

func aiAuthStatus(ctx context.Context, env Env, p ai.Provider) error {
	model := aiResolveModel(ctx, env, p, "")
	if p == ai.ProviderClaude {
		if oauth, apiKey, err := claudeLoad(ctx, env); err == nil {
			if apiKey != "" {
				fmt.Fprintf(env.out(), "claude: api_key (%d chars), model %s\n", len(apiKey), model)
				return nil
			}
			fmt.Fprintf(env.out(), "claude: subscription %s, tier %s, %s, model %s\n",
				oauthString(oauth, "subscriptionType"), oauthString(oauth, "rateLimitTier"),
				claudeExpiryText(oauth, time.Now()), model)
			return nil
		}
	}
	cred, src, err := aiLoadCredential(ctx, env, p)
	if err != nil {
		return err
	}
	fmt.Fprintf(env.out(), "%s: %s (%d chars), model %s\n", p, src, len(cred.Token), model)
	return nil
}

func aiAuthImport(ctx context.Context, env Env, p ai.Provider, args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: %s auth import [VOLUME:PATH]", p)
	}
	if p == ai.ProviderClaude {
		return claudeAuth(ctx, env, append([]string{"import"}, args...))
	}
	var raw []byte
	var err error
	if len(args) == 1 {
		raw, err = readShellFile(ctx, env, args[0])
		if err != nil {
			return err
		}
	} else if p == ai.ProviderAntigravity {
		raw, err = readAntigravityHostOAuth()
		if err != nil {
			k, src, kerr := readAntigravityHostKey()
			if kerr != nil {
				return err
			}
			if err := aiSaveKey(ctx, env, settings.Antigravity, "api_key", k); err != nil {
				return err
			}
			fmt.Fprintf(env.out(), "antigravity: stored api_key from %s\n", src)
			return nil
		}
	} else if p == ai.ProviderGrok {
		if k, src, kerr := readGrokHostKey(); kerr == nil {
			if err := aiSaveKey(ctx, env, settings.Grok, "api_key", k); err != nil {
				return err
			}
			fmt.Fprintf(env.out(), "grok: stored api_key from %s\n", src)
			return nil
		}
		raw, err = readGrokHostOAuth()
		if err != nil {
			return err
		}
	}

	if p == ai.ProviderGrok {
		if oauth, perr := parseGrokOAuth(raw); perr == nil {
			if err := aiSaveKey(ctx, env, settings.Grok, "oauth", oauth); err != nil {
				return err
			}
			fmt.Fprintf(env.out(), "grok: stored oauth (%s)\n", googleExpiryText(oauth, time.Now()))
			return nil
		}
	}
	if p == ai.ProviderAntigravity {
		if oauth, perr := parseGoogleOAuth(raw); perr == nil {
			if err := aiSaveKey(ctx, env, settings.Antigravity, "oauth", oauth); err != nil {
				return err
			}
			fmt.Fprintf(env.out(), "antigravity: stored oauth (%s)\n", googleExpiryText(oauth, time.Now()))
			return nil
		}
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) == nil {
		if k := firstString(doc, "apiKey", "api_key", "xaiApiKey", "geminiApiKey"); k != "" {
			if err := aiSaveKey(ctx, env, aiNamespace(p), "api_key", k); err != nil {
				return err
			}
			fmt.Fprintf(env.out(), "%s: stored api_key (%d chars)\n", p, len(k))
			return nil
		}
	}
	text := strings.TrimSpace(string(raw))
	if text != "" && !strings.ContainsAny(text, "\r\n ") {
		if err := aiSaveKey(ctx, env, aiNamespace(p), "api_key", text); err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "%s: stored api_key (%d chars)\n", p, len(text))
		return nil
	}
	return fmt.Errorf("%s: unrecognized credential format", p)
}

func aiSyncCmd(ctx context.Context, env Env) error {
	out := env.out()
	// 1. Claude: OAuth file first, else ANTHROPIC_API_KEY
	if err := claudeAuth(ctx, env, []string{"import"}); err == nil {
		// printed by claudeAuth
	} else if k, src, kerr := readClaudeHostAPIKey(); kerr == nil {
		if serr := aiSaveKey(ctx, env, settings.Claude, "api_key", k); serr != nil {
			fmt.Fprintf(out, "claude: %v\n", serr)
		} else {
			fmt.Fprintf(out, "claude: stored api_key from %s\n", src)
		}
	} else {
		fmt.Fprintf(out, "claude: skipped (%v)\n", err)
	}

	// 2. Grok: env / ~/.grok API key, else ~/.grok/auth.json
	if k, src, err := readGrokHostKey(); err == nil {
		if serr := aiSaveKey(ctx, env, settings.Grok, "api_key", k); serr != nil {
			fmt.Fprintf(out, "grok: %v\n", serr)
		} else {
			fmt.Fprintf(out, "grok: stored api_key from %s\n", src)
		}
	} else if raw, oerr := readGrokHostOAuth(); oerr == nil {
		if oauth, perr := parseGrokOAuth(raw); perr != nil {
			fmt.Fprintf(out, "grok: skipped (%v)\n", perr)
		} else if serr := aiSaveKey(ctx, env, settings.Grok, "oauth", oauth); serr != nil {
			fmt.Fprintf(out, "grok: %v\n", serr)
		} else {
			fmt.Fprintf(out, "grok: stored oauth (%s)\n", googleExpiryText(oauth, time.Now()))
		}
	} else {
		fmt.Fprintf(out, "grok: skipped (%v)\n", err)
	}

	// 3. Antigravity: ~/.gemini/oauth_creds.json, then API key
	syncedAG := false
	if raw, err := readAntigravityHostOAuth(); err == nil {
		if oauth, perr := parseGoogleOAuth(raw); perr == nil {
			if serr := aiSaveKey(ctx, env, settings.Antigravity, "oauth", oauth); serr != nil {
				fmt.Fprintf(out, "antigravity: %v\n", serr)
			} else {
				fmt.Fprintf(out, "antigravity: stored oauth (%s)\n", googleExpiryText(oauth, time.Now()))
				syncedAG = true
			}
		}
	}
	if !syncedAG {
		if k, src, err := readAntigravityHostKey(); err == nil {
			if serr := aiSaveKey(ctx, env, settings.Antigravity, "api_key", k); serr != nil {
				fmt.Fprintf(out, "antigravity: %v\n", serr)
			} else {
				fmt.Fprintf(out, "antigravity: stored api_key from %s\n", src)
				syncedAG = true
			}
		}
	}
	if !syncedAG {
		fmt.Fprintln(out, "antigravity: skipped (no ~/.gemini/oauth_creds.json or GEMINI_API_KEY)")
	}
	return nil
}

// knownSecretGet is where to make secret name.
func knownSecretGet(name string) string {
	for _, k := range settings.KnownSecrets {
		if k.Name == name {
			return k.Get
		}
	}
	return ""
}

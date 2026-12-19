package sh

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"godeep/kernel/proc"
	"godeep/pkg/ai"
	"godeep/pkg/gooutside"
	"godeep/pkg/settings"
)

// Antigravity / agy credentials in godeep.db (namespace antigravity, keys
// oauth, api_key, oauth_client_id, project; plus secrets GEMINI_API_KEY and
// GOOGLE_OAUTH_CLIENT_SECRET). Mirrors claude.go: freshest-expiry load across
// every mounted godeep.db + host files, automatic OAuth refresh over native
// TLS with write-back to every store, ADC (application_default_credentials)
// import, quota-project support, and PKCE OAuth 2.0 login.

const (
	googleAuthURL        = "https://accounts.google.com/o/oauth2/v2/auth"
	googleDefaultScope   = "https://www.googleapis.com/auth/generative-language.retriever https://www.googleapis.com/auth/cloud-platform"
	antigravityOAuthKey  = "oauth"
	antigravityClientKey = "oauth_client_id"
	antigravityProjKey   = "project"
	antigravityPeerKey   = "peer"
)

// antigravityCmd is the agy / antigravity builtin (kept by name for antigravity_live_test).
func antigravityCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	return aiAgentCmd(ai.ProviderAntigravity)(ctx, env, p, args)
}

type antigravityCredState struct {
	oauth        map[string]any
	oauthSrc     string
	apiKey       string
	apiKeySrc    string
	clientID     string
	clientSecret string
	quotaProject string
}

// antigravityLoad collects Antigravity/Gemini credentials across env/secrets,
// every mounted godeep.db, and (on a host) ~/.gemini/oauth_creds.json and
// ~/.config/gcloud/application_default_credentials.json. The freshest OAuth
// expiry wins, and stored client_id/client_secret/project are folded in so
// refresh and quota headers work automatically.
func antigravityLoad(ctx context.Context, env Env) (antigravityCredState, error) {
	var st antigravityCredState
	if k := lookupShellEnv(ctx, env, "GEMINI_API_KEY", "GOOGLE_API_KEY", "ANTIGRAVITY_API_KEY"); k != "" {
		st.apiKey = k
		st.apiKeySrc = "GEMINI_API_KEY (secrets)"
	}
	st.clientID = lookupShellEnv(ctx, env, "GOOGLE_OAUTH_CLIENT_ID", "GEMINI_OAUTH_CLIENT_ID")
	st.clientSecret = lookupShellEnv(ctx, env, "GOOGLE_OAUTH_CLIENT_SECRET", "GEMINI_OAUTH_CLIENT_SECRET")
	st.quotaProject = lookupShellEnv(ctx, env, "GOOGLE_CLOUD_PROJECT", "GCLOUD_PROJECT")

	consider := func(m map[string]any, src string) {
		if len(m) == 0 {
			return
		}
		hasAccess := firstString(m, "access_token", "accessToken") != ""
		hasRefresh := firstString(m, "refresh_token", "refreshToken") != "" && firstString(m, "client_id", "clientId") != ""
		if !hasAccess && !hasRefresh {
			return
		}
		if st.oauth == nil {
			st.oauth = cloneMap(m)
			st.oauthSrc = src
			return
		}
		// Prefer a refreshable credential over an expired non-refreshable one,
		// otherwise keep the newest expiry.
		curExp := googleExpiry(st.oauth)
		candExp := googleExpiry(m)
		curRefreshable := firstString(st.oauth, "refresh_token", "refreshToken") != "" && firstString(st.oauth, "client_id", "clientId") != ""
		now := wallNow(env)()
		curFresh := hasAccessToken(st.oauth) && googleTokenFresh(st.oauth, now)
		candFresh := hasAccess && googleTokenFresh(m, now)
		switch {
		case candFresh && !curFresh:
			st.oauth = cloneMap(m)
			st.oauthSrc = src
		case !candFresh && curFresh:
			// keep current fresh token
		case hasRefresh && !curRefreshable:
			st.oauth = cloneMap(m)
			st.oauthSrc = src
		case candExp > curExp:
			st.oauth = cloneMap(m)
			st.oauthSrc = src
		}
	}

	if stores, err := claudeStores(ctx, env); err == nil {
		for _, db := range stores {
			imageSecrets(ctx, db)
			if st.apiKey == "" {
				for _, secName := range []string{"GEMINI_API_KEY", "GOOGLE_API_KEY", "ANTIGRAVITY_API_KEY"} {
					if v, ok, err := db.Secret(ctx, secName); err == nil && ok && v != "" {
						st.apiKey = v
						st.apiKeySrc = secName + " (" + db.Path() + ")"
						break
					}
				}
			}
			if st.clientSecret == "" {
				if v, ok, err := db.Secret(ctx, "GOOGLE_OAUTH_CLIENT_SECRET"); err == nil && ok && v != "" {
					st.clientSecret = v
				}
			}
			var m map[string]any
			if ok, err := db.Get(ctx, settings.Antigravity, antigravityOAuthKey, &m); err == nil && ok {
				consider(m, "oauth ("+db.Path()+")")
			}
			var k string
			if ok, err := db.Get(ctx, settings.Antigravity, "api_key", &k); err == nil && ok && k != "" && st.apiKey == "" {
				st.apiKey = k
				st.apiKeySrc = "api_key (" + db.Path() + ")"
			}
			var cid string
			if ok, err := db.Get(ctx, settings.Antigravity, antigravityClientKey, &cid); err == nil && ok && cid != "" && st.clientID == "" {
				st.clientID = cid
			}
			var proj string
			if ok, err := db.Get(ctx, settings.Antigravity, antigravityProjKey, &proj); err == nil && ok && proj != "" && st.quotaProject == "" {
				st.quotaProject = proj
			}
		}
	}
	if raw, err := readAntigravityHostOAuth(); err == nil {
		if m, perr := parseGoogleOAuth(raw); perr == nil {
			consider(m, "oauth (~/.gemini/oauth_creds.json)")
		}
	}
	if raw, src, err := readAntigravityHostADC(); err == nil {
		if m, perr := parseGoogleOAuth(raw); perr == nil {
			consider(m, "oauth ("+src+")")
		}
	}
	if st.apiKey == "" {
		if k, src, err := readAntigravityHostKey(); err == nil && k != "" {
			st.apiKey = k
			st.apiKeySrc = src
		}
	}
	if st.oauth != nil {
		normalizeGoogleOAuth(st.oauth)
		if firstString(st.oauth, "client_id", "clientId") == "" && st.clientID != "" {
			st.oauth["client_id"] = st.clientID
		}
		if firstString(st.oauth, "client_secret", "clientSecret") == "" && st.clientSecret != "" {
			st.oauth["client_secret"] = st.clientSecret
		}
		if st.quotaProject == "" {
			st.quotaProject = firstString(st.oauth, "quota_project_id", "project_id", "projectId")
		}
	}
	if st.apiKey == "" && st.oauth == nil {
		return st, fmt.Errorf("no credentials: secrets set GEMINI_API_KEY (%s), or agy auth login / agy auth import", knownSecretGet("GEMINI_API_KEY"))
	}
	return st, nil
}

func hasAccessToken(m map[string]any) bool {
	return firstString(m, "access_token", "accessToken") != ""
}

func cloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	cp := make(map[string]any, len(m))
	for k, v := range m {
		cp[k] = v
	}
	return cp
}

// aiLoadAntigravity returns the active Credential for agy / antigravity.
// Priority: GEMINI_API_KEY (secrets/env) -> fresh or refreshable OAuth ->
// stored api_key -> host API key.
func aiLoadAntigravity(ctx context.Context, env Env) (ai.Credential, string, error) {
	if k := lookupShellEnv(ctx, env, "GEMINI_API_KEY", "GOOGLE_API_KEY", "ANTIGRAVITY_API_KEY"); k != "" {
		return ai.Credential{Kind: "api_key", Token: k}, "GEMINI_API_KEY (secrets)", nil
	}
	st, err := antigravityLoad(ctx, env)
	if err != nil {
		return ai.Credential{}, "", err
	}
	// Prefer a stored GEMINI_API_KEY secret over OAuth (OAuth tokens can expire
	// or lack client_id).
	if st.apiKey != "" && strings.HasPrefix(st.apiKeySrc, "GEMINI_API_KEY") {
		return ai.Credential{Kind: "api_key", Token: st.apiKey}, st.apiKeySrc, nil
	}
	if st.oauth != nil {
		now := wallNow(env)()
		needsRefresh := !hasAccessToken(st.oauth) || !googleTokenFresh(st.oauth, now)
		if needsRefresh {
			if rerr := antigravityRefresh(ctx, env, st.oauth); rerr != nil {
				if st.apiKey != "" {
					return ai.Credential{Kind: "api_key", Token: st.apiKey}, st.apiKeySrc, nil
				}
				return ai.Credential{}, "", fmt.Errorf("%w\nagy: run `agy auth client CLIENT_ID [SECRET]` + `agy auth refresh`, or store a Gemini API key: secrets set GEMINI_API_KEY (%s)", rerr, knownSecretGet("GEMINI_API_KEY"))
			}
			_ = antigravitySave(ctx, env, st.oauth)
		}
		tok := firstString(st.oauth, "access_token", "accessToken")
		return ai.Credential{
			Kind:         "oauth",
			Token:        tok,
			QuotaProject: st.quotaProject,
			Secrets: []string{
				tok,
				firstString(st.oauth, "refresh_token", "refreshToken"),
				firstString(st.oauth, "client_secret", "clientSecret"),
			},
		}, st.oauthSrc, nil
	}
	if st.apiKey != "" {
		return ai.Credential{Kind: "api_key", Token: st.apiKey}, st.apiKeySrc, nil
	}
	return ai.Credential{}, "", fmt.Errorf("no credentials: secrets set GEMINI_API_KEY (%s)", knownSecretGet("GEMINI_API_KEY"))
}

// antigravityRefresh exchanges oauth's refresh_token for a new access_token via
// Google's OAuth 2.0 token endpoint using godeep's HTTP/TLS stack.
func antigravityRefresh(ctx context.Context, env Env, oauth map[string]any) error {
	cl, cleanup, err := aiHTTPClient(ctx, env)
	if err != nil {
		return err
	}
	defer cleanup()
	if err := ai.RefreshGoogleOAuthAt(ctx, cl, "", oauth, wallNow(env)()); err != nil {
		return err
	}
	normalizeGoogleOAuth(oauth)
	return nil
}

// antigravitySave persists oauth to every mounted godeep.db and updates the
// host's ~/.gemini/oauth_creds.json when present.
func antigravitySave(ctx context.Context, env Env, oauth map[string]any) error {
	normalizeGoogleOAuth(oauth)
	if err := aiSaveKey(ctx, env, settings.Antigravity, antigravityOAuthKey, oauth); err != nil {
		return err
	}
	return writeAntigravityHostOAuth(oauth)
}

func antigravityAuth(ctx context.Context, env Env, args []string) error {
	if len(args) == 0 {
		return antigravityAuthStatus(ctx, env)
	}
	switch args[0] {
	case "import":
		return antigravityAuthImport(ctx, env, args[1:])
	case "client":
		return antigravityAuthClient(ctx, env, args[1:])
	case "project":
		return antigravityAuthProject(ctx, env, args[1:])
	case "refresh":
		return antigravityAuthRefresh(ctx, env)
	case "login":
		return antigravityAuthLogin(ctx, env, args[1:])
	case "peer":
		return antigravityAuthPeer(ctx, env, args[1:])
	case "fetch":
		return antigravityAuthFetch(ctx, env, args[1:])
	default:
		return errors.New("usage: agy auth [import [PATH] | key [KEY] | login [--client ID] | client ID [SECRET] | project ID | peer [HOST | clear] | fetch [PEER] | refresh | model MODEL | base URL | clear]")
	}
}

func antigravityAuthFetch(ctx context.Context, env Env, args []string) error {
	if len(args) > 1 {
		return errors.New("usage: agy auth fetch [PEER[:5640]]")
	}
	peer := ""
	if len(args) == 1 {
		peer = strings.TrimSpace(args[0])
	} else {
		peer = antigravityResolvePeer(ctx, env, "")
		if peer == "" {
			peer = targetPeer(env)
		}
	}
	if peer == "" {
		return errors.New("agy auth fetch: give PEER[:5640] (or set `agy auth peer HOST`)")
	}
	return fetchSecretsFromPeer(ctx, env, peer, "antigravity")
}

// fetchSecretsFromPeer connects to a trusted GoOutside peer, fetches secrets
// and AI OAuth/config for provider ("" = all), merges them (newer/freshest wins)
// into local godeep.db, and reports only names/expiries (never secret values).
func fetchSecretsFromPeer(ctx context.Context, env Env, peerAddr, provider string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	cl, cleanup, resolved, err := dialGoOutsidePeer(ctx, env, peerAddr)
	if err != nil {
		return err
	}
	defer cleanup()
	bundle, err := cl.FetchSecrets(ctx, gooutside.SecretsRequest{Provider: provider})
	if err != nil {
		return fmt.Errorf("fetch from %s: %w", resolved, err)
	}
	summary, err := applyFetchedSecrets(ctx, env, st, resolved, bundle)
	if err != nil {
		return err
	}
	if len(summary) == 0 {
		fmt.Fprintf(env.out(), "fetch from %s: already up to date (nothing newer)\n", resolved)
		return nil
	}
	fmt.Fprintf(env.out(), "fetched from %s: %s\n", resolved, strings.Join(summary, ", "))
	return nil
}

func applyFetchedSecrets(ctx context.Context, env Env, st *settings.Store, peer string, bundle gooutside.SecretsBundle) ([]string, error) {
	var summary []string
	if len(bundle.Secrets) > 0 {
		in := make(map[string]settings.SecretCopy, len(bundle.Secrets))
		for name, item := range bundle.Secrets {
			src := item.Source
			if src == "" {
				src = "gooutside:" + peer
			} else {
				src = src + " via " + peer
			}
			in[name] = settings.SecretCopy{
				Value:   item.Value,
				Source:  src,
				Updated: item.Updated,
			}
		}
		got, err := st.MergeSecrets(ctx, in, "")
		if err != nil {
			return nil, err
		}
		for _, name := range got {
			summary = append(summary, name)
		}
	}
	if len(bundle.OAuth) > 0 {
		type oauthSpec struct {
			name   string
			ns     string
			expiry func(map[string]any) int64
		}
		specs := []oauthSpec{
			{"antigravity", settings.Antigravity, googleExpiry},
			{"claude", settings.Claude, func(m map[string]any) int64 { return oauthInt(m, "expiresAt") }},
			{"grok", settings.Grok, grokExpiry},
		}
		for _, sp := range specs {
			cand := bundle.OAuth[sp.name]
			if len(cand) == 0 {
				continue
			}
			var cur map[string]any
			ok, err := st.Get(ctx, sp.ns, "oauth", &cur)
			if err != nil {
				return nil, err
			}
			if ok && len(cur) > 0 && sp.expiry(cur) >= sp.expiry(cand) {
				continue
			}
			if err := st.Put(ctx, sp.ns, "oauth", cand); err != nil {
				return nil, err
			}
			if sp.name == "antigravity" {
				_ = writeAntigravityHostOAuth(cand)
			}
			summary = append(summary, sp.name+"/oauth")
		}
	}
	nsByProv := map[string]string{
		"antigravity": settings.Antigravity,
		"claude":      settings.Claude,
		"grok":        settings.Grok,
	}
	for prov, cfg := range bundle.Config {
		ns, ok := nsByProv[prov]
		if !ok {
			continue
		}
		for k, v := range cfg {
			if strings.TrimSpace(v) == "" {
				continue
			}
			var cur string
			if exists, err := st.Get(ctx, ns, k, &cur); err == nil && exists && cur == v {
				continue
			}
			if err := st.Put(ctx, ns, k, v); err != nil {
				return nil, err
			}
			summary = append(summary, prov+"/"+k)
		}
	}
	_ = env
	return summary, nil
}

func antigravityAuthPeer(ctx context.Context, env Env, args []string) error {
	if len(args) == 0 {
		p := antigravityResolvePeer(ctx, env, "")
		if p == "" {
			fmt.Fprintln(env.out(), "agy: no GoOutside peer set (agy auth peer HOST[:5640])")
			return nil
		}
		fmt.Fprintf(env.out(), "agy: GoOutside peer %s\n", p)
		return nil
	}
	if len(args) != 1 {
		return errors.New("usage: agy auth peer [HOST[:5640] | clear]")
	}
	if args[0] == "clear" || args[0] == "off" || args[0] == "none" {
		if err := aiDeleteKey(ctx, env, settings.Antigravity, antigravityPeerKey); err != nil {
			return err
		}
		fmt.Fprintln(env.out(), "agy: cleared GoOutside peer")
		return nil
	}
	peer := strings.TrimSpace(args[0])
	if err := aiSaveKey(ctx, env, settings.Antigravity, antigravityPeerKey, peer); err != nil {
		return err
	}
	fmt.Fprintf(env.out(), "agy: GoOutside peer set to %s (used when --peer is passed or no local API key is set)\n", peer)
	return nil
}

func antigravityResolvePeer(ctx context.Context, env Env, flagPeer string) string {
	if s := strings.TrimSpace(flagPeer); s != "" {
		return s
	}
	if s := lookupShellEnv(ctx, env, "AGY_PEER", "ANTIGRAVITY_PEER"); s != "" {
		return s
	}
	if stores, err := claudeStores(ctx, env); err == nil {
		for _, db := range stores {
			var p string
			if ok, err := db.Get(ctx, settings.Antigravity, antigravityPeerKey, &p); err == nil && ok && strings.TrimSpace(p) != "" {
				return strings.TrimSpace(p)
			}
		}
	}
	return ""
}

// aiPeerTurn forwards an agent prompt to a hosted godeep peer over GoOutside
// StreamAgent, using the host's authenticated `agy` CLI with zero local keys.
func aiPeerTurn(ctx context.Context, env Env, sess *ai.Session, o *aiOpts, peerAddr, text string) error {
	cl, cleanup, resolved, err := dialGoOutsidePeer(ctx, env, peerAddr)
	if err != nil {
		return err
	}
	defer cleanup()
	out := env.out()
	sess.Messages = append(sess.Messages, ai.Message{Role: ai.RoleUser, Text: text})
	sess.SetTitleFromFirstUser()
	defer func() { _ = aiSaveSession(ctx, env, sess) }()

	agentName := string(sess.Provider)
	if sess.Provider == ai.ProviderAntigravity {
		agentName = "agy"
	}
	mode := o.mode
	if mode == "" && o.yes {
		mode = "auto"
	}
	req := gooutside.AgentRequest{
		Agent:    agentName,
		Prompt:   text,
		Model:    o.model,
		Continue: o.resume == "last",
		Mode:     mode,
	}
	if o.resume != "" && o.resume != "last" {
		req.Conversation = o.resume
	}

	var reply strings.Builder
	wrote := false
	err = cl.Agent(ctx, req, func(ev gooutside.AgentEvent) {
		if ev.Kind == "text" && ev.Text != "" {
			_, _ = io.WriteString(out, ev.Text)
			reply.WriteString(ev.Text)
			wrote = true
		}
	})
	if wrote && !strings.HasSuffix(reply.String(), "\n") {
		fmt.Fprintln(out)
	}
	if err != nil {
		sess.Messages = sess.Messages[:len(sess.Messages)-1]
		return fmt.Errorf("%s (via GoOutside %s): %w", agentName, resolved, err)
	}
	sess.Messages = append(sess.Messages, ai.Message{Role: ai.RoleAssistant, Text: strings.TrimSpace(reply.String())})
	sess.UpdatedAt = wallNow(env)()
	return nil
}

func antigravityAuthStatus(ctx context.Context, env Env) error {
	out := env.out()
	model := aiResolveModel(ctx, env, ai.ProviderAntigravity, "")
	peer := antigravityResolvePeer(ctx, env, "")
	peerNote := ""
	if peer != "" {
		peerNote = ", peer " + peer
	}
	st, err := antigravityLoad(ctx, env)
	if err != nil {
		if peer != "" {
			fmt.Fprintf(out, "agy: via GoOutside peer %s (no local API key), model %s\n", peer, model)
			return nil
		}
		return err
	}
	if st.apiKey != "" && st.apiKeySrc == "GEMINI_API_KEY (secrets)" {
		fmt.Fprintf(out, "agy: %s (%d chars)%s, model %s\n", st.apiKeySrc, len(st.apiKey), peerNote, model)
		return nil
	}
	if st.oauth != nil {
		hasRef := firstString(st.oauth, "refresh_token", "refreshToken") != ""
		hasCID := firstString(st.oauth, "client_id", "clientId") != ""
		refreshInfo := "cannot auto-refresh (missing client_id)"
		if hasRef && hasCID {
			refreshInfo = "auto-refresh ready"
		} else if !hasRef {
			refreshInfo = "no refresh_token"
		}
		proj := ""
		if st.quotaProject != "" {
			proj = ", project " + st.quotaProject
		}
		fmt.Fprintf(out, "agy: %s, %s, %s%s%s, model %s\n",
			st.oauthSrc, googleExpiryText(st.oauth, wallNow(env)()), refreshInfo, proj, peerNote, model)
		return nil
	}
	fmt.Fprintf(out, "agy: %s (%d chars)%s, model %s\n", st.apiKeySrc, len(st.apiKey), peerNote, model)
	return nil
}

func antigravityAuthImport(ctx context.Context, env Env, args []string) error {
	if len(args) > 1 {
		return errors.New("usage: agy auth import [VOLUME:PATH]")
	}
	var raw []byte
	var src string
	var err error
	if len(args) == 1 {
		raw, err = readShellFile(ctx, env, args[0])
		src = args[0]
		if err != nil {
			return err
		}
	} else {
		if b, oerr := readAntigravityHostOAuth(); oerr == nil {
			raw, src = b, "~/.gemini/oauth_creds.json"
		} else if b, asrc, aerr := readAntigravityHostADC(); aerr == nil {
			raw, src = b, asrc
		} else if k, ksrc, kerr := readAntigravityHostKey(); kerr == nil && k != "" {
			if err := aiSaveKey(ctx, env, settings.Antigravity, "api_key", k); err != nil {
				return err
			}
			fmt.Fprintf(env.out(), "agy: stored api_key from %s\n", ksrc)
			return nil
		} else {
			return errors.New("agy auth import: give VOLUME:PATH (no ~/.gemini/oauth_creds.json, gcloud ADC, or GEMINI_API_KEY)")
		}
	}

	if oauth, perr := parseGoogleOAuth(raw); perr == nil {
		// Fold in stored client_id/secret if the file omitted them.
		if cur, lerr := antigravityLoad(ctx, env); lerr == nil {
			if firstString(oauth, "client_id", "clientId") == "" && cur.clientID != "" {
				oauth["client_id"] = cur.clientID
			}
			if firstString(oauth, "client_secret", "clientSecret") == "" && cur.clientSecret != "" {
				oauth["client_secret"] = cur.clientSecret
			}
		}
		if proj := firstString(oauth, "quota_project_id", "project_id"); proj != "" {
			_ = aiSaveKey(ctx, env, settings.Antigravity, antigravityProjKey, proj)
		}
		if cid := firstString(oauth, "client_id", "clientId"); cid != "" {
			_ = aiSaveKey(ctx, env, settings.Antigravity, antigravityClientKey, cid)
		}
		if !hasAccessToken(oauth) {
			if rerr := antigravityRefresh(ctx, env, oauth); rerr != nil {
				// Still save the refreshable ADC object so it can refresh once online.
				_ = antigravitySave(ctx, env, oauth)
				fmt.Fprintf(env.out(), "agy: stored refreshable oauth from %s (initial refresh deferred: %v)\n", src, redactAntigravity(rerr.Error(), oauth))
				return nil
			}
		}
		if err := antigravitySave(ctx, env, oauth); err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "agy: stored oauth from %s (%s)\n", src, googleExpiryText(oauth, wallNow(env)()))
		return nil
	}

	// Google Cloud OAuth client secrets file (installed/web without tokens).
	if cid, csec, ok := parseGoogleClientConfig(raw); ok {
		return saveAntigravityClient(ctx, env, cid, csec)
	}

	var doc map[string]any
	if json.Unmarshal(raw, &doc) == nil {
		if k := firstString(doc, "apiKey", "api_key", "geminiApiKey", "gemini_api_key"); k != "" {
			if err := aiSaveKey(ctx, env, settings.Antigravity, "api_key", k); err != nil {
				return err
			}
			fmt.Fprintf(env.out(), "agy: stored api_key (%d chars)\n", len(k))
			return nil
		}
	}
	text := strings.TrimSpace(string(raw))
	if text != "" && !strings.ContainsAny(text, "\r\n ") {
		if err := aiSaveKey(ctx, env, settings.Antigravity, "api_key", text); err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "agy: stored api_key (%d chars)\n", len(text))
		return nil
	}
	return errors.New("agy: unrecognized credential format (expected oauth JSON, gcloud ADC JSON, OAuth client JSON, or API key)")
}

func antigravityAuthClient(ctx context.Context, env Env, args []string) error {
	if len(args) == 0 || len(args) > 2 {
		return errors.New("usage: agy auth client CLIENT_ID [CLIENT_SECRET]")
	}
	cid := strings.TrimSpace(args[0])
	csec := ""
	if len(args) == 2 {
		csec = strings.TrimSpace(args[1])
	}
	if cid == "" {
		return errors.New("agy auth client: empty client_id")
	}
	return saveAntigravityClient(ctx, env, cid, csec)
}

func saveAntigravityClient(ctx context.Context, env Env, cid, csec string) error {
	if err := aiSaveKey(ctx, env, settings.Antigravity, antigravityClientKey, cid); err != nil {
		return err
	}
	if csec != "" {
		if st, err := godeepDB(ctx, env); err == nil {
			if err := st.PutSecret(ctx, "GOOGLE_OAUTH_CLIENT_SECRET", csec, "agy auth client"); err != nil {
				return err
			}
		}
	}
	// Backfill any stored oauth object so refresh works immediately.
	if st, err := antigravityLoad(ctx, env); err == nil && st.oauth != nil {
		st.oauth["client_id"] = cid
		if csec != "" {
			st.oauth["client_secret"] = csec
		}
		_ = antigravitySave(ctx, env, st.oauth)
	}
	fmt.Fprintf(env.out(), "agy: stored OAuth client_id (%s)\n", cid)
	return nil
}

func antigravityAuthProject(ctx context.Context, env Env, args []string) error {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return errors.New("usage: agy auth project GCP_PROJECT_ID")
	}
	proj := strings.TrimSpace(args[0])
	if err := aiSaveKey(ctx, env, settings.Antigravity, antigravityProjKey, proj); err != nil {
		return err
	}
	fmt.Fprintf(env.out(), "agy: quota project set to %s\n", proj)
	return nil
}

func antigravityAuthRefresh(ctx context.Context, env Env) error {
	st, err := antigravityLoad(ctx, env)
	if err != nil {
		return err
	}
	if st.oauth == nil {
		return errors.New("agy auth refresh: no OAuth credentials stored (use agy auth login or agy auth import)")
	}
	if err := antigravityRefresh(ctx, env, st.oauth); err != nil {
		return errors.New(redactAntigravity(err.Error(), st.oauth))
	}
	if err := antigravitySave(ctx, env, st.oauth); err != nil {
		return err
	}
	fmt.Fprintf(env.out(), "agy: refreshed oauth (%s)\n", googleExpiryText(st.oauth, wallNow(env)()))
	return nil
}

// antigravityAuthLogin performs an RFC 8252 OAuth 2.0 + PKCE login against
// Google's documented OAuth endpoints. On a host it listens on 127.0.0.1 and
// writes the token into both host godeep.db and mounted GODEEPDATA. On bare
// metal it prints the auth URL and accepts pasting the redirect URL or code.
func antigravityAuthLogin(ctx context.Context, env Env, args []string) error {
	var clientID, clientSecret, scope string
	scope = googleDefaultScope
	for i := 0; i < len(args); i++ {
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("agy auth login: %s needs a value", args[i])
			}
			i++
			return args[i], nil
		}
		var err error
		switch args[i] {
		case "--client", "--client-id":
			clientID, err = next()
		case "--secret", "--client-secret":
			clientSecret, err = next()
		case "--scope":
			scope, err = next()
		default:
			return errors.New("usage: agy auth login [--client CLIENT_ID] [--secret CLIENT_SECRET] [--scope SCOPE]")
		}
		if err != nil {
			return err
		}
	}
	if st, err := antigravityLoad(ctx, env); err == nil {
		if clientID == "" {
			clientID = st.clientID
		}
		if clientSecret == "" {
			clientSecret = st.clientSecret
		}
	}
	if clientID == "" {
		return errors.New("agy auth login: set a Google Desktop OAuth client_id first (`agy auth client CLIENT_ID [SECRET]` or `agy auth import client_secret.json`), or use an API key (`secrets set GEMINI_API_KEY`)")
	}

	verifier, challenge, err := generatePKCE()
	if err != nil {
		return err
	}
	state, err := randomURLToken(16)
	if err != nil {
		return err
	}

	var code, redirectURI string
	if antigravityCanLoopbackLogin() {
		code, redirectURI, err = antigravityLoopbackLogin(ctx, env.out(), clientID, scope, challenge, state)
		if err != nil {
			return err
		}
	} else {
		redirectURI = "http://127.0.0.1:1/callback"
		authURL := buildGoogleAuthURL(clientID, redirectURI, scope, challenge, state)
		fmt.Fprintf(env.out(), "Open this URL on another device to sign in:\n  %s\n", authURL)
		fmt.Fprintln(env.out(), "After approving, paste the full redirect URL (or just the code parameter):")
		if env.TTY == nil {
			return errors.New("agy auth login: interactive terminal required to paste code (or run `agy auth login` from hosted godeep with GODEEPDATA mounted)")
		}
		fmt.Fprint(env.out(), "code or redirect URL: ")
		line, rerr := env.TTY.ReadLine(ctx)
		if rerr != nil {
			return rerr
		}
		code, err = extractOAuthCode(line, state)
		if err != nil {
			return err
		}
	}

	oauth, err := antigravityExchangeCode(ctx, env, clientID, clientSecret, code, redirectURI, verifier)
	if err != nil {
		return err
	}
	if err := saveAntigravityClient(ctx, env, clientID, clientSecret); err != nil {
		return err
	}
	if err := antigravitySave(ctx, env, oauth); err != nil {
		return err
	}
	fmt.Fprintf(env.out(), "agy: signed in and stored oauth (%s)\n", googleExpiryText(oauth, wallNow(env)()))
	return nil
}

func antigravityExchangeCode(ctx context.Context, env Env, clientID, clientSecret, code, redirectURI, verifier string) (map[string]any, error) {
	cl, cleanup, err := aiHTTPClient(ctx, env)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("client_id", clientID)
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", verifier)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ai.GoogleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := cl.Do(req)
	if err != nil {
		return nil, errors.New(ai.Redact(err.Error(), clientSecret, code, verifier))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, errors.New(ai.Redact(err.Error(), clientSecret, code, verifier))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("agy: token exchange HTTP %d: %s", resp.StatusCode, ai.Redact(ai.Clip(body, 500), clientSecret, code, verifier))
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		return nil, fmt.Errorf("agy: token exchange: %w", err)
	}
	if firstString(got, "access_token", "accessToken") == "" {
		return nil, fmt.Errorf("agy: token exchange missing access_token: %s", ai.Redact(ai.Clip(body, 500), clientSecret))
	}
	got["client_id"] = clientID
	if clientSecret != "" {
		got["client_secret"] = clientSecret
	}
	now := wallNow(env)()
	if n := firstInt(got, "expires_in", "expiresIn"); n > 0 {
		got["expiry_date"] = now.Add(time.Duration(n) * time.Second).UnixMilli()
	} else {
		got["expiry_date"] = now.Add(time.Hour).UnixMilli()
	}
	normalizeGoogleOAuth(got)
	return got, nil
}

// --- pure helpers (parsing, PKCE, normalization, redaction) ---------------

func buildGoogleAuthURL(clientID, redirectURI, scope, challenge, state string) string {
	q := url.Values{}
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", scope)
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	return googleAuthURL + "?" + q.Encode()
}

func generatePKCE() (verifier, challenge string, err error) {
	verifier, err = randomURLToken(32)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func randomURLToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// extractOAuthCode extracts the authorization code from either a full pasted
// redirect URL (validating state if present) or a raw authorization code.
func extractOAuthCode(input, wantState string) (string, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return "", errors.New("agy auth login: empty response")
	}
	if strings.Contains(s, "://") || strings.Contains(s, "code=") {
		u, err := url.Parse(s)
		if err != nil {
			return "", fmt.Errorf("agy auth login: invalid URL: %w", err)
		}
		q := u.Query()
		if e := q.Get("error"); e != "" {
			return "", fmt.Errorf("agy auth login: authorization error: %s", e)
		}
		if st := q.Get("state"); wantState != "" && st != "" && st != wantState {
			return "", errors.New("agy auth login: OAuth state mismatch")
		}
		code := strings.TrimSpace(q.Get("code"))
		if code == "" {
			return "", errors.New("agy auth login: URL missing code parameter")
		}
		return code, nil
	}
	return s, nil
}

// parseGoogleClientConfig extracts client_id and client_secret from a Google
// Cloud Console OAuth client download JSON ({"installed":...} or {"web":...}).
func parseGoogleClientConfig(raw []byte) (clientID, clientSecret string, ok bool) {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return "", "", false
	}
	if sub, isMap := doc["installed"].(map[string]any); isMap {
		doc = sub
	} else if sub, isMap := doc["web"].(map[string]any); isMap {
		doc = sub
	}
	if firstString(doc, "access_token", "accessToken", "refresh_token", "refreshToken") != "" {
		return "", "", false // this is a token file, not a bare client config
	}
	cid := firstString(doc, "client_id", "clientId")
	if cid == "" {
		return "", "", false
	}
	return cid, firstString(doc, "client_secret", "clientSecret"), true
}

// parseGoogleOAuth parses either an OAuth token JSON (~/.gemini/oauth_creds.json)
// or a Google Application Default Credentials authorized_user JSON
// (~/.config/gcloud/application_default_credentials.json).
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
	hasAccess := firstString(doc, "access_token", "accessToken") != ""
	hasRefresh := firstString(doc, "refresh_token", "refreshToken") != "" && firstString(doc, "client_id", "clientId") != ""
	if !hasAccess && !hasRefresh {
		return nil, errors.New("antigravity: credentials missing access_token (or refresh_token + client_id)")
	}
	normalizeGoogleOAuth(doc)
	return doc, nil
}

func normalizeGoogleOAuth(m map[string]any) {
	if ms := googleExpiry(m); ms > 0 {
		m["expiry_date"] = ms
	}
}

func googleExpiry(m map[string]any) int64 {
	n := firstInt(m, "expiry_date", "expires_at", "expiresAt")
	if n >= 1e9 && n < 1e12 {
		n *= 1000
	}
	return n
}

func googleTokenFresh(m map[string]any, now time.Time) bool {
	if !hasAccessToken(m) {
		return false
	}
	ms := googleExpiry(m)
	if ms <= 0 {
		return true // no expiry recorded; attempt use directly
	}
	return time.UnixMilli(ms).After(now.Add(5 * time.Minute))
}

func googleExpiryText(m map[string]any, now time.Time) string {
	if !hasAccessToken(m) {
		if firstString(m, "refresh_token", "refreshToken") != "" {
			return "refreshable (no access token cached yet)"
		}
		return "no access token"
	}
	ms := googleExpiry(m)
	if ms <= 0 {
		return "no expiry"
	}
	exp := time.UnixMilli(ms)
	if exp.After(now) {
		return "access token valid for " + exp.Sub(now).Round(time.Minute).String()
	}
	return "access token expired " + now.Sub(exp).Round(time.Minute).String() + " ago"
}

func redactAntigravity(s string, oauth map[string]any, extra ...string) string {
	for _, k := range []string{"access_token", "accessToken", "refresh_token", "refreshToken", "client_secret", "clientSecret", "id_token"} {
		if v := oauthString(oauth, k); len(v) > 6 {
			s = strings.ReplaceAll(s, v, "[redacted]")
		}
	}
	for _, v := range extra {
		if len(v) > 6 {
			s = strings.ReplaceAll(s, v, "[redacted]")
		}
	}
	return s
}

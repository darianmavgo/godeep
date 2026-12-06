package sh

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	_ "golang.org/x/crypto/x509roots/fallback"

	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

// claude is the Claude CLI inside godeep. Credentials live in godeep.db
// (namespace claude, key oauth): the same OAuth object Claude Code stores
// in its own credentials file. A prompt is one Messages API call. There is
// no tool loop and no session file.

const (
	claudeClientID    = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	claudeTokenURL    = "https://platform.claude.com/v1/oauth/token"
	claudeMessagesURL = "https://api.anthropic.com/v1/messages"
	claudeOAuthBeta   = "oauth-2025-04-20"
	claudeAPIVersion  = "2023-06-01"
	claudeModel       = "claude-sonnet-5"
	claudeKey         = "oauth"
)

func init() {
	builtins["claude"] = builtin{
		"claude [-m MODEL] [-p] PROMPT: ask Claude. Credentials are the OAuth object in godeep.db (claude auth, claude auth import)",
		claudeCmd,
	}
}

func claudeCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) > 0 && args[0] == "auth" {
		return claudeAuth(ctx, env, args[1:])
	}
	model := claudeModel
	var prompt []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-p", "--print":
		case "-m", "--model":
			if i+1 >= len(args) {
				return errors.New("usage: claude [-m MODEL] PROMPT")
			}
			i++
			model = args[i]
		default:
			prompt = append(prompt, a)
		}
	}
	text := strings.TrimSpace(strings.Join(prompt, " "))
	if text == "" && env.In != nil {
		b, err := io.ReadAll(io.LimitReader(env.In, 1<<20))
		if err != nil {
			return err
		}
		text = strings.TrimSpace(string(b))
	}
	if text == "" {
		return errors.New("usage: claude [-m MODEL] PROMPT")
	}
	return claudePrompt(ctx, env, model, text)
}

func claudeAuth(ctx context.Context, env Env, args []string) error {
	if len(args) == 0 {
		oauth, _, err := claudeLoad(ctx, env)
		if err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "claude: subscription %s, tier %s, %s\n",
			oauthString(oauth, "subscriptionType"), oauthString(oauth, "rateLimitTier"),
			claudeExpiryText(oauth, time.Now()))
		return nil
	}
	if args[0] != "import" {
		return errors.New("usage: claude auth | claude auth import [VOLUME:PATH]")
	}
	var raw []byte
	var err error
	if len(args) == 1 {
		raw, err = readClaudeHostFile()
	} else if len(args) == 2 {
		raw, err = readShellFile(ctx, env, args[1])
	} else {
		return errors.New("usage: claude auth import [VOLUME:PATH]")
	}
	if err != nil {
		return err
	}
	oauth, err := parseClaudeCredentials(raw)
	if err != nil {
		return err
	}
	normalizeOAuth(oauth)
	stores, err := claudeStores(ctx, env)
	if err != nil {
		return err
	}
	if err := claudeSave(ctx, env, oauth); err != nil {
		return err
	}
	var paths []string
	for _, st := range stores {
		paths = append(paths, st.Path())
	}
	fmt.Fprintf(env.out(), "claude: stored oauth in %s (%s, %s, %s)\n",
		strings.Join(paths, ", "),
		oauthString(oauth, "subscriptionType"), oauthString(oauth, "rateLimitTier"),
		claudeExpiryText(oauth, time.Now()))
	return nil
}

func claudePrompt(ctx context.Context, env Env, model, prompt string) error {
	oauth, apiKey, err := claudeLoad(ctx, env)
	if err != nil {
		return err
	}
	var tok string
	bearer := true
	if apiKey != "" {
		tok = apiKey
		bearer = false
	} else {
		if !claudeTokenFresh(oauth, time.Now()) {
			if err := claudeRefresh(ctx, env, oauth); err != nil {
				return err
			}
			// The refresh token works once. Keep the new pair before the prompt.
			if err := claudeSave(ctx, env, oauth); err != nil {
				return err
			}
		}
		tok = oauthString(oauth, "accessToken")
	}
	body, err := json.Marshal(map[string]any{
		"model":      model,
		"max_tokens": 4096,
		"messages":   []map[string]string{{"role": "user", "content": prompt}},
	})
	if err != nil {
		return err
	}
	resp, status, hdr, err := claudeDo(ctx, env, http.MethodPost, claudeMessagesURL, body, tok, bearer)
	if err != nil {
		return err
	}
	text, err := claudeReply(resp, status, hdr)
	if err != nil {
		return errors.New(redactClaude(err.Error(), oauth, tok))
	}
	fmt.Fprintln(env.out(), text)
	return nil
}

// claudeLoad reads the OAuth object from every settings database this
// shell writes, and from Claude Code's own file on a host. The newest
// expiry wins, so a refresh does not reuse a token that was already rotated.
func claudeLoad(ctx context.Context, env Env) (map[string]any, string, error) {
	var best map[string]any
	consider := func(m map[string]any) {
		if oauthString(m, "accessToken") == "" {
			return
		}
		if best == nil || oauthInt(m, "expiresAt") > oauthInt(best, "expiresAt") {
			best = m
		}
	}
	stores, err := claudeStores(ctx, env)
	if err != nil {
		return nil, "", err
	}
	var apiKey string
	for _, st := range stores {
		var m map[string]any
		ok, err := st.Get(ctx, settings.Claude, claudeKey, &m)
		if err != nil {
			return nil, "", err
		}
		if ok {
			consider(m)
		}
		var key string
		if ok, err := st.Get(ctx, settings.Claude, "api_key", &key); err != nil {
			return nil, "", err
		} else if ok && key != "" {
			apiKey = key
		}
	}
	if raw, err := readClaudeHostFile(); err == nil {
		if m, err := parseClaudeCredentials(raw); err == nil {
			consider(m)
		}
	}
	if best == nil {
		if apiKey != "" {
			return nil, apiKey, nil
		}
		return nil, "", errors.New("claude: no credentials in godeep.db (claude auth import)")
	}
	normalizeOAuth(best)
	return best, "", nil
}

func claudeSave(ctx context.Context, env Env, oauth map[string]any) error {
	normalizeOAuth(oauth)
	stores, err := claudeStores(ctx, env)
	if err != nil {
		return err
	}
	if len(stores) == 0 {
		return errors.New("claude: no godeep.db to write")
	}
	for _, st := range stores {
		if err := st.Put(ctx, settings.Claude, claudeKey, oauth); err != nil {
			return fmt.Errorf("claude: %s: %w", st.Path(), err)
		}
	}
	return writeClaudeHostFile(oauth)
}

func claudeStores(ctx context.Context, env Env) ([]*settings.Store, error) {
	if env.FS == nil {
		return claudeHostStores(ctx)
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return nil, err
	}
	out := []*settings.Store{st}
	if mac, err := settingsAt(ctx, env, "MACDATA"); err == nil {
		out = append(out, mac)
	}
	return out, nil
}

func claudeRefresh(ctx context.Context, env Env, oauth map[string]any) error {
	body, err := json.Marshal(map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": oauthString(oauth, "refreshToken"),
		"client_id":     claudeClientID,
	})
	if err != nil {
		return err
	}
	resp, status, _, err := claudeDo(ctx, env, http.MethodPost, claudeTokenURL, body, "", false)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("claude: token refresh: HTTP %d: %s", status, redactClaude(clipClaude(resp), oauth))
	}
	var got map[string]any
	if err := json.Unmarshal(resp, &got); err != nil {
		return fmt.Errorf("claude: token refresh: %w", err)
	}
	if msg := claudeAPIError(got); msg != "" {
		return fmt.Errorf("claude: token refresh: %s", redactClaude(msg, oauth))
	}
	access := firstString(got, "access_token", "accessToken")
	if access == "" {
		return fmt.Errorf("claude: token refresh: no access token: %s", redactClaude(clipClaude(resp), oauth))
	}
	oauth["accessToken"] = access
	if refresh := firstString(got, "refresh_token", "refreshToken"); refresh != "" {
		oauth["refreshToken"] = refresh
	}
	if n := firstInt(got, "expires_in", "expiresIn"); n > 0 {
		oauth["expiresAt"] = time.Now().Add(time.Duration(n) * time.Second).UnixMilli()
	} else if n := firstInt(got, "expires_at", "expiresAt"); n > 0 {
		if n < 1e12 {
			n *= 1000
		}
		oauth["expiresAt"] = n
	} else {
		oauth["expiresAt"] = time.Now().Add(time.Hour).UnixMilli()
	}
	normalizeOAuth(oauth)
	return nil
}

func claudeReply(body []byte, status int, hdr http.Header) (string, error) {
	var resp struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("claude: HTTP %d: %s", status, clipClaude(body))
	}
	if status < 200 || status >= 300 {
		msg := claudeErrMessage(resp.Error)
		if msg == "" {
			msg = clipClaude(body)
		}
		if status == 429 {
			if hdr.Get("anthropic-ratelimit-unified-7d-status") == "rejected" {
				msg += " (weekly limit reached)"
			}
			if ra := hdr.Get("retry-after"); ra != "" {
				msg += "; retry after " + ra + "s"
			}
		}
		return "", fmt.Errorf("claude: HTTP %d: %s", status, msg)
	}
	var b strings.Builder
	for _, c := range resp.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	text := strings.TrimSpace(b.String())
	if text == "" {
		return "", fmt.Errorf("claude: empty reply: %s", clipClaude(body))
	}
	return text, nil
}

func claudeDo(ctx context.Context, env Env, method, url string, body []byte, tok string, bearer bool) ([]byte, int, http.Header, error) {
	n, err := network(ctx, env)
	if err != nil {
		return nil, 0, nil, err
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return n.Dial(ctx, "tcp", addr)
		},
		TLSClientConfig: &tls.Config{Time: wallNow(env)},
	}
	defer tr.CloseIdleConnections()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return nil, 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "godeep-claude")
	if bearer || tok == "" {
		req.Header.Set("anthropic-beta", claudeOAuthBeta)
	}
	if bearer {
		req.Header.Set("anthropic-version", claudeAPIVersion)
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return b, resp.StatusCode, resp.Header, err
}

func claudeErrMessage(raw json.RawMessage) string {
	var obj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Message != "" {
		return obj.Message
	}
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	return s
}

func parseClaudeCredentials(raw []byte) (map[string]any, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("claude: credentials: %w", err)
	}
	o, _ := doc["claudeAiOauth"].(map[string]any)
	if o == nil {
		if _, ok := doc["accessToken"].(string); ok {
			o = doc
		}
	}
	if oauthString(o, "accessToken") == "" || oauthString(o, "refreshToken") == "" {
		return nil, errors.New("claude: credentials have no access token and refresh token")
	}
	return o, nil
}

func normalizeOAuth(m map[string]any) {
	for _, k := range []string{"expiresAt", "refreshTokenExpiresAt"} {
		if _, ok := m[k]; ok {
			m[k] = oauthInt(m, k)
		}
	}
}

func oauthString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func oauthInt(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	switch n := m[key].(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	default:
		return 0
	}
}

func oauthTime(m map[string]any) time.Time {
	n := oauthInt(m, "expiresAt")
	if n <= 0 {
		return time.Time{}
	}
	if n > 1e12 {
		return time.UnixMilli(n)
	}
	return time.Unix(n, 0)
}

func claudeTokenFresh(m map[string]any, now time.Time) bool {
	exp := oauthTime(m)
	return !exp.IsZero() && exp.After(now.Add(5*time.Minute))
}

func claudeExpiryText(m map[string]any, now time.Time) string {
	exp := oauthTime(m)
	if exp.IsZero() {
		return "no expiry"
	}
	if exp.After(now) {
		return "access token valid for " + exp.Sub(now).Round(time.Minute).String()
	}
	return "access token expired " + now.Sub(exp).Round(time.Minute).String() + " ago"
}

func redactClaude(s string, oauth map[string]any, extra ...string) string {
	for _, k := range []string{"accessToken", "refreshToken"} {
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

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := oauthString(m, k); s != "" {
			return s
		}
	}
	return ""
}

func firstInt(m map[string]any, keys ...string) int64 {
	for _, k := range keys {
		if n := oauthInt(m, k); n != 0 {
			return n
		}
	}
	return 0
}

func claudeAPIError(m map[string]any) string {
	switch e := m["error"].(type) {
	case string:
		if d := oauthString(m, "error_description"); d != "" {
			return e + ": " + d
		}
		return e
	case map[string]any:
		if msg := oauthString(e, "message"); msg != "" {
			return msg
		}
	}
	return ""
}

func clipClaude(b []byte) string {
	s := string(b)
	if len(s) > 500 {
		return s[:500]
	}
	return s
}

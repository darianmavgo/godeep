package godev

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"godeep/pkg/ai"
	"godeep/pkg/settings"
)

const aiStudioAPIKeyURL = "https://aistudio.google.com/apikey"

// agy-setup provisions a working Gemini/Antigravity credential for native
// godeep without manual file editing:
//  1. Checks existing GEMINI_API_KEY (env / secrets.env / godeep.db) or gcloud ADC.
//  2. If --gcloud is passed (or gcloud is installed), can mint a restricted
//     GEMINI_API_KEY via `gcloud services api-keys create` using the official
//     Google Cloud API Keys API.
//  3. Otherwise opens a localhost setup page (127.0.0.1) alongside AI Studio so
//     pasting the key once verifies it live against generativelanguage.googleapis.com
//     and writes it into PRIVATE_DIR/secrets.env, host godeep.db, GODEEPDATA,
//     and apps/sh/secrets/secrets.json.
func init() {
	addArgs("agy-setup", "provision and verify GEMINI_API_KEY (or gcloud ADC) for native agy: checks existing keys/ADC, mints via gcloud when available, or opens a 1-paste localhost wizard -> secrets.env + godeep.db + GODEEPDATA", agySetup)
}

func agySetup(r *Run, args []string) error {
	var force, useGcloud, noBrowser, useTTY bool
	var explicitKey, project string
	for i := 0; i < len(args); i++ {
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("agy-setup: %s needs a value", args[i])
			}
			i++
			return args[i], nil
		}
		var err error
		switch args[i] {
		case "--force", "-f":
			force = true
		case "--gcloud":
			useGcloud = true
		case "--no-browser":
			noBrowser = true
		case "--tty":
			useTTY = true
		case "--key":
			explicitKey, err = next()
		case "--project":
			project, err = next()
		case "-h", "--help":
			fmt.Println("usage: godev agy-setup [--force] [--gcloud [--project ID]] [--key KEY] [--tty] [--no-browser]")
			return nil
		default:
			return fmt.Errorf("agy-setup: unknown flag %q", args[i])
		}
		if err != nil {
			return err
		}
	}

	if r.vars.store == nil {
		return errors.New("agy-setup: this host has no data directory for godeep.db")
	}

	// 1. Explicit --key flag: verify and save immediately.
	if explicitKey != "" {
		return r.saveAndVerifyGeminiKey(explicitKey)
	}

	// 2. Existing GEMINI_API_KEY unless --force.
	if !force {
		if existing, src := r.findExistingGeminiKey(); existing != "" {
			fmt.Printf("agy-setup: found GEMINI_API_KEY in %s; verifying live...\n", src)
			models, err := verifyGeminiAPIKey(r.ctx, existing)
			if err == nil {
				fmt.Printf("agy-setup: verified (%d Gemini models reachable); syncing secrets...\n", len(models))
				return r.saveGeminiKey(existing)
			}
			fmt.Fprintf(os.Stderr, "agy-setup: existing key in %s failed verification (%v); provisioning a new one\n", src, err)
		}

		// 3. Existing gcloud Application Default Credentials (zero manual key creation).
		if adcPath, adcRaw, ok := findGcloudADC(); ok {
			if oauth, err := parsePrivateAntigravityAuth(adcRaw); err == nil {
				fmt.Printf("agy-setup: found gcloud ADC at %s; testing live refresh...\n", adcPath)
				if err := r.importAndVerifyADC(oauth); err == nil {
					return nil
				} else {
					fmt.Fprintf(os.Stderr, "agy-setup: ADC check did not pass (%v)\n", err)
				}
			}
		}
	}

	// 4. Official gcloud CLI automatic API-key minting when requested or available.
	if gcloudBin, err := exec.LookPath("gcloud"); err == nil && (useGcloud || (!useTTY && project != "")) {
		key, err := mintGeminiKeyViaGcloud(r.ctx, gcloudBin, project)
		if err != nil {
			if useGcloud {
				return err
			}
			fmt.Fprintf(os.Stderr, "agy-setup: gcloud mint skipped (%v); falling back to setup wizard\n", err)
		} else {
			return r.saveAndVerifyGeminiKey(key)
		}
	} else if useGcloud {
		return errors.New("agy-setup: --gcloud requested, but `gcloud` is not on PATH (install google-cloud-cli or omit --gcloud)")
	}

	// 5. Terminal prompt mode (--tty) or localhost 1-paste setup wizard.
	if useTTY {
		fmt.Printf("Create a Gemini API key at: %s\n", aiStudioAPIKeyURL)
		fmt.Print("Paste GEMINI_API_KEY: ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return err
		}
		return r.saveAndVerifyGeminiKey(strings.TrimSpace(line))
	}
	return r.runAgySetupWebWizard(!noBrowser)
}

func (r *Run) findExistingGeminiKey() (string, string) {
	for _, k := range []string{"GEMINI_API_KEY", "GOOGLE_API_KEY", "ANTIGRAVITY_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v, "env " + k
		}
	}
	if priv := strings.TrimSpace(r.V("PRIVATE_DIR")); priv != "" {
		p := filepath.Join(priv, "secrets.env")
		if raw, err := os.ReadFile(p); err == nil {
			m := parseDotenvBytes(raw)
			if v := strings.TrimSpace(m["GEMINI_API_KEY"]); v != "" {
				return v, p
			}
		}
	}
	if v, ok, err := r.vars.store.Secret(r.ctx, "GEMINI_API_KEY"); err == nil && ok && v != "" {
		return v, r.vars.store.Path()
	}
	data, done := r.godeepDataStore()
	defer done()
	if data != nil {
		if v, ok, err := data.Secret(r.ctx, "GEMINI_API_KEY"); err == nil && ok && v != "" {
			return v, data.Path()
		}
	}
	return "", ""
}

func findGcloudADC() (string, []byte, bool) {
	var paths []string
	if p := strings.TrimSpace(os.Getenv("GOOGLE_APPLICATION_CREDENTIALS")); p != "" {
		paths = append(paths, p)
	}
	if cfg := strings.TrimSpace(os.Getenv("CLOUDSDK_CONFIG")); cfg != "" {
		paths = append(paths, filepath.Join(cfg, "application_default_credentials.json"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".config", "gcloud", "application_default_credentials.json"))
	}
	for _, p := range paths {
		if b, err := os.ReadFile(p); err == nil {
			return p, b, true
		}
	}
	return "", nil, false
}

func (r *Run) importAndVerifyADC(oauth map[string]any) error {
	cl := &http.Client{Timeout: 20 * time.Second}
	if err := ai.RefreshGoogleOAuthAt(r.ctx, cl, "", oauth, time.Now()); err != nil {
		return err
	}
	cred := ai.Credential{
		Kind:         "oauth",
		Token:        mapFirstStr(oauth, "access_token", "accessToken"),
		QuotaProject: mapFirstStr(oauth, "quota_project_id", "project_id"),
	}
	models, err := ai.ListGeminiModels(r.ctx, cl, "", cred)
	if err != nil {
		return err
	}
	if err := r.vars.store.Put(r.ctx, settings.Antigravity, "oauth", oauth); err != nil {
		return err
	}
	if cred.QuotaProject != "" {
		_ = r.vars.store.Put(r.ctx, settings.Antigravity, "project", cred.QuotaProject)
	}
	data, done := r.godeepDataStore()
	defer done()
	if data != nil {
		_ = data.Put(r.ctx, settings.Antigravity, "oauth", oauth)
		if cred.QuotaProject != "" {
			_ = data.Put(r.ctx, settings.Antigravity, "project", cred.QuotaProject)
		}
	}
	if _, err := r.secrets(); err != nil {
		return err
	}
	fmt.Printf("agy-setup: verified gcloud ADC (%d Gemini models reachable, project %q) and synced to godeep.db + GODEEPDATA\n", len(models), cred.QuotaProject)
	return nil
}

func verifyGeminiAPIKey(ctx context.Context, key string) ([]string, error) {
	if err := validateGeminiKeyFormat(key); err != nil {
		return nil, err
	}
	vctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cl := &http.Client{Timeout: 20 * time.Second}
	return ai.ListGeminiModels(vctx, cl, "", ai.Credential{Kind: "api_key", Token: key})
}

func (r *Run) saveAndVerifyGeminiKey(key string) error {
	key = strings.TrimSpace(key)
	models, err := verifyGeminiAPIKey(r.ctx, key)
	if err != nil {
		return fmt.Errorf("agy-setup: key verification failed: %w", err)
	}
	if err := r.saveGeminiKey(key); err != nil {
		return err
	}
	fmt.Printf("agy-setup: GEMINI_API_KEY verified (%d models reachable) and synced to secrets.env, godeep.db, GODEEPDATA, and apps/sh/secrets/secrets.json\n", len(models))
	fmt.Println("Next: run `go run ./cmd/godeep godev hwloop boot agy TestAgy 180` (or `make native`) to verify natively on the Mac.")
	return nil
}

func (r *Run) saveGeminiKey(key string) error {
	if priv := strings.TrimSpace(r.V("PRIVATE_DIR")); priv != "" {
		if fi, err := os.Stat(priv); err == nil && fi.IsDir() {
			envFile := filepath.Join(priv, "secrets.env")
			if err := upsertDotenvKey(envFile, "GEMINI_API_KEY", key); err != nil {
				return fmt.Errorf("agy-setup: write %s: %w", envFile, err)
			}
		}
	}
	if err := r.vars.store.PutSecret(r.ctx, "GEMINI_API_KEY", key, "godev agy-setup"); err != nil {
		return err
	}
	_, err := r.secrets()
	return err
}

// mintGeminiKeyViaGcloud uses the official Google Cloud CLI to enable the
// Generative Language API on the user's active GCP project and create a
// restricted API key for godeep.
func mintGeminiKeyViaGcloud(ctx context.Context, gcloudBin, project string) (string, error) {
	if project == "" {
		out, err := exec.CommandContext(ctx, gcloudBin, "config", "get-value", "project").Output()
		if err != nil {
			return "", fmt.Errorf("gcloud project: %w", err)
		}
		project = strings.TrimSpace(string(out))
		if project == "" || project == "(unset)" {
			return "", errors.New("no active gcloud project (pass --project PROJECT_ID or run `gcloud config set project ID`)")
		}
	}
	fmt.Printf("agy-setup: enabling generativelanguage.googleapis.com on project %s...\n", project)
	if out, err := exec.CommandContext(ctx, gcloudBin, "services", "enable", "generativelanguage.googleapis.com", "--project", project).CombinedOutput(); err != nil {
		return "", fmt.Errorf("gcloud services enable: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	fmt.Printf("agy-setup: creating restricted API key 'godeep-agy' on project %s...\n", project)
	raw, err := exec.CommandContext(ctx, gcloudBin,
		"services", "api-keys", "create",
		"--display-name=godeep-agy",
		"--api-target=service=generativelanguage.googleapis.com",
		"--project", project,
		"--format=json",
	).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("gcloud services api-keys create: %s (%w)", strings.TrimSpace(string(raw)), err)
	}
	keyStr, keyName, err := parseGcloudAPIKeyJSON(raw)
	if err != nil {
		return "", err
	}
	if keyStr == "" && keyName != "" {
		out, err := exec.CommandContext(ctx, gcloudBin,
			"services", "api-keys", "get-key-string", keyName, "--format=value(keyString)",
		).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("gcloud get-key-string: %s (%w)", strings.TrimSpace(string(out)), err)
		}
		keyStr = strings.TrimSpace(string(out))
	}
	if keyStr == "" {
		return "", errors.New("gcloud returned no keyString")
	}
	return keyStr, nil
}

func (r *Run) runAgySetupWebWizard(openBrowser bool) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	tokBytes := make([]byte, 16)
	if _, err := rand.Read(tokBytes); err != nil {
		return err
	}
	csrf := base64.RawURLEncoding.EncodeToString(tokBytes)

	wizardURL := "http://" + ln.Addr().String() + "/"
	done := make(chan error, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		switch req.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, agySetupHTML, html.EscapeString(aiStudioAPIKeyURL), html.EscapeString(csrf), "")
		case http.MethodPost:
			if err := req.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if req.FormValue("csrf") != csrf {
				http.Error(w, "invalid token", http.StatusForbidden)
				return
			}
			key := strings.TrimSpace(req.FormValue("key"))
			models, verr := verifyGeminiAPIKey(req.Context(), key)
			if verr != nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusBadRequest)
				errHTML := `<p class="err">` + html.EscapeString(verr.Error()) + `</p>`
				fmt.Fprintf(w, agySetupHTML, html.EscapeString(aiStudioAPIKeyURL), html.EscapeString(csrf), errHTML)
				return
			}
			if serr := r.saveGeminiKey(key); serr != nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusInternalServerError)
				errHTML := `<p class="err">` + html.EscapeString(serr.Error()) + `</p>`
				fmt.Fprintf(w, agySetupHTML, html.EscapeString(aiStudioAPIKeyURL), html.EscapeString(csrf), errHTML)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html><body style="background:#1a1b26;color:#c0caf5;font-family:monospace;padding:3rem"><h2>GoDeep agy ready</h2><p>Verified %d Gemini models and synced GEMINI_API_KEY to secrets.env, godeep.db, GODEEPDATA, and apps/sh/secrets/secrets.json.</p><p>You can close this tab.</p></body></html>`, len(models))
			select {
			case done <- nil:
			default:
			}
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	fmt.Printf("agy-setup: open %s (wizard: %s; ^C to cancel)\n", aiStudioAPIKeyURL, wizardURL)
	if openBrowser {
		openURL(aiStudioAPIKeyURL)
		openURL(wizardURL)
	}
	serveErr := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(sctx)
		cancel()
	}()

	select {
	case <-r.ctx.Done():
		return r.ctx.Err()
	case err := <-serveErr:
		return err
	case err := <-done:
		if err == nil {
			fmt.Println("agy-setup: GEMINI_API_KEY verified and synced.")
			fmt.Println("Next: run `go run ./cmd/godeep godev hwloop boot agy TestAgy 180` (or `make native`) to verify natively on the Mac.")
		}
		return err
	}
}

func openURL(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "linux":
		cmd = exec.Command("xdg-open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		return
	}
	_ = cmd.Start()
}

// --- pure helpers (tested in agy_setup_test.go) ---------------------------

func validateGeminiKeyFormat(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("empty GEMINI_API_KEY")
	}
	if strings.ContainsAny(key, " \t\r\n") {
		return errors.New("GEMINI_API_KEY contains whitespace")
	}
	if len(key) < 16 {
		return errors.New("GEMINI_API_KEY looks too short")
	}
	return nil
}

// upsertDotenvKey sets NAME=VALUE in path, preserving existing comments and
// unrelated keys, and writes the file with mode 0600.
func upsertDotenvKey(path, name, value string) error {
	var lines []string
	if raw, err := os.ReadFile(path); err == nil {
		raw = bytes.TrimRight(raw, "\n")
		if len(raw) > 0 {
			lines = strings.Split(string(raw), "\n")
		}
	}
	replaced := false
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		noExport := strings.TrimPrefix(trim, "export ")
		k, _, ok := strings.Cut(noExport, "=")
		if ok && strings.TrimSpace(k) == name {
			lines[i] = name + "=" + value
			replaced = true
		}
	}
	if !replaced {
		lines = append(lines, name+"="+value)
	}
	content := strings.Join(lines, "\n") + "\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o600)
}

// parseGcloudAPIKeyJSON parses the JSON output of `gcloud services api-keys create --format=json`.
func parseGcloudAPIKeyJSON(raw []byte) (keyString, name string, err error) {
	// gcloud sometimes prints a preamble line before JSON on stderr/combined output;
	// find the first '{' to isolate the JSON object.
	idx := bytes.IndexByte(raw, '{')
	if idx < 0 {
		return "", "", errors.New("gcloud output contained no JSON object")
	}
	var doc map[string]any
	if err := json.Unmarshal(raw[idx:], &doc); err != nil {
		return "", "", fmt.Errorf("parse gcloud api-keys JSON: %w", err)
	}
	if resp, ok := doc["response"].(map[string]any); ok {
		keyString = mapFirstStr(resp, "keyString", "key_string")
		name = mapFirstStr(resp, "name")
	}
	if keyString == "" {
		keyString = mapFirstStr(doc, "keyString", "key_string")
	}
	if name == "" {
		name = mapFirstStr(doc, "name")
	}
	if keyString == "" && name == "" {
		return "", "", errors.New("gcloud api-keys JSON missing keyString and name")
	}
	return keyString, name, nil
}

const agySetupHTML = `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<title>GoDeep agy setup</title>
<style>
  body { background:#1a1b26; color:#c0caf5; font-family:ui-monospace,SFMono-Regular,Menlo,monospace; display:flex; justify-content:center; padding:3rem; }
  main { max-width:540px; width:100%%; background:#24283b; border:1px solid #414868; border-radius:10px; padding:1.75rem; }
  h1 { margin-top:0; color:#7aa2f7; font-size:1.3rem; }
  a { color:#7dcfff; }
  input[type=password] { width:100%%; box-sizing:border-box; padding:0.7rem; margin:0.75rem 0 1rem; background:#1a1b26; color:#c0caf5; border:1px solid #565f89; border-radius:6px; font-family:inherit; }
  button { background:#7aa2f7; color:#1a1b26; border:0; padding:0.7rem 1.2rem; border-radius:6px; font-weight:700; cursor:pointer; font-family:inherit; }
  .err { color:#f7768e; background:#2f1d28; padding:0.6rem; border-radius:6px; }
</style>
</head>
<body>
<main>
  <h1>GoDeep — agy setup</h1>
  <p>1. Create or copy a Gemini API key at <a href="%s" target="_blank" rel="noopener">Google AI Studio</a>.</p>
  <p>2. Paste it below. GoDeep will verify it live and sync it to <code>secrets.env</code>, <code>godeep.db</code>, and <code>GODEEPDATA</code>.</p>
  <form method="POST" action="/">
    <input type="hidden" name="csrf" value="%s">
    <input type="password" name="key" placeholder="AIza..." autofocus required>
    <button type="submit">Verify &amp; Save</button>
  </form>
  %s
</main>
</body>
</html>`

var _ io.Reader // keep imports explicit

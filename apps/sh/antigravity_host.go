//go:build !godeep

package sh

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func antigravityOAuthPath() (string, error) {
	if p := strings.TrimSpace(os.Getenv("GEMINI_OAUTH_CREDS")); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gemini", "oauth_creds.json"), nil
}

func readAntigravityHostOAuth() ([]byte, error) {
	p, err := antigravityOAuthPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, errors.New("agy auth import VOLUME:PATH (no ~/.gemini/oauth_creds.json)")
	}
	return b, nil
}

func writeAntigravityHostOAuth(oauth map[string]any) error {
	p, err := antigravityOAuthPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(p); err != nil {
		return nil // only update host file if the user already had one
	}
	b, err := json.MarshalIndent(oauth, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(p, b, 0o600)
}

// readAntigravityHostADC reads Google Application Default Credentials
// (~/.config/gcloud/application_default_credentials.json or
// GOOGLE_APPLICATION_CREDENTIALS) when present on the host.
func readAntigravityHostADC() ([]byte, string, error) {
	if p := strings.TrimSpace(os.Getenv("GOOGLE_APPLICATION_CREDENTIALS")); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			return b, p, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, "", err
	}
	var paths []string
	if cfg := strings.TrimSpace(os.Getenv("CLOUDSDK_CONFIG")); cfg != "" {
		paths = append(paths, filepath.Join(cfg, "application_default_credentials.json"))
	}
	paths = append(paths, filepath.Join(home, ".config", "gcloud", "application_default_credentials.json"))
	if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
		paths = append(paths, filepath.Join(appData, "gcloud", "application_default_credentials.json"))
	}
	for _, p := range paths {
		if b, err := os.ReadFile(p); err == nil {
			return b, p, nil
		}
	}
	return nil, "", errors.New("no gcloud application_default_credentials.json")
}

func readAntigravityHostKey() (string, string, error) {
	for _, k := range []string{"GEMINI_API_KEY", "GOOGLE_API_KEY", "ANTIGRAVITY_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v, "env " + k, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	for _, rel := range []string{
		filepath.Join(".gemini", "antigravity-cli", "settings.json"),
		filepath.Join(".gemini", "settings.json"),
	} {
		p := filepath.Join(home, rel)
		if b, err := os.ReadFile(p); err == nil {
			var doc map[string]any
			if json.Unmarshal(b, &doc) == nil {
				if k := firstString(doc, "apiKey", "api_key", "geminiApiKey", "gemini_api_key"); k != "" {
					return k, p, nil
				}
			}
		}
	}
	return "", "", errors.New("no Gemini/Antigravity API key found in env or ~/.gemini/settings.json")
}

func antigravityCanLoopbackLogin() bool { return true }

// antigravityLoopbackLogin runs an RFC 8252 loopback OAuth callback listener
// synchronously (no background goroutines) with 250ms accept deadlines so
// ctx.Done() cancels cleanly.
func antigravityLoopbackLogin(ctx context.Context, out io.Writer, clientID, scope, challenge, wantState string) (code, redirectURI string, err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", fmt.Errorf("agy auth login: loopback listen: %w", err)
	}
	defer ln.Close()
	tcpLn, ok := ln.(*net.TCPListener)
	if !ok {
		return "", "", errors.New("agy auth login: unexpected listener type")
	}

	redirectURI = "http://" + ln.Addr().String() + "/callback"
	authURL := buildGoogleAuthURL(clientID, redirectURI, scope, challenge, wantState)
	fmt.Fprintf(out, "Open this URL to sign in with Google:\n  %s\nWaiting for callback on %s (^C to cancel)...\n", authURL, redirectURI)
	tryOpenBrowser(authURL)

	for {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		_ = tcpLn.SetDeadline(time.Now().Add(250 * time.Millisecond))
		conn, err := tcpLn.Accept()
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return "", "", err
		}
		code, cerr := handleLoopbackOAuthConn(conn, wantState)
		_ = conn.Close()
		if cerr != nil {
			return "", "", cerr
		}
		if code != "" {
			return code, redirectURI, nil
		}
	}
}

func handleLoopbackOAuthConn(conn net.Conn, wantState string) (string, error) {
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	req, err := http.ReadRequest(bufio.NewReader(conn))
	if err != nil {
		return "", nil // ignore stray probes
	}
	if req.URL.Path != "/callback" {
		_, _ = io.WriteString(conn, "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return "", nil
	}
	code, err := extractOAuthCode(req.URL.String(), wantState)
	if err != nil {
		body := "<html><body><h3>GoDeep agy sign-in failed</h3><p>You can close this tab and check the terminal.</p></body></html>"
		fmt.Fprintf(conn, "HTTP/1.1 400 Bad Request\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
		return "", err
	}
	body := "<html><body><h3>GoDeep agy sign-in complete</h3><p>Credentials saved to godeep.db. You can close this tab.</p></body></html>"
	fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
	return code, nil
}

func tryOpenBrowser(u string) {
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

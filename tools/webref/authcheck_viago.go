package webref

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Via-Go crosscheck: Chromium runs the page, but its MI613e batchexecute is
// paused (CDP Fetch domain), re-sent byte for byte with Chromium's headers
// and cookies through Go's standard net/http (the TLS and HTTP/2 stack Gomium
// uses), and Google's answer is handed back to the page. If Chromium still
// gets an accepted lookup, Go's network fingerprint is not what Google
// rejects; the difference is in what Gomium's JS sends.

// ViaGoResult records the relayed request.
type ViaGoResult struct {
	URL       string `json:"url"`
	Status    int    `json:"status"`
	Proto     string `json:"proto"`
	BodyBytes int    `json:"body_bytes"`
	Verdict   string `json:"verdict"` // from the response body: "rejected", "accepted", "unknown"
	Preview   string `json:"preview,omitempty"`
	Err       string `json:"error,omitempty"`
}

// batchVerdict reads a batchexecute response for the lookup's outcome: a
// rejection carries the /v3/signin/rejected (or deniedsigninrejected) URL.
func batchVerdict(body string) string {
	l := strings.ToLower(body)
	switch {
	case strings.Contains(l, "signin/rejected") || strings.Contains(l, "deniedsigninrejected") || strings.Contains(l, "rejected?"):
		return "rejected"
	case strings.Contains(l, "wrb.fr") && strings.Contains(l, strings.ToLower(GoogleLookupRPC)):
		return "accepted"
	}
	return "unknown"
}

// enableViaGo pauses MI613e requests in the Chromium page.
func (c *chromeAuth) enableViaGo() error {
	_, err := c.sess.cdp.call(c.ctx, "Fetch.enable", map[string]any{
		"patterns": []map[string]any{{"urlPattern": "*batchexecute*rpcids=" + GoogleLookupRPC + "*", "requestStage": "Request"}},
	})
	return err
}

// relayViaGo sends one paused request through Go net/http and fulfills the
// page's request with the response.
func (c *chromeAuth) relayViaGo(params json.RawMessage) {
	var p struct {
		RequestID string `json:"requestId"`
		Request   struct {
			URL      string            `json:"url"`
			Method   string            `json:"method"`
			Headers  map[string]string `json:"headers"`
			PostData string            `json:"postData"`
			Entries  []struct {
				Bytes string `json:"bytes"`
			} `json:"postDataEntries"`
		} `json:"request"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}
	res := ViaGoResult{URL: p.Request.URL}
	defer func() {
		c.mu.Lock()
		c.viaGo = append(c.viaGo, res)
		c.mu.Unlock()
	}()
	body := p.Request.PostData
	if body == "" {
		var sb strings.Builder
		for _, e := range p.Request.Entries {
			if b, err := base64.StdEncoding.DecodeString(e.Bytes); err == nil {
				sb.Write(b)
			}
		}
		body = sb.String()
	}
	ctx, cancel := context.WithTimeout(c.ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, p.Request.Method, p.Request.URL, bytes.NewReader([]byte(body)))
	if err != nil {
		res.Err = err.Error()
		c.continueRequest(p.RequestID)
		return
	}
	for k, v := range p.Request.Headers {
		// Go's transport negotiates and decodes gzip itself; everything
		// else goes out exactly as Chromium built it.
		if strings.EqualFold(k, "accept-encoding") || strings.EqualFold(k, "content-length") {
			continue
		}
		req.Header.Set(k, v)
	}
	// The paused request has no Cookie header: Chromium adds cookies later
	// in its network stack. Take them from its jar.
	if raw, err := c.sess.cdp.call(c.ctx, "Network.getCookies", map[string]any{"urls": []string{p.Request.URL}}); err == nil {
		var cr struct {
			Cookies []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"cookies"`
		}
		if json.Unmarshal(raw, &cr) == nil && len(cr.Cookies) > 0 {
			parts := make([]string, len(cr.Cookies))
			for i, ck := range cr.Cookies {
				parts[i] = ck.Name + "=" + ck.Value
			}
			req.Header.Set("Cookie", strings.Join(parts, "; "))
		}
	}
	cli := &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true, Proxy: http.ProxyFromEnvironment}}
	resp, err := cli.Do(req)
	if err != nil {
		res.Err = err.Error()
		c.continueRequest(p.RequestID)
		return
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	res.Status, res.Proto, res.BodyBytes = resp.StatusCode, resp.Proto, len(rb)
	res.Verdict = batchVerdict(string(rb))
	res.Preview = truncate(string(rb), 800)
	var hdrs []map[string]string
	for k, vs := range resp.Header {
		lk := strings.ToLower(k)
		if lk == "content-encoding" || lk == "content-length" || lk == "transfer-encoding" {
			continue
		}
		for _, v := range vs {
			hdrs = append(hdrs, map[string]string{"name": k, "value": v})
		}
	}
	if _, err := c.sess.cdp.call(c.ctx, "Fetch.fulfillRequest", map[string]any{
		"requestId": p.RequestID, "responseCode": resp.StatusCode, "responseHeaders": hdrs,
		"body": base64.StdEncoding.EncodeToString(rb),
	}); err != nil {
		res.Err = fmt.Sprintf("fulfill: %v", err)
	}
}

func (c *chromeAuth) continueRequest(id string) {
	_, _ = c.sess.cdp.call(c.ctx, "Fetch.continueRequest", map[string]any{"requestId": id})
}

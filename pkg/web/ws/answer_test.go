package ws

import (
	"net/http"
	"strings"
	"testing"
)

// What Chromium says of answers that aren't one to a handshake, and that each is refused.
func TestAnswers(t *testing.T) {
	const key = "dGhlIHNhbXBsZSBub25jZQ=="
	good := "Upgrade: WebSocket|Connection: keep-alive, Upgrade|Sec-WebSocket-Accept: " + ComputeAcceptKey(key)
	for _, c := range []struct {
		status       int
		header, asks string
		want         string
	}{
		{101, good, "", ""},
		{101, good + "|Sec-WebSocket-Protocol: b", "a b", ""},
		{200, good, "", "Unexpected response code: 200"},
		{101, strings.Replace(good, "Upgrade: WebSocket|", "", 1), "", "'Upgrade' header is missing"},
		{101, "Upgrade: websocket|" + good, "", "'Upgrade' header must not appear more than once in a response"},
		{101, strings.Replace(good, "WebSocket|", "h2c|", 1), "", "'Upgrade' header value is not 'WebSocket': h2c"},
		{101, "Upgrade: websocket|Connection: Upgrade", "", "'Sec-WebSocket-Accept' header is missing"},
		{101, good + "x", "", "Incorrect 'Sec-WebSocket-Accept' header value"},
		{101, strings.Replace(good, "Connection: keep-alive, Upgrade|", "", 1), "", "'Connection' header is missing"},
		{101, strings.Replace(good, "keep-alive, Upgrade", "keep-alive", 1), "", "'Connection' header value must contain 'Upgrade'"},
		{101, good, "a", "Sent non-empty 'Sec-WebSocket-Protocol' header but no response was received"},
		{101, good + "|Sec-WebSocket-Protocol: a", "", "Response must not include 'Sec-WebSocket-Protocol' header if not present in request: a"},
		{101, good + "|Sec-WebSocket-Protocol: c", "a b", "'Sec-WebSocket-Protocol' header value 'c' in response does not match any of sent values"},
		{101, good + "|Sec-WebSocket-Protocol: a|Sec-WebSocket-Protocol: b", "a b", "'Sec-WebSocket-Protocol' header must not appear more than once in a response"},
		{101, good + "|Sec-WebSocket-Extensions: x-new; q=1", "", "Found an unsupported extension 'x-new' in 'Sec-WebSocket-Extensions' header"},
	} {
		resp := &http.Response{StatusCode: c.status, Header: http.Header{}}
		for _, l := range strings.Split(c.header, "|") {
			name, value, _ := strings.Cut(l, ": ")
			resp.Header.Add(name, value)
		}
		_, err := checkAnswer(resp, key, strings.Fields(c.asks))
		got := ""
		if err != nil {
			got = strings.TrimPrefix(err.Error(), "Error during WebSocket handshake: ")
			if !IsHandshakeError(err) {
				t.Errorf("%s: %T", got, err)
			}
		}
		if got != c.want {
			t.Errorf("%d %s for %q: %q, want %q", c.status, c.header, c.asks, got, c.want)
		}
	}
}

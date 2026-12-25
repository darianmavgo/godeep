package devtools

import (
	"net"
	"strconv"
	"time"

	"godeep/pkg/web/fetch"
)

// timing puts the connection and the times of a request into a Network.Response, as
// BuildObjectForTiming does (inspector_network_agent.cc): in milliseconds from the
// start, -1 for what there wasn't.
func timing(t *fetch.Timing, response map[string]any) {
	if t == nil {
		return
	}
	since := func(at time.Time) float64 {
		if at.IsZero() {
			return -1
		}
		return float64(at.Sub(t.Start).Microseconds()) / 1000
	}
	response["timing"] = map[string]any{
		"requestTime": Timestamp(t.Start), "proxyStart": -1, "proxyEnd": -1,
		"dnsStart": since(t.DNS), "dnsEnd": since(t.DNSEnd), "connectStart": since(t.Dial), "connectEnd": since(t.Dialed),
		"sslStart": since(t.TLS), "sslEnd": since(t.TLSEnd),
		"workerStart": -1, "workerReady": -1, "workerFetchStart": -1, "workerRespondWithSettled": -1,
		"sendStart": since(t.Send), "sendEnd": since(t.Sent), "pushStart": 0, "pushEnd": 0,
		"receiveHeadersStart": since(t.Head), "receiveHeadersEnd": since(t.HeadEnd),
	}
	response["connectionReused"], response["connectionId"] = t.Reused, t.Connection
	if host, port, err := net.SplitHostPort(t.Remote); err == nil {
		if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
			host = "[" + host + "]"
		}
		response["remoteIPAddress"] = host
		response["remotePort"], _ = strconv.Atoi(port)
	}
}

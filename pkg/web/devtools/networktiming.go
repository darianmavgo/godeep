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
		if ms := float64(at.Sub(t.Start).Microseconds()) / 1000; ms != -1 { // which says that it isn't known
			return ms
		}
		return -1.001
	}
	if !t.Start.IsZero() {
		response["timing"] = map[string]any{
			"requestTime": Timestamp(t.Start), "proxyStart": -1, "proxyEnd": -1,
			"dnsStart": since(t.DNS), "dnsEnd": since(t.DNSEnd), "connectStart": since(t.Dial), "connectEnd": since(t.Dialed),
			"sslStart": since(t.TLS), "sslEnd": since(t.TLSEnd),
			"workerStart": since(t.Worker.Start), "workerReady": since(t.Worker.Ready), "workerFetchStart": since(t.Worker.Asked), "workerRespondWithSettled": since(t.Worker.Settled),
			"sendStart": since(t.Send), "sendEnd": since(t.Sent), "pushStart": 0, "pushEnd": 0,
			"receiveHeadersStart": since(t.Head), "receiveHeadersEnd": since(t.HeadEnd),
		}
		response["connectionReused"], response["connectionId"] = t.Reused, t.Connection
	}
	if host, port, err := net.SplitHostPort(t.Remote); err == nil {
		if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
			host = "[" + host + "]"
		}
		response["remoteIPAddress"] = host
		response["remotePort"], _ = strconv.Atoi(port)
	}
}

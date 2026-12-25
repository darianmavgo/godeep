package gomiumgio

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"syscall"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// The page shown instead of one that could not be loaded, as Chromium's
// components/error_page/common/localized_error.cc and, for certificates,
// components/security_interstitials.

// tries are what an error page advises to do.
type tries int

const (
	tryConnection tries = 1 << iota
	tryDNS
	tryFirewall
	tryProxy
	tryCookies
	tryAdmin
	tryCipher
	tryAntivirus
	tryOffline
)

type netError struct {
	heading, summary string // HOST and URL stand for those of the page
	try              tries
	reload           bool
}

const (
	notReached  = "This site can’t be reached"
	notWorking  = "This page isn’t working"
	notSecure   = "This site can’t provide a secure connection"
	noFile      = "Your file couldn’t be accessed"
	isBlocked   = "HOST is blocked"
	unavailable = "The webpage at URL might be temporarily down or it may have moved permanently to a new web address."
	cannotDo    = "HOST is currently unable to handle this request."
	invalid     = "HOST sent an invalid response."
	noCipher    = "HOST uses an unsupported protocol."
	tryNetwork  = tryConnection | tryFirewall | tryProxy
)

// netErrors has Gomium's part of net_error_options and http_error_options. A
// Mac or a PC is asked to run its network diagnostics too, which Gomium leaves out.
var netErrors = map[string]netError{
	"ERR_TIMED_OUT":             {notReached, "HOST took too long to respond.", tryNetwork, true},
	"ERR_CONNECTION_TIMED_OUT":  {notReached, "HOST took too long to respond.", tryNetwork, true},
	"ERR_CONNECTION_CLOSED":     {notReached, "HOST unexpectedly closed the connection.", tryNetwork, true},
	"ERR_CONNECTION_RESET":      {notReached, "The connection was reset.", tryNetwork, true},
	"ERR_CONNECTION_REFUSED":    {notReached, "HOST refused to connect.", tryNetwork, true},
	"ERR_NAME_NOT_RESOLVED":     {notReached, "HOST’s server IP address could not be found.", tryNetwork | tryDNS, true},
	"ERR_ADDRESS_UNREACHABLE":   {notReached, "URL is unreachable.", 0, true},
	"ERR_NETWORK_ACCESS_DENIED": {"Your Internet access is blocked", "Firewall or antivirus software may have blocked the connection.", tryConnection | tryFirewall | tryAntivirus, false},
	"ERR_INTERNET_DISCONNECTED": {"No internet", "No internet", tryOffline, false},
	"ERR_FILE_NOT_FOUND":        {noFile, "It may have been moved, edited, or deleted.", 0, false},
	"ERR_ACCESS_DENIED":         {"Access to the file was denied", "The file at URL is not readable. It may have been removed, moved, or file permissions may be preventing access.", 0, true},
	"ERR_TOO_MANY_REDIRECTS":    {notWorking, "HOST redirected you too many times.", tryCookies, true},
	"ERR_EMPTY_RESPONSE":        {notWorking, "HOST didn’t send any data.", 0, true},
	"ERR_INVALID_HTTP_RESPONSE": {notWorking, invalid, 0, true},
	"ERR_SSL_PROTOCOL_ERROR":    {notSecure, invalid, 0, true},

	"ERR_CONTENT_LENGTH_MISMATCH":                {notWorking, "HOST unexpectedly closed the connection.", 0, true},
	"ERR_SSL_VERSION_OR_CIPHER_MISMATCH":         {notSecure, noCipher, tryCipher, false},
	"ERR_BAD_SSL_CLIENT_AUTH_CERT":               {"Access to HOST was denied", "HOST didn’t accept your login certificate, or one may not have been provided.", tryAdmin, false},
	"ERR_BLOCKED_BY_RESPONSE":                    {isBlocked, "HOST refused to connect.", 0, false},
	"ERR_BLOCKED_BY_LOCAL_NETWORK_ACCESS_CHECKS": {isBlocked, "The connection is blocked because it was initiated by a public page to connect to devices or servers on your local network.", 0, false},

	"HTTP ERROR 403": {"Access to HOST was denied", "You don't have authorization to view this page.", 0, true},
	"HTTP ERROR 404": {"This HOST page can’t be found", "No webpage was found for the web address: URL", 0, true},
	"HTTP ERROR 410": {"This HOST page can’t be found", "It may have been moved or deleted.", 0, false},
	"HTTP ERROR 500": {notWorking, cannotDo, 0, true},
	"HTTP ERROR 501": {notWorking, cannotDo, 0, false},
	"HTTP ERROR 502": {notWorking, cannotDo, 0, true},
	"HTTP ERROR 503": {notWorking, cannotDo, 0, true},
	"HTTP ERROR 504": {notWorking, "HOST took too long to respond.", 0, true},
}

// Errors of the addresses that Gomium has nothing for.
var (
	errScheme = errors.New("net::ERR_UNKNOWN_URL_SCHEME")
	errNoPage = errors.New("net::ERR_INVALID_URL")
)

// Windows' own numbers: its texts are in the user's language.
var winsock = map[syscall.Errno]string{
	10013: "ERR_NETWORK_ACCESS_DENIED",
	10050: "ERR_INTERNET_DISCONNECTED",
	10051: "ERR_ADDRESS_UNREACHABLE",
	10053: "ERR_CONNECTION_ABORTED",
	10054: "ERR_CONNECTION_RESET",
	10060: "ERR_CONNECTION_TIMED_OUT",
	10061: "ERR_CONNECTION_REFUSED",
	10065: "ERR_ADDRESS_UNREACHABLE",
}

// saysOf are what the other systems and Go's libraries say, the narrower first.
var saysOf = []struct{ says, code string }{
	{"connection refused", "ERR_CONNECTION_REFUSED"},
	{"connection reset", "ERR_CONNECTION_RESET"},
	{"connection aborted", "ERR_CONNECTION_ABORTED"},
	{"network is down", "ERR_INTERNET_DISCONNECTED"},
	{"network is unreachable", "ERR_ADDRESS_UNREACHABLE"},
	{"no route to host", "ERR_ADDRESS_UNREACHABLE"},
	{"host is down", "ERR_ADDRESS_UNREACHABLE"},
	{"no such host", "ERR_NAME_NOT_RESOLVED"},
	{"tls: protocol version not supported", "ERR_SSL_VERSION_OR_CIPHER_MISMATCH"},
	{"tls: handshake failure", "ERR_SSL_VERSION_OR_CIPHER_MISMATCH"},
	{"unsupported protocol version", "ERR_SSL_VERSION_OR_CIPHER_MISMATCH"},
	{"tls: certificate required", "ERR_BAD_SSL_CLIENT_AUTH_CERT"},
	{"tls: bad certificate", "ERR_BAD_SSL_CLIENT_AUTH_CERT"},
	{"server gave HTTP response to HTTPS client", "ERR_SSL_PROTOCOL_ERROR"},
	{"tls: ", "ERR_SSL_PROTOCOL_ERROR"},
	{"malformed HTTP", "ERR_INVALID_HTTP_RESPONSE"},
	{"empty HTTP response", "ERR_EMPTY_RESPONSE"},
	{"server closed idle connection", "ERR_CONNECTION_CLOSED"},
	{"i/o timeout", "ERR_CONNECTION_TIMED_OUT"},
}

// netErrorCode is Chromium's name of err, without net::.
func netErrorCode(err error) string {
	var (
		status  *fetch.StatusError
		dns     *net.DNSError
		errno   syscall.Errno
		timeout interface{ Timeout() bool }
		blocked *fetch.BlockedError
	)
	switch {
	case errors.As(err, &status):
		return fmt.Sprintf("HTTP ERROR %d", status.Status)
	case errors.As(err, &blocked):
		return "ERR_BLOCKED_BY_RESPONSE" // ErrorToShortString: the page doesn't say why
	case errors.Is(err, fetch.ErrUnsafePort):
		return "ERR_UNSAFE_PORT"
	case errors.Is(err, fetch.ErrRedirects):
		return "ERR_TOO_MANY_REDIRECTS"
	case errors.Is(err, fetch.ErrLocalNetwork):
		return "ERR_BLOCKED_BY_LOCAL_NETWORK_ACCESS_CHECKS"
	case errors.Is(err, errScheme), errors.Is(err, errNoPage):
		return strings.TrimPrefix(err.Error(), "net::")
	case errors.Is(err, fs.ErrNotExist):
		return "ERR_FILE_NOT_FOUND"
	case errors.As(err, &dns):
		return "ERR_NAME_NOT_RESOLVED"
	}
	if code := certErrorCode(err); code != "" {
		return code
	}
	if runtime.GOOS == "windows" && errors.As(err, &errno) && winsock[errno] != "" {
		return winsock[errno]
	}
	for _, s := range saysOf {
		if strings.Contains(err.Error(), s.says) {
			return s.code
		}
	}
	switch {
	case errors.Is(err, fs.ErrPermission):
		return "ERR_ACCESS_DENIED"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "ERR_CONTENT_LENGTH_MISMATCH"
	case errors.Is(err, io.EOF):
		return "ERR_EMPTY_RESPONSE"
	case errors.As(err, &timeout) && timeout.Timeout():
		return "ERR_TIMED_OUT"
	}
	return "ERR_FAILED"
}

// certErrorCode is the name of what is wrong with a server's certificate, or "".
func certErrorCode(err error) string {
	var (
		name    x509.HostnameError
		unknown x509.UnknownAuthorityError
		bad     x509.CertificateInvalidError
		any     *tls.CertificateVerificationError
	)
	switch {
	case errors.As(err, &name):
		return "NET::ERR_CERT_COMMON_NAME_INVALID"
	case errors.As(err, &unknown):
		return "NET::ERR_CERT_AUTHORITY_INVALID"
	case errors.As(err, &bad) && bad.Reason == x509.Expired:
		return "NET::ERR_CERT_DATE_INVALID"
	case errors.As(err, &bad), errors.As(err, &any):
		return "NET::ERR_CERT_INVALID"
	}
	return ""
}

// certErrorWhy is SSLErrorInfo's explanation.
func certErrorWhy(err error, host string, now time.Time) template.HTML {
	const cause = " This may be caused by a misconfiguration or an attacker intercepting your connection."
	site := strong(host)
	says := func(what string) template.HTML {
		return "This server could not prove that it is " + site + "; its security certificate " + template.HTML(what) + cause
	}
	var (
		name x509.HostnameError
		bad  x509.CertificateInvalidError
	)
	switch certErrorCode(err) {
	case "NET::ERR_CERT_COMMON_NAME_INVALID":
		of := ""
		if errors.As(err, &name) && name.Certificate != nil {
			if of = name.Certificate.Subject.CommonName; len(name.Certificate.DNSNames) > 0 {
				of = name.Certificate.DNSNames[0]
			}
		}
		if of == "" {
			return says("does not specify Subject Alternative Names.")
		}
		return says("is from " + string(strong(of)) + ".")
	case "NET::ERR_CERT_AUTHORITY_INVALID":
		if runtime.GOOS == "godeep" {
			return says("is not trusted by Gomium.")
		}
		return says("is not trusted by your computer's operating system.")
	case "NET::ERR_CERT_DATE_INVALID":
		if !errors.As(err, &bad) || bad.Cert == nil {
			break
		}
		if from := bad.Cert.NotBefore; now.Before(from) {
			if days := int(from.Sub(now) / (24 * time.Hour)); days > 1 {
				return says(fmt.Sprintf("is supposedly from %d days in the future.", days))
			}
			return says("is supposedly from tomorrow.")
		}
		when := "in the last day"
		if days := int(now.Sub(bad.Cert.NotAfter) / (24 * time.Hour)); days > 1 {
			when = fmt.Sprintf("%d days ago", days)
		}
		return says("expired "+when+".") + template.HTML(" Your computer's clock is currently set to "+now.Format("Monday, January 2, 2006")+". Does that look right? If not, you should correct your system's clock and then refresh this page.")
	}
	return "You attempted to reach " + site + ", but the server presented an invalid certificate."
}

func strong(s string) template.HTML {
	return "<strong>" + template.HTML(template.HTMLEscapeString(s)) + "</strong>"
}

type errorDetail struct {
	Header string
	Body   template.HTML
}

// offeredTries are the short advice, with links that show the details, and those.
func offeredTries(t tries) (list []template.HTML, details []errorDetail) {
	help := func(s string) template.HTML {
		return template.HTML(`<a class="help" href="#buttons">` + s + `</a>`)
	}
	switch {
	case t == tryAdmin:
		return []template.HTML{"Try contacting the system admin."}, nil
	case t == tryCookies:
		return []template.HTML{`<a href="https://support.google.com/chrome?p=rl_error&amp;hl=en-US">Try deleting your cookies.</a>`}, nil
	}
	if t&tryConnection != 0 {
		list = append(list, "Checking the connection")
		details = append(details, errorDetail{"Check your Internet connection", "Check any cables and reboot any routers, modems, or other network devices you may be using."})
	}
	if t&tryDNS != 0 {
		details = append(details,
			errorDetail{"Check your DNS settings", "Contact your network administrator if you're not sure what this means."},
			errorDetail{"Try disabling network prediction", `Go to the Gomium menu &gt; <span>Settings</span> &gt; <span>Show advanced settings...</span> and deselect "<span>Use a prediction service to load pages more quickly</span>." If this does not resolve the issue, we recommend selecting this option again for improved performance.`})
	}
	if t&tryFirewall != 0 {
		details = append(details, errorDetail{"Allow Gomium to access the network in your firewall or antivirus settings.", "If it is already listed as a program allowed to access the network, try removing it from the list and adding it again."})
	}
	if t&tryProxy != 0 {
		body := template.HTML("Go to the Gomium menu &gt; <span>Settings</span> &gt; <span>System</span> &gt; <span>Open your computer's proxy settings</span> ")
		switch runtime.GOOS {
		case "darwin":
			body = "Go to Applications &gt; System Settings &gt; Network, select the active network, click the Details... button, and deselect any proxies that may have been selected."
		case "windows":
			body += `&gt; Network &amp; internet &gt; Proxy and deselect "Automatically detect settings".`
		default:
			body += `and make sure your configuration is set to "no proxy" or "direct."`
		}
		details = append(details, errorDetail{"If you use a proxy server...", "Check your proxy settings or contact your network administrator to make sure the proxy server is working. If you don't believe you should be using a proxy server: " + body})
	}
	switch {
	case t&tryDNS != 0:
		list = append(list, help("Checking the proxy, firewall, and DNS configuration"))
	case t&tryAntivirus != 0:
		list = append(list, help("Checking firewall and antivirus configurations"))
	case t&tryProxy != 0:
		list = append(list, help("Checking the proxy and the firewall"))
	}
	if t&tryOffline != 0 {
		list = append(list, "Checking the network cables, modem, and router", "Reconnecting to Wi-Fi")
	}
	if t&tryCipher != 0 {
		details = append(details, errorDetail{"Unsupported protocol", "The client and server don't support a common SSL protocol version or cipher suite."})
	}
	return list, details
}

var (
	//go:embed ntp/neterror.html
	netErrorHTML string
	//go:embed ntp/neterror.png
	netErrorPNG []byte
	//go:embed ntp/neterror_1x.png
	netErrorPNG1 []byte
	//go:embed ntp/triangle_red.png
	certErrorPNG []byte
	//go:embed ntp/triangle_red_1x.png
	certErrorPNG1 []byte

	netErrorTemplate = template.Must(template.New("neterror").Parse(netErrorHTML))
)

// errorPageHTML is the page for err, which target gave. strict says that the
// site is only for https, posted that a form was sent.
func errorPageHTML(target string, err error, strict, posted, light bool, now time.Time) string {
	host, title := "", target
	if u, bad := url.Parse(target); bad == nil && (u.Scheme == "http" || u.Scheme == "https") {
		if host = u.Hostname(); strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		title = host
	}
	code := netErrorCode(err)
	d := struct {
		Title, Host, Code, Side string
		Icon                    template.Srcset
		Light, Private, Reload  bool
		Strict                  string
		Why, Heading, Summary   template.HTML
		Try                     []template.HTML
		Details                 []errorDetail
	}{Title: title, Host: host, Code: code, Side: "right", Light: light}
	icon, icon1 := netErrorPNG, netErrorPNG1
	if runtime.GOOS == "windows" { // getButtonsCssClass
		d.Side = "left"
	}
	if certErrorCode(err) != "" {
		icon, icon1 = certErrorPNG, certErrorPNG1
		d.Private, d.Title, d.Why = true, "Privacy error", certErrorWhy(err, host, now)
		if strict {
			d.Strict = "You cannot visit " + host + " right now because the website uses HSTS. Network errors and attacks are usually temporary, so this page will probably work later."
		}
	} else {
		e, ok := netErrors[code]
		if !ok {
			e = netError{heading: notReached, summary: unavailable}
			if strings.HasPrefix(code, "HTTP ERROR ") {
				e = netError{heading: notWorking, summary: "If the problem continues, contact the site owner.", reload: true}
			}
		}
		fill := func(s string, in func(string) template.HTML) template.HTML {
			return template.HTML(strings.NewReplacer("HOST", string(in(host)), "URL", string(in(target))).Replace(s))
		}
		d.Heading = fill(e.heading, func(s string) template.HTML { return template.HTML(template.HTMLEscapeString(s)) })
		d.Summary = fill(e.summary, strong)
		d.Try, d.Details = offeredTries(e.try)
		d.Reload = e.reload && !posted
	}
	data := func(png []byte) string { return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png) }
	d.Icon = template.Srcset(data(icon1) + " 1x, " + data(icon) + " 2x")
	var b bytes.Buffer
	if bad := netErrorTemplate.Execute(&b, d); bad != nil {
		return "<!doctype html><p>" + template.HTMLEscapeString(bad.Error())
	}
	return b.String()
}

// errorPage is the page for err, or nil if there can be none. It has the address
// that failed, but not its origin: the site's own pages can't reach into it.
func (w *Tab) errorPage(ctx, load context.Context, view viewSize, target string, err error, posted bool) *content.Page {
	if err == nil || ctx.Err() != nil || load.Err() != nil {
		return nil
	}
	f := w.webFetcher(ctx)
	opt := w.pageOptions(ctx, load, view, f, nil)
	opt.Opaque, opt.Icons = true, nil
	if opt.History != nil { // takeSteps leads back from the first page too
		h := *opt.History
		h.Before++
		opt.History = &h
	}
	strict := false
	if u, bad := url.Parse(target); bad == nil {
		strict = f.OnlyHTTPS(u.Hostname())
	}
	p, bad := content.LoadHTMLWithOptions(ctx, target, errorPageHTML(target, err, strict, posted, w.pal.light, time.Now()), opt)
	if bad != nil {
		return nil
	}
	e := content.NetworkEntry{Kind: "document", Method: http.MethodGet, URL: target, Error: err.Error()}
	var status *fetch.StatusError
	if errors.As(err, &status) {
		e.Status = status.Status
	}
	if posted {
		e.Method = http.MethodPost
	}
	p.PrependNetwork(e)
	return p
}

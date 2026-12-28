package content

import (
	"encoding/json"
	"fmt"
	"sync/atomic"
)

// Authenticators answer navigator.credentials' requests for passkeys (WebAuthn):
// those that a person adds in the developer tools to try a site's sign-in with.
// It may be asked by a page and its frames at the same time.
type Authenticators interface {
	// Passkey does what kind says: "create", "get", "signal", or "uvpaa", whether
	// one is in this device and verifies its user. The answer's State is empty as
	// long as nobody answers; the page then asks again.
	Passkey(kind string, r PasskeyRequest) PasskeyAnswer
}

// PasskeyRequest is what a page asks for.
type PasskeyRequest struct {
	ID        string // of this request
	RP        string
	Challenge []byte
	User      struct {
		ID                []byte
		Name, DisplayName string
	}
	Algorithms   []int
	Credentials  [][]byte // those excluded, those allowed, or those that a signal is about
	ResidentKey  string   // "required", "preferred" or "discouraged"
	Verification string   // the same
	Attachment   string   // "platform", "cross-platform" or ""
	Attestation  string
	Mediation    string // "optional", "required", "conditional"
	Signal       string // "unknown", "accepted" or "details"
	Extensions   struct {
		CredProps, HMACCreateSecret bool
		PRF                         *PRFInput
		PRFs                        map[string]PRFInput // by credential, in base64url
		LargeBlob                   string              // "required" or "preferred" to have room for one
		ReadBlob                    bool
		WriteBlob                   []byte
		CredBlob                    *[]byte // a small one to keep with a new passkey
		GetCredBlob, MinPinLength   bool
		Protection                  string // credentialProtectionPolicy
		EnforceProtection           bool
	}

	Origin, TopOrigin string // by the page, not its scripts. TopOrigin is there in a frame of another origin
}

type PRFInput struct{ First, Second []byte }

type PasskeyAnswer struct {
	State                 string // "ok", "excluded", "policy" (what is asked for doesn't fit together) or "no"
	ID                    []byte
	ClientData, Auth      []byte
	Attestation           []byte // of create
	PublicKey             []byte // DER
	Algorithm             int
	Transports            []string
	Signature, UserHandle []byte
	Attachment            string
	Extensions            map[string]any `json:",omitempty"`
}

// passkeys holds them for a page and its frames: base is the browser's
// platform authenticator (from Options.Authenticators), while of is an
// optional DevTools virtual authenticator override set via SetAuthenticators.
type passkeys struct {
	base atomic.Pointer[Authenticators]
	of   atomic.Pointer[Authenticators]
}

// SetAuthenticators overrides the authenticators for the page and its frames
// (used by DevTools WebAuthn.enable); passing nil clears the override and
// restores the page's default platform authenticator, if any.
func (p *Page) SetAuthenticators(a Authenticators) {
	if a == nil {
		p.passkeys.of.Store(nil)
		return
	}
	p.passkeys.of.Store(&a)
}

// passkeyHost serves the scripts.
func (p *Page) passkeyHost(a []any) any {
	if len(a) == 2 && a[0] == "warn" {
		var text string
		if json.Unmarshal([]byte(fmt.Sprint(a[1])), &text) == nil {
			p.noteHere(FromJavaScript, "warn", text)
		}
		return "none"
	}
	who := p.passkeys.of.Load()
	if who == nil {
		who = p.passkeys.base.Load()
	}
	if who == nil || !p.secure || p.opaque || len(a) != 2 {
		return "none"
	}
	var r PasskeyRequest
	if err := json.Unmarshal([]byte(fmt.Sprint(a[1])), &r); err != nil {
		return "none"
	}
	r.Origin, r.TopOrigin = p.origin, ""
	if p.foreign() {
		r.TopOrigin = p.ancestors[len(p.ancestors)-1]
	}
	b, err := json.Marshal((*who).Passkey(fmt.Sprint(a[0]), r))
	if err != nil {
		return "none"
	}
	return string(b)
}

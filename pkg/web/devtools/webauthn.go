package devtools

import (
	"crypto"
	"crypto/x509"
	"math"
	"slices"

	"github.com/google/uuid"

	"godeep/pkg/web/content"
)

// WebAuthn: authenticators to try sign-ins with passkeys (Chromium's
// content/browser/devtools/protocol/webauthn_handler.cc). They are the session's:
// in Chromium two sessions of a tab share them.

func init() { Register("WebAuthn", newWebAuthn) }

type webAuthn struct {
	s  *Session
	on *authenticators
}

func newWebAuthn(s *Session) Part {
	w := &webAuthn{s: s}
	of := func(fn func(*Call, *authenticator) (any, error)) func(*Call) (any, error) {
		return func(c *Call) (any, error) {
			var id struct {
				AuthenticatorID string `json:"authenticatorId"`
			}
			if err := c.Bind(&id); err != nil {
				return nil, err
			}
			if w.on == nil {
				return nil, errNoWebAuthn
			}
			w.on.mu.Lock()
			defer w.on.mu.Unlock()
			for _, a := range w.on.list {
				if a.id == id.AuthenticatorID {
					return fn(c, a)
				}
			}
			return nil, &Error{Code: invalidParams, Message: "Could not find a Virtual Authenticator matching the ID"}
		}
	}
	return Part{
		Commands: Commands{
			"enable":                         w.enable,
			"disable":                        func(*Call) (any, error) { w.off(); return nil, nil },
			"addVirtualAuthenticator":        w.add,
			"removeVirtualAuthenticator":     of(w.remove),
			"setResponseOverrideBits":        of(w.override),
			"addCredential":                  of(w.addCredential),
			"getCredential":                  of(w.credential),
			"getCredentials":                 of(w.credentials),
			"removeCredential":               of(w.removeCredential),
			"clearCredentials":               of(w.clear),
			"setUserVerified":                of(w.setVerified),
			"setAutomaticPresenceSimulation": of(w.setPresence),
			"setCredentialProperties":        of(w.setProperties),
		},
		Page: func(p *content.Page) {
			if p != nil && w.on != nil {
				p.SetAuthenticators(w.on)
			}
		},
		Close: w.off,
	}
}

var errNoWebAuthn = &Error{Code: serverError, Message: "The Virtual Authenticator Environment has not been enabled for this session"}

func (w *webAuthn) enable(c *Call) (any, error) {
	if c.Page == nil {
		return nil, &Error{Code: serverError, Message: "The DevTools session is not attached to a frame"}
	}
	if w.on == nil {
		w.on = &authenticators{tell: func(event string, a *authenticator, details any) {
			key := "credential"
			if event == "credentialDeleted" {
				key = "credentialId"
			}
			w.s.Event("WebAuthn."+event, fields{"authenticatorId": a.id, key: details})
		}}
	}
	var in struct{ EnableUI bool }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	w.on.mu.Lock()
	w.on.choice = in.EnableUI
	w.on.mu.Unlock()
	c.Page.SetAuthenticators(w.on)
	return nil, nil
}

func (w *webAuthn) off() {
	if w.on != nil && w.s.page != nil {
		w.s.page.SetAuthenticators(nil)
	}
	w.on = nil
}

func (w *webAuthn) add(c *Call) (any, error) {
	var in struct {
		Options struct {
			Protocol, Ctap2Version, Transport          string
			HasResidentKey, HasUserVerification        bool
			HasLargeBlob, HasCredBlob, HasMinPinLength bool
			HasPrf, HasHmacSecret, HasHmacSecretMc     bool
			HasCmtgKey, IsUserVerified                 bool
			AutomaticPresenceSimulation                *bool
			DefaultBackupEligibility                   bool
			DefaultBackupState                         bool
		} `json:"options"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if w.on == nil {
		return nil, errNoWebAuthn
	}
	o := in.Options
	u2f := o.Protocol == "u2f"
	version := slices.Index([]string{"ctap2_0", "ctap2_1", "ctap2_2"}, o.Ctap2Version)
	if o.Ctap2Version == "" {
		version = 0
	}
	w.on.mu.Lock()
	defer w.on.mu.Unlock()
	switch {
	case !slices.Contains([]string{"usb", "nfc", "ble", "cable", "hybrid", "internal", "smart-card"}, o.Transport):
		return nil, invalid("The transport is not valid")
	case !u2f && o.Protocol != "ctap2":
		return nil, invalid("The protocol is not valid")
	case u2f && !slices.Contains([]string{"usb", "nfc", "ble"}, o.Transport):
		return nil, invalid(`U2F only supports the "usb", "ble" and "nfc" transports`)
	case version < 0:
		return nil, invalid("Invalid CTAP version.")
	case !o.HasResidentKey && (o.HasLargeBlob || o.HasCmtgKey):
		return nil, invalid("Specified options require an authenticator with resident key support")
	case u2f && o.HasCmtgKey:
		return nil, invalid("Specified options require a CTAP 2 authenticator")
	case (u2f || version < 1) && (o.HasLargeBlob || o.HasCredBlob || o.HasMinPinLength):
		return nil, invalid("Specified options require a CTAP 2.1 authenticator")
	case o.Transport == "internal" && slices.ContainsFunc(w.on.list, func(a *authenticator) bool { return a.transport == "internal" }):
		return nil, invalid("Chrome only supports one internal authenticator per environment")
	}
	a := &authenticator{id: uuid.NewString(), u2f: u2f, version: version, transport: o.Transport, present: true, verified: o.IsUserVerified}
	if o.AutomaticPresenceSimulation != nil {
		a.present = *o.AutomaticPresenceSimulation
	}
	if !u2f {
		a.residentKey, a.verification, a.largeBlob = o.HasResidentKey, o.HasUserVerification, o.HasLargeBlob
		a.prf, a.hmacSecret, a.hmacAtOnce = o.HasPrf, o.HasHmacSecret || o.HasHmacSecretMc, o.HasHmacSecretMc
		a.credBlob, a.minPinLength, a.cmtg = o.HasCredBlob, o.HasMinPinLength, o.HasCmtgKey
		a.backupEligible, a.backedUp = o.DefaultBackupEligibility, o.DefaultBackupState
	}
	w.on.list = append(w.on.list, a)
	return fields{"authenticatorId": a.id}, nil
}

func (w *webAuthn) remove(_ *Call, a *authenticator) (any, error) {
	w.on.list = slices.DeleteFunc(w.on.list, func(b *authenticator) bool { return a == b })
	return nil, nil
}

func (w *webAuthn) override(c *Call, a *authenticator) (any, error) {
	var in struct{ IsBogusSignature, IsBadUV, IsBadUP bool }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	a.badSignature, a.badVerified, a.badTap = in.IsBogusSignature, in.IsBadUV, in.IsBadUP
	return nil, nil
}

var errNoCmtg = invalid("CMTG is not supported by this authenticator")

// signerOf is a private key (PKCS #8) of a kind that passkeys have, or nil.
func signerOf(b []byte) crypto.Signer {
	key, _ := x509.ParsePKCS8PrivateKey(b)
	if k, ok := key.(crypto.Signer); ok {
		if alg, _ := coseKey(k.Public()); alg != 0 {
			return k
		}
	}
	return nil
}

func (k *cmtgKeys) activate(i int) error {
	if i < 0 || i >= len(k.keys) {
		return invalid("activeCmtgKeyIndex out of bounds")
	}
	k.active = i
	return nil
}

func validCount(n float64) bool { return n >= -1 && n <= math.MaxUint32 && math.Floor(n) == n }

func (k *passkey) setCount(n float64) {
	if k.count = nil; n >= 0 { // -1 is for one that doesn't count
		k.count = new(uint32(n))
	}
}

func (w *webAuthn) addCredential(c *Call, a *authenticator) (any, error) {
	var in struct {
		Credential struct {
			CredentialID                   []byte
			IsResidentCredential           bool
			RpID                           *string
			PrivateKey, UserHandle         []byte
			SignCount                      float64
			LargeBlob                      []byte
			BackupEligibility, BackupState *bool
			UserName, UserDisplayName      string
			CmtgKeys                       [][]byte
			ActiveCmtgKeyIndex             *int
			GenerateCmtgKeyOnNextOperation *bool
		} `json:"credential"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	d := in.Credential
	var bound *cmtgKeys
	if a.cmtg {
		bound = &cmtgKeys{}
		for _, b := range d.CmtgKeys {
			k := signerOf(b)
			if k == nil {
				return nil, invalid("Invalid CMTG key")
			}
			bound.keys = append(bound.keys, k)
		}
		if d.ActiveCmtgKeyIndex != nil {
			if err := bound.activate(*d.ActiveCmtgKeyIndex); err != nil {
				return nil, err
			}
		}
		bound.next = d.GenerateCmtgKeyOnNextOperation != nil && *d.GenerateCmtgKeyOnNextOperation
	}
	switch {
	case !a.cmtg && (d.CmtgKeys != nil || d.ActiveCmtgKeyIndex != nil || d.GenerateCmtgKeyOnNextOperation != nil):
		return nil, errNoCmtg
	case len(d.UserHandle) > 64:
		return nil, invalid("The User Handle must have a maximum size of 64")
	case d.RpID == nil:
		return nil, invalid("The Relying Party ID is a required parameter")
	case d.LargeBlob != nil && !d.IsResidentCredential:
		return nil, invalid("Specified options require an authenticator with resident key support")
	case !validCount(d.SignCount):
		return nil, invalid("Signature counter must be greater than or equal to -1")
	case d.IsResidentCredential && !a.residentKey:
		return nil, invalid("The Authenticator does not support Resident Credentials.")
	case d.IsResidentCredential && d.UserHandle == nil:
		return nil, invalid("The User Handle is required for Resident Credentials")
	}
	signer := signerOf(d.PrivateKey)
	if signer == nil || a.find(d.CredentialID) != nil {
		return nil, &Error{Code: serverError, Message: "An error occurred trying to create the credential"}
	}
	k := &passkey{id: d.CredentialID, key: signer, rp: *d.RpID, resident: d.IsResidentCredential, backupEligible: a.backupEligible, backedUp: a.backedUp, cmtg: bound}
	k.setCount(d.SignCount)
	if k.resident {
		k.user, k.hasUser, k.name, k.displayName = d.UserHandle, true, d.UserName, d.UserDisplayName
	}
	if d.LargeBlob != nil {
		if !a.largeBlob {
			return nil, &Error{Code: serverError, Message: "An error occurred trying to store the large blob"}
		}
		k.blob = d.LargeBlob
	}
	if d.BackupEligibility != nil {
		k.backupEligible = *d.BackupEligibility
	}
	if d.BackupState != nil {
		k.backedUp = *d.BackupState
	}
	if k.resident {
		a.credentials = slices.DeleteFunc(a.credentials, func(old *passkey) bool {
			return old.resident && old.rp == k.rp && string(old.user) == string(k.user)
		})
	}
	a.credentials = append(a.credentials, k)
	return nil, nil
}

func (w *webAuthn) find(c *Call, a *authenticator) (*passkey, error) {
	var in struct {
		CredentialID []byte `json:"credentialId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if k := a.find(in.CredentialID); k != nil {
		return k, nil
	}
	return nil, invalid("Could not find a credential matching the ID")
}

func (w *webAuthn) credential(c *Call, a *authenticator) (any, error) {
	k, err := w.find(c, a)
	if err != nil {
		return nil, err
	}
	return fields{"credential": k.json()}, nil
}

func (w *webAuthn) credentials(_ *Call, a *authenticator) (any, error) {
	l := []fields{}
	for _, k := range a.credentials {
		l = append(l, k.json())
	}
	return fields{"credentials": l}, nil
}

func (w *webAuthn) removeCredential(c *Call, a *authenticator) (any, error) {
	k, err := w.find(c, a)
	if err != nil {
		return nil, err
	}
	a.remove(k)
	w.on.tell("credentialDeleted", a, k.id)
	return nil, nil
}

func (w *webAuthn) clear(_ *Call, a *authenticator) (any, error) {
	gone := a.credentials
	a.credentials = nil
	for _, k := range gone {
		w.on.tell("credentialDeleted", a, k.id)
	}
	return nil, nil
}

func (w *webAuthn) setVerified(c *Call, a *authenticator) (any, error) {
	var in struct{ IsUserVerified bool }
	err := c.Bind(&in)
	if err == nil {
		a.verified = in.IsUserVerified
	}
	return nil, err
}

func (w *webAuthn) setPresence(c *Call, a *authenticator) (any, error) {
	var in struct{ Enabled bool }
	err := c.Bind(&in)
	if err == nil {
		a.present = in.Enabled
	}
	return nil, err
}

func (w *webAuthn) setProperties(c *Call, a *authenticator) (any, error) {
	k, err := w.find(c, a)
	if err != nil {
		return nil, err
	}
	var in struct {
		BackupEligibility, BackupState *bool
		ActiveCmtgKeyIndex             *int
		GenerateCmtgKeyOnNextOperation *bool
		SignCount                      *float64
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.BackupEligibility != nil {
		k.backupEligible = *in.BackupEligibility
	}
	if in.BackupState != nil {
		k.backedUp = *in.BackupState
	}
	if k.cmtg == nil && (in.ActiveCmtgKeyIndex != nil || in.GenerateCmtgKeyOnNextOperation != nil) {
		return nil, errNoCmtg
	}
	if in.ActiveCmtgKeyIndex != nil {
		if err := k.cmtg.activate(*in.ActiveCmtgKeyIndex); err != nil {
			return nil, err
		}
	}
	if in.GenerateCmtgKeyOnNextOperation != nil {
		k.cmtg.next = *in.GenerateCmtgKeyOnNextOperation
	}
	if in.SignCount != nil {
		if !validCount(*in.SignCount) {
			return nil, invalid("Signature counter must be greater than or equal to -1")
		}
		k.setCount(*in.SignCount)
	}
	return nil, nil
}

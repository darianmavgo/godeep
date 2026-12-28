package devtools

import (
	"bytes"
	"cmp"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math/big"
	mrand "math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/content"
)

// The authenticators of the WebAuthn panel: passkeys in memory, for trying a
// site's sign-in without a security key. They do what those of Chromium do
// (device/fido/virtual_ctap2_device.cc, content/browser/webauth). Pages of a tab
// ask them only while the tools have switched them on. The keys for device
// binding (cmtgKeys) are only kept: Chromium 162 doesn't let pages ask for them yet.

type authenticator struct {
	id                                string
	u2f                               bool
	version                           int // of CTAP 2: 0, 1 or 2
	transport                         string
	residentKey, verification         bool
	largeBlob, prf, hmacSecret        bool
	hmacAtOnce                        bool // hmac-secret-mc: a new passkey's secrets come with it
	credBlob, minPinLength, cmtg      bool // credBlob is for credProtect too
	backupEligible, backedUp          bool // for new credentials
	present, verified                 bool // what its user does
	badSignature, badVerified, badTap bool

	attester    *ecdsa.PrivateKey
	certificate []byte
	credentials []*passkey      // the oldest first
	asked       map[string]bool // the requests that it has let pass
}

type passkey struct {
	id                       []byte
	key                      crypto.Signer
	rp                       string
	resident                 bool
	user                     []byte
	hasUser                  bool
	name, displayName        string
	count                    *uint32
	blob                     []byte
	backupEligible, backedUp bool
	bare                     bool   // of U2F, which hears of no names
	prf, prfVerified         []byte // keys
	small                    []byte // credBlob
	protection               int    // credProtect: 3 for only with its user verified, 2 for that or by its ID
	cmtg                     *cmtgKeys
}

type cmtgKeys struct {
	keys   []crypto.Signer
	active int
	next   bool // the next request makes one
}

// authenticators are those of a tab. The lock is not held while tell is called.
type authenticators struct {
	choice bool // enabled with enableUI, as the panel does; the window doesn't ask, though
	mu     sync.Mutex
	list   []*authenticator
	tell   func(event string, a *authenticator, details any)
}

// Transports as WebAuthn names them.
func (a *authenticator) transports() []string {
	if a.transport == "cable" || a.transport == "hybrid" {
		return []string{"ble", "hybrid"}
	}
	return []string{a.transport}
}

func (a *authenticator) attachment() string {
	if a.transport == "internal" && !a.u2f {
		return "platform"
	}
	return "cross-platform"
}

func (a *authenticator) find(id []byte) *passkey {
	for _, c := range a.credentials {
		if bytes.Equal(c.id, id) {
			return c
		}
	}
	return nil
}

func (a *authenticator) remove(gone *passkey) {
	a.credentials = slices.DeleteFunc(a.credentials, func(c *passkey) bool { return c == gone })
}

const maxPasskeys = 10

// Passkey implements content.Authenticators.
func (l *authenticators) Passkey(kind string, r content.PasskeyRequest) (answer content.PasskeyAnswer) {
	var after []func()
	defer func() {
		for _, fn := range after {
			fn()
		}
	}()
	l.mu.Lock()
	defer l.mu.Unlock()
	tell := func(event string, a *authenticator, details any) {
		after = append(after, func() { l.tell(event, a, details) })
	}
	switch kind {
	case "uvpaa":
		if slices.ContainsFunc(l.list, func(a *authenticator) bool { return a.transport == "internal" && !a.u2f && a.verification }) {
			answer.State = "ok"
		}
		return answer
	case "signal":
		for _, a := range l.list {
			a.signal(r, tell)
		}
		answer.State = "ok"
		return answer
	}
	list := l.list
	if l.choice { // the device itself is only one of the person's choices, the others wait for a touch
		list = slices.Clone(list)
		slices.SortStableFunc(list, func(a, b *authenticator) int {
			return cmp.Compare(strings.Count(a.transport, "internal"), strings.Count(b.transport, "internal"))
		})
	}
	for _, a := range list {
		if kind == "create" && r.Attachment != "" && r.Attachment != a.attachment() || a.asked[r.ID] {
			continue
		}
		var got content.PasskeyAnswer
		if kind == "create" {
			got = a.create(r, tell)
		} else {
			got = a.get(r, tell)
		}
		if got.State == "" {
			if a.asked == nil || len(a.asked) > 1000 {
				a.asked = map[string]bool{}
			}
			a.asked[r.ID] = true
		} else if answer = got; got.State == "ok" {
			return answer
		}
	}
	return answer
}

func (a *authenticator) signal(r content.PasskeyRequest, tell func(string, *authenticator, any)) {
	for _, c := range slices.Clone(a.credentials) {
		known := slices.ContainsFunc(r.Credentials, func(id []byte) bool { return bytes.Equal(id, c.id) })
		mine := c.rp == r.RP && c.hasUser && bytes.Equal(c.user, r.User.ID)
		switch {
		case r.Signal == "unknown" && c.rp == r.RP && known, r.Signal == "accepted" && mine && !known:
			a.remove(c)
			tell("credentialDeleted", a, c.id)
		case r.Signal == "details" && mine:
			c.name, c.displayName = r.User.Name, r.User.DisplayName
			tell("credentialUpdated", a, c.json())
		}
	}
}

// newKey makes the first kind of key in algorithms (COSE) that a has.
func (a *authenticator) newKey(algorithms []int) (key crypto.Signer, err error) {
	for _, alg := range algorithms {
		switch {
		case alg == -7:
			return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		case a.u2f:
		case alg == -8:
			_, k, err := ed25519.GenerateKey(rand.Reader)
			return k, err
		case alg == -35:
			return ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
		case alg == -257:
			return rsa.GenerateKey(rand.Reader, 2048)
		case alg == -48:
			return mldsa.GenerateKey(mldsa.MLDSA44())
		case alg == -49:
			return mldsa.GenerateKey(mldsa.MLDSA65())
		case alg == -50:
			return mldsa.GenerateKey(mldsa.MLDSA87())
		}
	}
	return nil, nil
}

func (a *authenticator) create(r content.PasskeyRequest, tell func(string, *authenticator, any)) (answer content.PasskeyAnswer) {
	protection := protectionOf(r)
	if protection < 0 {
		answer.State = "policy"
		return answer
	}
	if !a.present {
		return answer
	}
	answer.State = "no"
	resident := r.ResidentKey == "required" || r.ResidentKey == "preferred" && a.residentKey
	verify := r.Verification == "required" || resident && a.transport != "internal"
	e := r.Extensions
	switch {
	case e.EnforceProtection && !a.credBlob, resident && !a.residentKey, verify && !a.verification, a.verification && !a.verified, e.LargeBlob == "required" && !(a.largeBlob && resident):
		return answer
	}
	for _, id := range r.Credentials {
		if c := a.find(id); c != nil && c.rp == r.RP && (c.protection < 3 || a.verification) {
			answer.State = "excluded"
			return answer
		}
	}
	key, err := a.newKey(r.Algorithms)
	if key == nil || err != nil {
		return answer
	}
	alg, cose := coseKey(key.Public())
	id := sha256.Sum256(cose)
	c := &passkey{id: id[:], key: key, rp: r.RP, resident: resident, user: r.User.ID, hasUser: true, name: r.User.Name, displayName: r.User.DisplayName,
		count: new(uint32(1)), bare: a.u2f, backupEligible: a.backupEligible, backedUp: a.backedUp}
	var gone []*passkey
	if resident { // it takes the place of the user's older one
		n := 0
		for _, old := range a.credentials {
			if old.resident {
				n++
				if old.rp == c.rp && bytes.Equal(old.user, c.user) {
					gone = append(gone, old)
				}
			}
		}
		if n-len(gone) >= maxPasskeys {
			return answer
		}
	}

	if a.cmtg {
		c.cmtg = &cmtgKeys{}
	}

	var said, last cborMap // in the order of CBOR: by length
	results := map[string]any{}
	if e.CredBlob != nil {
		fits := a.credBlob && len(*e.CredBlob) <= maxCredBlob
		if fits {
			c.small = *e.CredBlob
			said = append(said, "credBlob", true)
		}
		results["credBlob"] = fits
	}
	if a.credBlob && protection > 0 {
		c.protection = protection
		said = append(said, "credProtect", protection)
	}
	if e.HMACCreateSecret || e.PRF != nil || e.PRFs != nil {
		enabled := a.prf || a.hmacSecret
		if enabled {
			c.prf, c.prfVerified = random(32), random(32)
			if !a.prf {
				said = append(said, "hmac-secret", true)
			}
		}
		if e.HMACCreateSecret {
			results["hmacCreateSecret"] = enabled
		}
		if e.PRF != nil || e.PRFs != nil {
			prf := map[string]any{"enabled": enabled}
			if (a.prf || a.hmacAtOnce) && e.PRF != nil && e.PRF.First != nil {
				prf["results"] = c.evaluate(*e.PRF, a.verification)
				if !a.prf {
					last = append(last, "hmac-secret-mc", sealed(*e.PRF))
				}
			}
			results["prf"] = prf
		}
	}
	if e.MinPinLength && a.minPinLength {
		said = append(said, "minPinLength", 4)
	}
	said = append(said, last...)
	if e.CredProps {
		results["credProps"] = map[string]any{"rk": resident}
	}
	if e.LargeBlob != "" {
		results["largeBlob"] = map[string]any{"supported": a.largeBlob && resident}
	}

	answer.ClientData = clientData("webauthn.create", r)
	hash := sha256.Sum256(answer.ClientData)
	aaguid := []byte{1, 2, 3, 4, 5, 6, 7, 8, 1, 2, 3, 4, 5, 6, 7, 8}
	plain := r.Attestation != "direct" && r.Attestation != "indirect"
	if a.u2f || plain && a.transport != "internal" && a.transport != "cable" && a.transport != "hybrid" {
		aaguid = make([]byte, 16)
	}
	made := slices.Concat(aaguid, binary.BigEndian.AppendUint16(nil, uint16(len(c.id))), c.id, cose)
	if answer.Auth = a.data(c, a.verification, made, said); a.u2f { // it says nothing of its counter yet
		clear(answer.Auth[33:37])
	}

	format, statement := "none", cborMap{}
	if !plain {
		if a.attester == nil && a.makeAttester() != nil {
			return answer
		}
		signed := slices.Concat(answer.Auth, hash[:])
		format = "packed"
		if a.u2f {
			format = "fido-u2f"
			point, err := key.Public().(*ecdsa.PublicKey).Bytes()
			if err != nil {
				return answer
			}
			rp := sha256.Sum256([]byte(r.RP))
			signed = slices.Concat([]byte{0}, rp[:], hash[:], c.id, point)
		} else {
			statement = append(statement, "alg", -7)
		}
		sig, err := a.sign(a.attester, signed)
		if err != nil {
			return answer
		}
		statement = append(statement, "sig", sig, "x5c", []any{a.certificate})
	}
	if answer.PublicKey, err = x509.MarshalPKIXPublicKey(key.Public()); err != nil {
		return answer
	}
	answer.Attestation = cbor(nil, cborMap{"fmt", format, "attStmt", statement, "authData", answer.Auth})
	answer.State, answer.ID, answer.Algorithm, answer.Transports, answer.Attachment, answer.Extensions = "ok", c.id, alg, a.transports(), a.attachment(), results
	for _, old := range gone {
		a.remove(old)
		tell("credentialDeleted", a, old.id)
	}
	a.credentials = append(a.credentials, c)
	tell("credentialAdded", a, c.json())
	return answer
}

func (a *authenticator) get(r content.PasskeyRequest, tell func(string, *authenticator, any)) (answer content.PasskeyAnswer) {
	if !a.present {
		return answer
	}
	answer.State = "no"
	e := r.Extensions
	open := len(r.Credentials) == 0 // of this site
	verify := a.verification && (r.Verification != "discouraged" || e.PRF != nil || e.PRFs != nil || open && a.transport != "internal")
	if (r.Verification == "required" || open) && !a.verification || verify && !a.verified {
		return answer
	}
	var c *passkey
	if open {
		for _, k := range a.credentials {
			if k.resident && k.rp == r.RP && (k.protection < 2 || verify) {
				c = k
				break
			}
		}
	}
	for _, id := range r.Credentials {
		if k := a.find(id); k != nil && k.rp == r.RP && (k.protection < 3 || verify) {
			c = k
			break
		}
	}
	if c == nil {
		return answer
	}
	if c.count != nil {
		*c.count++
	}
	var said cborMap
	results := map[string]any{}
	if e.GetCredBlob {
		if results["getCredBlob"] = append([]byte{}, c.small...); a.credBlob {
			said = append(said, "credBlob", results["getCredBlob"])
		}
	}
	in, ok := e.PRFs[base64.RawURLEncoding.EncodeToString(c.id)]
	if !ok && e.PRF != nil {
		in, ok = *e.PRF, true
	}
	if e.PRF != nil || e.PRFs != nil {
		prf := map[string]any{}
		if ok && c.prf != nil && in.First != nil {
			prf["results"] = c.evaluate(in, verify)
			if !a.prf {
				said = append(said, "hmac-secret", sealed(in))
			}
		}
		results["prf"] = prf
	}
	if e.ReadBlob {
		blob := map[string]any{}
		if c.blob != nil {
			blob["blob"] = c.blob
		}
		results["largeBlob"] = blob
	} else if e.WriteBlob != nil {
		fits := a.largeBlob && c.resident && len(e.WriteBlob) <= 2048
		if fits {
			c.blob = e.WriteBlob
		}
		results["largeBlob"] = map[string]any{"written": fits}
	}
	answer.ClientData = clientData("webauthn.get", r)
	answer.Auth = a.data(c, verify, nil, said)
	hash := sha256.Sum256(answer.ClientData)
	sig, err := a.sign(c.key, slices.Concat(answer.Auth, hash[:]))
	if err != nil {
		return answer
	}
	answer.State, answer.ID, answer.Signature, answer.Attachment, answer.Extensions = "ok", c.id, sig, a.attachment(), results
	if c.resident {
		answer.UserHandle = c.user
	}
	tell("credentialAsserted", a, c.json())
	return answer
}

const maxCredBlob = 32

// protectionOf is the level of credProtect that a new passkey gets, 0 for none, or -1
// if what r asks for doesn't fit together (content/browser/webauth/authenticator_common_impl.cc).
func protectionOf(r content.PasskeyRequest) int {
	e := r.Extensions
	switch {
	case e.EnforceProtection && (e.Protection == "" || e.Protection == "userVerificationOptional"),
		e.Protection == "userVerificationOptional" && r.ResidentKey == "discouraged",
		e.Protection == "userVerificationRequired" && r.Verification != "required":
		return -1
	case e.Protection == "userVerificationOptional":
		return 1
	case e.Protection == "userVerificationOptionalWithCredentialIDList":
		return 2
	case e.Protection == "userVerificationRequired", r.ResidentKey == "required" && r.Verification == "preferred":
		return 3
	}
	return 0 // 2 for "preferred", but not in Chromium on Windows
}

// sealed is what hmac-secret says in the authenticator data: the secrets for in under a
// key that only the browser and the authenticator have, so nobody can tell it from this.
func sealed(in content.PRFInput) []byte {
	if in.Second != nil {
		return random(64)
	}
	return random(32)
}

// data is the authenticator data (WebAuthn, 6.1).
func (a *authenticator) data(c *passkey, verified bool, made []byte, extensions cborMap) []byte {
	var flags byte
	for i, on := range []bool{!a.badTap, false, verified && !a.badVerified, c.backupEligible, c.backedUp, false, made != nil, len(extensions) > 0} {
		if on {
			flags |= 1 << i
		}
	}
	rp := sha256.Sum256([]byte(c.rp))
	var count uint32
	if c.count != nil {
		count = *c.count
	}
	b := binary.BigEndian.AppendUint32(append(rp[:], flags), count)
	b = append(b, made...)
	if len(extensions) > 0 {
		b = cbor(b, extensions)
	}
	return b
}

func (a *authenticator) sign(key crypto.Signer, message []byte) ([]byte, error) {
	if a.badSignature {
		return []byte{0}, nil
	}
	hash := crypto.Hash(0)
	switch k := key.(type) {
	case *ecdsa.PrivateKey:
		if hash = crypto.SHA256; k.Curve == elliptic.P384() {
			hash = crypto.SHA384
		}
	case *rsa.PrivateKey:
		hash = crypto.SHA256
	}
	return crypto.SignMessage(key, rand.Reader, message, hash)
}

// makeAttester makes the key and the certificate that a vouches for new keys with.
func (a *authenticator) makeAttester() error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	name := pkix.Name{Country: []string{"US"}, Organization: []string{"Chromium"}, OrganizationalUnit: []string{"Authenticator Attestation"}, CommonName: "Batch Certificate"}
	t := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: name, NotBefore: time.Unix(1500000000, 0), NotAfter: time.Now().AddDate(20, 0, 0),
		ExtraExtensions: []pkix.Extension{{Id: asn1.ObjectIdentifier{2, 5, 29, 19}, Critical: true, Value: []byte{0x30, 0}}}}
	if a.certificate, err = x509.CreateCertificate(rand.Reader, t, t, key.Public(), key); err == nil {
		a.attester = key
	}
	return err
}

// evaluate is the extension prf's result.
func (c *passkey) evaluate(in content.PRFInput, verified bool) map[string]any {
	key := c.prf
	if verified {
		key = c.prfVerified
	}
	of := func(input []byte) []byte {
		salt := sha256.Sum256(append([]byte("WebAuthn PRF\x00"), input...))
		h := hmac.New(sha256.New, key)
		h.Write(salt[:])
		return h.Sum(nil)
	}
	out := map[string]any{"first": of(in.First)}
	if in.Second != nil {
		out["second"] = of(in.Second)
	}
	return out
}

// json is c as the protocol's Credential.
func (c *passkey) json() fields {
	key, err := x509.MarshalPKCS8PrivateKey(c.key)
	if err != nil {
		key = nil
	}
	d := fields{"credentialId": c.id, "privateKey": key, "signCount": -1, "isResidentCredential": c.resident,
		"backupEligibility": c.backupEligible, "backupState": c.backedUp}
	if !c.bare {
		d["rpId"] = c.rp
	}
	if c.count != nil {
		d["signCount"] = *c.count
	}
	if c.hasUser && !c.bare {
		d["userHandle"], d["userName"], d["userDisplayName"] = append([]byte{}, c.user...), c.name, c.displayName
	}
	if c.blob != nil {
		d["largeBlob"] = c.blob
	}
	if c.cmtg != nil {
		keys := []any{}
		for _, k := range c.cmtg.keys {
			b, _ := x509.MarshalPKCS8PrivateKey(k)
			keys = append(keys, b)
		}
		d["cmtgKeys"], d["activeCmtgKeyIndex"], d["generateCmtgKeyOnNextOperation"] = keys, c.cmtg.active, c.cmtg.next
	}
	return d
}

func clientData(kind string, r content.PasskeyRequest) []byte {
	quoted := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	s := `{"type":"` + kind + `","challenge":"` + base64.RawURLEncoding.EncodeToString(r.Challenge) + `","origin":` + quoted(r.Origin)
	if r.TopOrigin != "" {
		s += `,"crossOrigin":true,"topOrigin":` + quoted(r.TopOrigin)
	} else {
		s += `,"crossOrigin":false`
	}
	if mrand.IntN(5) == 0 { // Chromium does this so that sites don't rely on the exact text
		s += `,"other_keys_can_be_added_here":"do not compare clientDataJSON against a template. See https://goo.gl/yabPex"`
	}
	return []byte(s + "}")
}

// coseKey is a public key with its algorithm (RFC 9052), or 0 for one of another kind.
func coseKey(key crypto.PublicKey) (alg int, b []byte) {
	switch k := key.(type) {
	case *ecdsa.PublicKey:
		point, err := k.Bytes()
		if err != nil {
			return 0, nil
		}
		curve, x, y := 1, point[1:1+len(point)/2], point[1+len(point)/2:]
		if alg = -7; k.Curve == elliptic.P384() {
			alg, curve = -35, 2
		}
		return alg, cbor(nil, cborMap{1, 2, 3, alg, -1, curve, -2, x, -3, y})
	case ed25519.PublicKey:
		return -8, cbor(nil, cborMap{1, 1, 3, -8, -1, 6, -2, []byte(k)})
	case *rsa.PublicKey:
		return -257, cbor(nil, cborMap{1, 3, 3, -257, -1, k.N.Bytes(), -2, big.NewInt(int64(k.E)).Bytes()})
	case *mldsa.PublicKey:
		alg = map[string]int{"ML-DSA-44": -48, "ML-DSA-65": -49, "ML-DSA-87": -50}[k.Parameters().String()]
		return alg, cbor(nil, cborMap{1, 7, 3, alg, -1, k.Bytes()})
	}
	return 0, nil
}

// cborMap is keys and values in turn, in the order that they are written.
type cborMap []any

// cbor appends v in CBOR (RFC 8949): what WebAuthn has of it.
func cbor(b []byte, v any) []byte {
	head := func(kind byte, n uint64) {
		switch kind <<= 5; {
		case n < 24:
			b = append(b, kind|byte(n))
		case n < 1<<8:
			b = append(b, kind|24, byte(n))
		case n < 1<<16:
			b = binary.BigEndian.AppendUint16(append(b, kind|25), uint16(n))
		default:
			b = binary.BigEndian.AppendUint32(append(b, kind|26), uint32(n))
		}
	}
	switch v := v.(type) {
	case int:
		if v < 0 {
			head(1, uint64(-1-v))
		} else {
			head(0, uint64(v))
		}
	case []byte:
		head(2, uint64(len(v)))
		b = append(b, v...)
	case string:
		head(3, uint64(len(v)))
		b = append(b, v...)
	case []any:
		head(4, uint64(len(v)))
		for _, e := range v {
			b = cbor(b, e)
		}
	case cborMap:
		head(5, uint64(len(v)/2))
		for _, e := range v {
			b = cbor(b, e)
		}
	case bool:
		if v {
			return append(b, 0xf5)
		}
		return append(b, 0xf4)
	}
	return b
}

func random(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

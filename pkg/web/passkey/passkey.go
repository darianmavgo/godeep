// Package passkey implements a full WebAuthn Level 2/3 platform authenticator
// for GoDeep / Gomium backed by encrypted storage in godeep.db (or an ephemeral
// in-memory store for Incognito sessions).
package passkey

import (
	"bytes"
	"context"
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
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math/big"
	"slices"
	"strings"
	"sync"
	"time"

	"godeep/pkg/settings"
	"godeep/pkg/web/content"
)

// aaguid identifies the GoDeep platform passkey authenticator.
var aaguid = []byte{0x67, 0x6f, 0x64, 0x65, 0x65, 0x70, 0x2d, 0x70, 0x61, 0x73, 0x73, 0x6b, 0x65, 0x79, 0x00, 0x01}

const maxLargeBlobBytes = 4096

// Store persists passkeys for a Platform authenticator.
type Store interface {
	Save(ctx context.Context, p settings.WebPasskey) error
	ForRP(ctx context.Context, rpID string) ([]settings.WebPasskey, error)
	Use(ctx context.Context, rpID string, credID []byte, signCount uint32, largeBlob []byte, updateBlob bool) error
	DeleteForRP(ctx context.Context, rpID string, credID []byte) error
	UpdateUser(ctx context.Context, rpID string, userHandle []byte, name, displayName string) error
	KeepOnly(ctx context.Context, rpID string, userHandle []byte, accepted [][]byte) error
}

// SettingsStore adapts *settings.Store (godeep.db) to Store.
type SettingsStore struct{ st *settings.Store }

// NewSettingsStore wraps st so passkeys persist encrypted in godeep.db.
func NewSettingsStore(st *settings.Store) Store {
	if st == nil {
		return nil
	}
	return SettingsStore{st: st}
}

func (s SettingsStore) Save(ctx context.Context, p settings.WebPasskey) error {
	return s.st.WebPasskeySave(ctx, p)
}
func (s SettingsStore) ForRP(ctx context.Context, rpID string) ([]settings.WebPasskey, error) {
	return s.st.WebPasskeysOf(ctx, rpID)
}
func (s SettingsStore) Use(ctx context.Context, rpID string, credID []byte, signCount uint32, largeBlob []byte, updateBlob bool) error {
	return s.st.WebPasskeyUse(ctx, rpID, credID, signCount, largeBlob, updateBlob)
}
func (s SettingsStore) DeleteForRP(ctx context.Context, rpID string, credID []byte) error {
	return s.st.WebPasskeyDeleteForRP(ctx, rpID, credID)
}
func (s SettingsStore) UpdateUser(ctx context.Context, rpID string, userHandle []byte, name, displayName string) error {
	return s.st.WebPasskeyUpdateUser(ctx, rpID, userHandle, name, displayName)
}
func (s SettingsStore) KeepOnly(ctx context.Context, rpID string, userHandle []byte, accepted [][]byte) error {
	return s.st.WebPasskeyKeepOnly(ctx, rpID, userHandle, accepted)
}

// MemoryStore is an ephemeral in-memory Store used for Incognito sessions.
type MemoryStore struct {
	mu   sync.Mutex
	list []settings.WebPasskey
}

// NewMemoryStore returns an empty in-memory passkey store.
func NewMemoryStore() *MemoryStore { return &MemoryStore{} }

func (m *MemoryStore) Save(_ context.Context, p settings.WebPasskey) error {
	p.RPID = strings.ToLower(strings.TrimSpace(p.RPID))
	cp := clonePasskey(p)
	if cp.CreatedAt == 0 {
		cp.CreatedAt = time.Now().Unix()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if cp.Resident && len(cp.UserHandle) > 0 {
		m.list = slices.DeleteFunc(m.list, func(old settings.WebPasskey) bool {
			return old.RPID == cp.RPID && old.Resident && bytes.Equal(old.UserHandle, cp.UserHandle) && !bytes.Equal(old.CredentialID, cp.CredentialID)
		})
	}
	for i := range m.list {
		if bytes.Equal(m.list[i].CredentialID, cp.CredentialID) {
			m.list[i] = cp
			return nil
		}
	}
	m.list = append(m.list, cp)
	return nil
}

func (m *MemoryStore) ForRP(_ context.Context, rpID string) ([]settings.WebPasskey, error) {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []settings.WebPasskey
	for _, p := range m.list {
		if p.RPID == rpID {
			out = append(out, clonePasskey(p))
		}
	}
	slices.SortFunc(out, func(a, b settings.WebPasskey) int {
		if a.LastUsed != b.LastUsed {
			if a.LastUsed > b.LastUsed {
				return -1
			}
			return 1
		}
		if a.CreatedAt > b.CreatedAt {
			return -1
		}
		if a.CreatedAt < b.CreatedAt {
			return 1
		}
		return 0
	})
	return out, nil
}

func (m *MemoryStore) Use(_ context.Context, _ string, credID []byte, signCount uint32, largeBlob []byte, updateBlob bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UnixMilli()
	for i := range m.list {
		if bytes.Equal(m.list[i].CredentialID, credID) {
			m.list[i].SignCount = signCount
			m.list[i].LastUsed = now
			if updateBlob {
				m.list[i].LargeBlob = bytes.Clone(largeBlob)
			}
			return nil
		}
	}
	return nil
}

func (m *MemoryStore) DeleteForRP(_ context.Context, rpID string, credID []byte) error {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	m.mu.Lock()
	defer m.mu.Unlock()
	m.list = slices.DeleteFunc(m.list, func(p settings.WebPasskey) bool {
		return p.RPID == rpID && bytes.Equal(p.CredentialID, credID)
	})
	return nil
}

func (m *MemoryStore) UpdateUser(_ context.Context, rpID string, userHandle []byte, name, displayName string) error {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.list {
		if m.list[i].RPID == rpID && bytes.Equal(m.list[i].UserHandle, userHandle) {
			m.list[i].UserName = name
			m.list[i].UserDisplay = displayName
		}
	}
	return nil
}

func (m *MemoryStore) KeepOnly(_ context.Context, rpID string, userHandle []byte, accepted [][]byte) error {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	m.mu.Lock()
	defer m.mu.Unlock()
	m.list = slices.DeleteFunc(m.list, func(p settings.WebPasskey) bool {
		if p.RPID != rpID || !bytes.Equal(p.UserHandle, userHandle) {
			return false
		}
		for _, id := range accepted {
			if bytes.Equal(id, p.CredentialID) {
				return false
			}
		}
		return true
	})
	return nil
}

func clonePasskey(p settings.WebPasskey) settings.WebPasskey {
	p.CredentialID = bytes.Clone(p.CredentialID)
	p.UserHandle = bytes.Clone(p.UserHandle)
	p.PrivateKey = bytes.Clone(p.PrivateKey)
	p.PRFSecret = bytes.Clone(p.PRFSecret)
	p.LargeBlob = bytes.Clone(p.LargeBlob)
	return p
}

// Candidate is one matching passkey presented to the user during sign-in.
type Candidate struct {
	CredentialID []byte
	UserName     string
	UserDisplay  string
}

// Prompt represents a pending WebAuthn create/get request awaiting user approval.
type Prompt struct {
	ID              string
	Kind            string // "create" or "get"
	RP              string
	Origin          string
	UserName        string
	UserDisplayName string
	Mediation       string
	Incognito       bool
	Candidates      []Candidate

	mu       sync.Mutex
	decided  bool
	approved bool
	chosenID []byte
	onChange func()
}

// Approve confirms the prompt. For "get", credID selects which candidate to use
// (nil picks the first candidate).
func (p *Prompt) Approve(credID []byte) {
	p.mu.Lock()
	if !p.decided {
		p.decided = true
		p.approved = true
		p.chosenID = bytes.Clone(credID)
	}
	cb := p.onChange
	p.mu.Unlock()
	if cb != nil {
		cb()
	}
}

// Cancel rejects the prompt so the WebAuthn promise settles with NotAllowedError.
func (p *Prompt) Cancel() {
	p.mu.Lock()
	if !p.decided {
		p.decided = true
		p.approved = false
	}
	cb := p.onChange
	p.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (p *Prompt) state() (decided, approved bool, chosen []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.decided, p.approved, p.chosenID
}

// Options configures a Platform authenticator.
type Options struct {
	Store     Store
	Incognito bool
	// OnPrompt is called when user confirmation or account selection is needed.
	// If nil, requests are approved automatically (using the first candidate for "get").
	OnPrompt func(*Prompt)
	// OnWake is called when a Prompt is decided so the browser can immediately
	// tick/repaint if needed.
	OnWake func()
}

// Platform is GoDeep's built-in WebAuthn platform authenticator.
type Platform struct {
	store     Store
	incognito bool
	onPrompt  func(*Prompt)
	onWake    func()

	mu      sync.Mutex
	pending map[string]*Prompt
}

// NewPlatform returns a Platform authenticator implementing content.Authenticators.
func NewPlatform(opt Options) *Platform {
	st := opt.Store
	if st == nil {
		st = NewMemoryStore()
	}
	return &Platform{
		store:     st,
		incognito: opt.Incognito,
		onPrompt:  opt.OnPrompt,
		onWake:    opt.OnWake,
		pending:   map[string]*Prompt{},
	}
}

// Passkey implements content.Authenticators.
func (p *Platform) Passkey(kind string, r content.PasskeyRequest) content.PasskeyAnswer {
	switch kind {
	case "uvpaa":
		return content.PasskeyAnswer{State: "ok"}
	case "cma":
		return content.PasskeyAnswer{State: "ok"}
	case "caps":
		return content.PasskeyAnswer{
			State: "ok",
			Extensions: map[string]any{
				"conditionalGet":                     true,
				"conditionalCreate":                  true,
				"hybridTransport":                    false,
				"passkeyPlatformAuthenticator":       true,
				"userVerifyingPlatformAuthenticator": true,
				"relatedOrigins":                     false,
				"signalAllAcceptedCredentials":       true,
				"signalCurrentUserDetails":           true,
				"signalUnknownCredential":            true,
				"extension:credProps":                true,
				"extension:prf":                      true,
				"extension:largeBlob":                true,
			},
		}
	case "signal":
		p.handleSignal(r)
		return content.PasskeyAnswer{State: "ok"}
	case "create":
		return p.handleCreate(r)
	case "get":
		return p.handleGet(r)
	default:
		return content.PasskeyAnswer{State: "no"}
	}
}

func (p *Platform) handleSignal(r content.PasskeyRequest) {
	ctx := context.Background()
	rp := strings.ToLower(strings.TrimSpace(r.RP))
	switch r.Signal {
	case "unknown":
		for _, id := range r.Credentials {
			_ = p.store.DeleteForRP(ctx, rp, id)
		}
	case "accepted":
		_ = p.store.KeepOnly(ctx, rp, r.User.ID, r.Credentials)
	case "details":
		_ = p.store.UpdateUser(ctx, rp, r.User.ID, r.User.Name, r.User.DisplayName)
	}
}

func (p *Platform) handleCreate(r content.PasskeyRequest) content.PasskeyAnswer {
	// If the site specifically requires a cross-platform (USB/roaming) key,
	// this platform authenticator cannot satisfy it.
	if r.Attachment == "cross-platform" {
		return content.PasskeyAnswer{State: "no"}
	}
	ctx := context.Background()
	rp := strings.ToLower(strings.TrimSpace(r.RP))
	existing, err := p.store.ForRP(ctx, rp)
	if err != nil {
		return content.PasskeyAnswer{State: "no"}
	}
	// Check excludeCredentials before prompting the user.
	for _, ex := range r.Credentials {
		for _, c := range existing {
			if bytes.Equal(c.CredentialID, ex) {
				return content.PasskeyAnswer{State: "excluded"}
			}
		}
	}
	if p.onPrompt != nil {
		pr, newlyCreated := p.getOrCreatePrompt(r.ID, func() *Prompt {
			return &Prompt{
				ID:              r.ID,
				Kind:            "create",
				RP:              rp,
				Origin:          r.Origin,
				UserName:        r.User.Name,
				UserDisplayName: r.User.DisplayName,
				Incognito:       p.incognito,
				onChange:        p.onWake,
			}
		})
		if newlyCreated {
			p.onPrompt(pr)
		}
		decided, approved, _ := pr.state()
		if !decided {
			return content.PasskeyAnswer{} // JS polls again in 50ms
		}
		p.clearPrompt(r.ID)
		if !approved {
			return content.PasskeyAnswer{State: "no"}
		}
	}
	return p.performCreate(ctx, rp, r)
}

func (p *Platform) handleGet(r content.PasskeyRequest) content.PasskeyAnswer {
	ctx := context.Background()
	rp := strings.ToLower(strings.TrimSpace(r.RP))
	all, err := p.store.ForRP(ctx, rp)
	if err != nil || len(all) == 0 {
		return content.PasskeyAnswer{State: "no"}
	}
	var matches []settings.WebPasskey
	if len(r.Credentials) == 0 {
		for _, c := range all {
			if c.Resident {
				matches = append(matches, c)
			}
		}
	} else {
		for _, c := range all {
			for _, allow := range r.Credentials {
				if bytes.Equal(c.CredentialID, allow) {
					matches = append(matches, c)
					break
				}
			}
		}
	}
	if len(matches) == 0 {
		return content.PasskeyAnswer{State: "no"}
	}

	chosen := matches[0]
	if p.onPrompt != nil {
		pr, newlyCreated := p.getOrCreatePrompt(r.ID, func() *Prompt {
			cands := make([]Candidate, len(matches))
			for i, m := range matches {
				cands[i] = Candidate{
					CredentialID: bytes.Clone(m.CredentialID),
					UserName:     m.UserName,
					UserDisplay:  m.UserDisplay,
				}
			}
			return &Prompt{
				ID:         r.ID,
				Kind:       "get",
				RP:         rp,
				Origin:     r.Origin,
				Mediation:  r.Mediation,
				Incognito:  p.incognito,
				Candidates: cands,
				onChange:   p.onWake,
			}
		})
		if newlyCreated {
			p.onPrompt(pr)
		}
		decided, approved, chosenID := pr.state()
		if !decided {
			return content.PasskeyAnswer{}
		}
		p.clearPrompt(r.ID)
		if !approved {
			return content.PasskeyAnswer{State: "no"}
		}
		if len(chosenID) > 0 {
			for _, m := range matches {
				if bytes.Equal(m.CredentialID, chosenID) {
					chosen = m
					break
				}
			}
		}
	}
	return p.performGet(ctx, rp, chosen, r)
}

func (p *Platform) getOrCreatePrompt(id string, makeFn func() *Prompt) (*Prompt, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if pr, ok := p.pending[id]; ok {
		return pr, false
	}
	if len(p.pending) > 64 {
		clear(p.pending)
	}
	pr := makeFn()
	p.pending[id] = pr
	return pr, true
}

func (p *Platform) clearPrompt(id string) {
	p.mu.Lock()
	delete(p.pending, id)
	p.mu.Unlock()
}

func (p *Platform) performCreate(ctx context.Context, rp string, r content.PasskeyRequest) content.PasskeyAnswer {
	key, err := generateKey(r.Algorithms)
	if key == nil || err != nil {
		return content.PasskeyAnswer{State: "no"}
	}
	alg, cose := encodeCOSEKey(key.Public())
	if alg == 0 || len(cose) == 0 {
		return content.PasskeyAnswer{State: "no"}
	}
	pkDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return content.PasskeyAnswer{State: "no"}
	}
	pubDER, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		return content.PasskeyAnswer{State: "no"}
	}
	credID := randomBytes(32)
	// Always store as discoverable resident credential on platform passkey authenticator.
	resident := r.ResidentKey != "discouraged" || len(r.User.ID) > 0
	var prfSecret []byte
	e := r.Extensions
	results := map[string]any{}
	if e.HMACCreateSecret || e.PRF != nil || e.PRFs != nil {
		prfSecret = randomBytes(64)
		if e.HMACCreateSecret {
			results["hmacCreateSecret"] = true
		}
		if e.PRF != nil || e.PRFs != nil {
			prfRes := map[string]any{"enabled": true}
			if e.PRF != nil && e.PRF.First != nil {
				prfRes["results"] = evalPRF(prfSecret, *e.PRF, true)
			}
			results["prf"] = prfRes
		}
	}
	if e.CredProps {
		results["credProps"] = map[string]any{"rk": resident}
	}
	if e.LargeBlob != "" {
		results["largeBlob"] = map[string]any{"supported": resident}
	}

	rec := settings.WebPasskey{
		CredentialID:   credID,
		RPID:           rp,
		UserHandle:     bytes.Clone(r.User.ID),
		UserName:       r.User.Name,
		UserDisplay:    r.User.DisplayName,
		Algorithm:      alg,
		PrivateKey:     pkDER,
		PRFSecret:      prfSecret,
		SignCount:      1,
		Resident:       resident,
		BackupEligible: true,
		BackedUp:       false,
		CreatedAt:      time.Now().Unix(),
		LastUsed:       time.Now().UnixMilli(),
	}
	if err := p.store.Save(ctx, rec); err != nil {
		return content.PasskeyAnswer{State: "no"}
	}

	clientData := buildClientData("webauthn.create", r)
	attested := slices.Concat(aaguid, binary.BigEndian.AppendUint16(nil, uint16(len(credID))), credID, cose)
	authData := buildAuthData(rp, true, rec.BackupEligible, rec.BackedUp, rec.SignCount, attested)
	attObj := encodeCBOR(nil, cborMap{"fmt", "none", "attStmt", cborMap{}, "authData", authData})
	if r.Attestation == "direct" || r.Attestation == "indirect" {
		// Self-attestation using the newly generated credential key (WebAuthn 8.2 packed self-attestation).
		hash := sha256.Sum256(clientData)
		if sig, err := signPayload(key, slices.Concat(authData, hash[:])); err == nil {
			attObj = encodeCBOR(nil, cborMap{"fmt", "packed", "attStmt", cborMap{"alg", alg, "sig", sig}, "authData", authData})
		}
	}

	return content.PasskeyAnswer{
		State:       "ok",
		ID:          credID,
		ClientData:  clientData,
		Auth:        authData,
		Attestation: attObj,
		PublicKey:   pubDER,
		Algorithm:   alg,
		Transports:  []string{"internal", "hybrid"},
		Attachment:  "platform",
		Extensions:  results,
	}
}

func (p *Platform) performGet(ctx context.Context, rp string, rec settings.WebPasskey, r content.PasskeyRequest) content.PasskeyAnswer {
	parsed, err := x509.ParsePKCS8PrivateKey(rec.PrivateKey)
	if err != nil {
		return content.PasskeyAnswer{State: "no"}
	}
	signer, ok := parsed.(crypto.Signer)
	if !ok {
		return content.PasskeyAnswer{State: "no"}
	}
	rec.SignCount++

	e := r.Extensions
	verify := r.Verification != "discouraged" || e.PRF != nil || e.PRFs != nil
	results := map[string]any{}

	in, hasPRF := e.PRFs[base64.RawURLEncoding.EncodeToString(rec.CredentialID)]
	if !hasPRF && e.PRF != nil {
		in, hasPRF = *e.PRF, true
	}
	if e.PRF != nil || e.PRFs != nil {
		prfRes := map[string]any{}
		if hasPRF && len(rec.PRFSecret) == 64 && in.First != nil {
			prfRes["results"] = evalPRF(rec.PRFSecret, in, verify)
		}
		results["prf"] = prfRes
	}
	updateBlob := false
	newBlob := rec.LargeBlob
	if e.ReadBlob {
		lb := map[string]any{}
		if len(rec.LargeBlob) > 0 {
			lb["blob"] = rec.LargeBlob
		}
		results["largeBlob"] = lb
	} else if e.WriteBlob != nil {
		fits := rec.Resident && len(e.WriteBlob) <= maxLargeBlobBytes
		if fits {
			newBlob = e.WriteBlob
			updateBlob = true
		}
		results["largeBlob"] = map[string]any{"written": fits}
	}

	clientData := buildClientData("webauthn.get", r)
	authData := buildAuthData(rp, verify, rec.BackupEligible, rec.BackedUp, rec.SignCount, nil)
	hash := sha256.Sum256(clientData)
	sig, err := signPayload(signer, slices.Concat(authData, hash[:]))
	if err != nil {
		return content.PasskeyAnswer{State: "no"}
	}
	_ = p.store.Use(ctx, rp, rec.CredentialID, rec.SignCount, newBlob, updateBlob)

	ans := content.PasskeyAnswer{
		State:      "ok",
		ID:         rec.CredentialID,
		ClientData: clientData,
		Auth:       authData,
		Signature:  sig,
		Attachment: "platform",
		Extensions: results,
	}
	if len(rec.UserHandle) > 0 {
		ans.UserHandle = rec.UserHandle
	}
	return ans
}

func generateKey(algorithms []int) (crypto.Signer, error) {
	if len(algorithms) == 0 {
		algorithms = []int{-7, -257}
	}
	for _, alg := range algorithms {
		switch alg {
		case -7:
			return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		case -8:
			_, k, err := ed25519.GenerateKey(rand.Reader)
			return k, err
		case -35:
			return ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
		case -257:
			return rsa.GenerateKey(rand.Reader, 2048)
		case -48:
			return mldsa.GenerateKey(mldsa.MLDSA44())
		case -49:
			return mldsa.GenerateKey(mldsa.MLDSA65())
		case -50:
			return mldsa.GenerateKey(mldsa.MLDSA87())
		}
	}
	return nil, nil
}

func signPayload(key crypto.Signer, msg []byte) ([]byte, error) {
	hash := crypto.Hash(0)
	switch k := key.(type) {
	case *ecdsa.PrivateKey:
		if hash = crypto.SHA256; k.Curve == elliptic.P384() {
			hash = crypto.SHA384
		}
	case *rsa.PrivateKey:
		hash = crypto.SHA256
	}
	return crypto.SignMessage(key, rand.Reader, msg, hash)
}

func buildClientData(kind string, r content.PasskeyRequest) []byte {
	quoted := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	s := `{"type":"` + kind + `","challenge":"` + base64.RawURLEncoding.EncodeToString(r.Challenge) + `","origin":` + quoted(r.Origin)
	if r.TopOrigin != "" {
		s += `,"crossOrigin":true,"topOrigin":` + quoted(r.TopOrigin)
	} else {
		s += `,"crossOrigin":false`
	}
	return []byte(s + "}")
}

func buildAuthData(rp string, verified, backupEligible, backedUp bool, count uint32, attested []byte) []byte {
	var flags byte = 1 << 0 // UP (User Present)
	if verified {
		flags |= 1 << 2 // UV (User Verified)
	}
	if backupEligible {
		flags |= 1 << 3 // BE (Backup Eligibility)
	}
	if backedUp {
		flags |= 1 << 4 // BS (Backup State)
	}
	if len(attested) > 0 {
		flags |= 1 << 6 // AT (Attested Credential Data included)
	}
	rpHash := sha256.Sum256([]byte(rp))
	b := binary.BigEndian.AppendUint32(append(rpHash[:], flags), count)
	return append(b, attested...)
}

func evalPRF(secret []byte, in content.PRFInput, verified bool) map[string]any {
	key := secret[:32]
	if verified && len(secret) >= 64 {
		key = secret[32:64]
	}
	evalOne := func(input []byte) []byte {
		salt := sha256.Sum256(append([]byte("WebAuthn PRF\x00"), input...))
		h := hmac.New(sha256.New, key)
		h.Write(salt[:])
		return h.Sum(nil)
	}
	out := map[string]any{"first": evalOne(in.First)}
	if in.Second != nil {
		out["second"] = evalOne(in.Second)
	}
	return out
}

func encodeCOSEKey(pub crypto.PublicKey) (int, []byte) {
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		point, err := k.Bytes()
		if err != nil {
			return 0, nil
		}
		curve, x, y := 1, point[1:1+len(point)/2], point[1+len(point)/2:]
		alg := -7
		if k.Curve == elliptic.P384() {
			alg, curve = -35, 2
		}
		return alg, encodeCBOR(nil, cborMap{1, 2, 3, alg, -1, curve, -2, x, -3, y})
	case ed25519.PublicKey:
		return -8, encodeCBOR(nil, cborMap{1, 1, 3, -8, -1, 6, -2, []byte(k)})
	case *rsa.PublicKey:
		return -257, encodeCBOR(nil, cborMap{1, 3, 3, -257, -1, k.N.Bytes(), -2, big.NewInt(int64(k.E)).Bytes()})
	case *mldsa.PublicKey:
		alg := map[string]int{"ML-DSA-44": -48, "ML-DSA-65": -49, "ML-DSA-87": -50}[k.Parameters().String()]
		return alg, encodeCBOR(nil, cborMap{1, 7, 3, alg, -1, k.Bytes()})
	}
	return 0, nil
}

type cborMap []any

func encodeCBOR(b []byte, v any) []byte {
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
			b = encodeCBOR(b, e)
		}
	case cborMap:
		head(5, uint64(len(v)/2))
		for _, e := range v {
			b = encodeCBOR(b, e)
		}
	case bool:
		if v {
			return append(b, 0xf5)
		}
		return append(b, 0xf4)
	}
	return b
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

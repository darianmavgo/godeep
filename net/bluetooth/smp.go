package bluetooth

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// SMP opcodes.
const (
	smpPairingReq     = 0x01
	smpPairingRsp     = 0x02
	smpConfirm        = 0x03
	smpRandom         = 0x04
	smpFailed         = 0x05
	smpEncryptInfo    = 0x06
	smpCentralIdent   = 0x07
	smpIdentInfo      = 0x08
	smpIdentAddrInfo  = 0x09
	smpSigningInfo    = 0x0a
	smpSecurityReq    = 0x0b
	smpPublicKey      = 0x0c
	smpDHKeyCheck     = 0x0d
	smpKeypressNotify = 0x0e
)

const (
	smpIONoInputNoOutput = 0x03
	smpAuthBonding       = 0x01
	smpAuthSC            = 0x08
	smpDistEncKey        = 0x01
	smpDistIDKey         = 0x02
	smpTimeout           = 30 * time.Second
)

// PairingError is SMP's Pairing Failed.
type PairingError struct{ Reason byte }

func (e *PairingError) Error() string {
	reasons := map[byte]string{
		0x01: "passkey entry failed", 0x02: "OOB not available", 0x03: "authentication requirements",
		0x04: "confirm value failed", 0x05: "pairing not supported", 0x06: "encryption key size",
		0x07: "command not supported", 0x08: "unspecified", 0x09: "repeated attempts",
		0x0a: "invalid parameters", 0x0b: "DHKey check failed", 0x0c: "numeric comparison failed",
	}
	r := reasons[e.Reason]
	if r == "" {
		r = "unknown reason"
	}
	return fmt.Sprintf("smp: pairing failed: %s (%#02x)", r, e.Reason)
}

// smpRecv waits for the SMP PDU with opcode want. A Pairing Failed ends
// pairing; a Security Request (the peer asking for what we're doing) and
// keypress notifications are skipped.
func (c *Conn) smpRecv(ctx context.Context, want byte) ([]byte, error) {
	t := time.NewTimer(smpTimeout)
	defer t.Stop()
	for {
		select {
		case p := <-c.smp:
			if len(p) == 0 {
				continue
			}
			switch p[0] {
			case want:
				return p, nil
			case smpFailed:
				if len(p) >= 2 {
					return nil, &PairingError{Reason: p[1]}
				}
				return nil, &PairingError{Reason: 0x08}
			case smpSecurityReq, smpKeypressNotify:
				continue
			}
			c.send(ctx, cidSMP, []byte{smpFailed, 0x08})
			return nil, fmt.Errorf("smp: expected %#02x, got %#02x", want, p[0])
		case <-c.closed:
			return nil, c.Err()
		case <-t.C:
			return nil, errors.New("smp: the peer stopped answering")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (c *Conn) smpFail(ctx context.Context, reason byte, err error) error {
	c.send(ctx, cidSMP, []byte{smpFailed, reason})
	return err
}

// addr7 is an address in f5/f6's form: the address, then its type.
func addr7(a Addr) (r [7]byte) {
	copy(r[:6], a.B[:])
	r[6] = a.typeByte()
	return
}

// Pair runs SMP as initiator with Just Works (this host has no display
// or keyboard of its own to compare numbers on), LE Secure Connections if
// the peer offers it, else legacy pairing. It encrypts the link and
// returns the bond.
func (c *Conn) Pair(ctx context.Context) (*Bond, error) {
	for len(c.smp) > 0 { // anything stale (a Security Request)
		<-c.smp
	}
	preq := [7]byte{smpPairingReq, smpIONoInputNoOutput, 0, smpAuthBonding | smpAuthSC, 16, 0, smpDistEncKey | smpDistIDKey}
	if err := c.send(ctx, cidSMP, preq[:]); err != nil {
		return nil, err
	}
	p, err := c.smpRecv(ctx, smpPairingRsp)
	if err != nil {
		return nil, err
	}
	if len(p) < 7 {
		return nil, c.smpFail(ctx, 0x0a, errors.New("smp: short pairing response"))
	}
	var pres [7]byte
	copy(pres[:], p)
	if pres[4] < 7 || pres[4] > 16 {
		return nil, c.smpFail(ctx, 0x06, fmt.Errorf("smp: key size %d", pres[4]))
	}
	bond := &Bond{Addr: c.Peer.String(), AddrType: c.Peer.TypeName(), From: "pairing"}
	if pres[3]&smpAuthSC != 0 {
		err = c.pairSC(ctx, preq, pres, bond)
	} else {
		err = c.pairLegacy(ctx, preq, pres, bond)
	}
	if err != nil {
		return nil, err
	}
	return bond, nil
}

func (c *Conn) pairSC(ctx context.Context, preq, pres [7]byte, bond *Bond) error {
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	pub := priv.PublicKey().Bytes() // 04 || X || Y, most significant first
	pkA := append(reversed(pub[1:33]), reversed(pub[33:65])...)
	if err := c.send(ctx, cidSMP, append([]byte{smpPublicKey}, pkA...)); err != nil {
		return err
	}
	p, err := c.smpRecv(ctx, smpPublicKey)
	if err != nil {
		return err
	}
	if len(p) < 65 {
		return c.smpFail(ctx, 0x0a, errors.New("smp: short public key"))
	}
	pkB := p[1:65]
	peerPub, err := ecdh.P256().NewPublicKey(append([]byte{4}, append(reversed(pkB[:32]), reversed(pkB[32:])...)...))
	if err != nil {
		return c.smpFail(ctx, 0x0b, fmt.Errorf("smp: the peer's public key: %w", err))
	}
	if subtle.ConstantTimeCompare(pkA, pkB) == 1 {
		return c.smpFail(ctx, 0x0a, errors.New("smp: the peer sent our own public key"))
	}
	// Just Works: the responder commits first.
	p, err = c.smpRecv(ctx, smpConfirm)
	if err != nil {
		return err
	}
	if len(p) < 17 {
		return c.smpFail(ctx, 0x0a, errors.New("smp: short confirm"))
	}
	var cb, na, nb [16]byte
	copy(cb[:], p[1:17])
	rand.Read(na[:])
	if err := c.send(ctx, cidSMP, append([]byte{smpRandom}, na[:]...)); err != nil {
		return err
	}
	if p, err = c.smpRecv(ctx, smpRandom); err != nil {
		return err
	}
	if len(p) < 17 {
		return c.smpFail(ctx, 0x0a, errors.New("smp: short random"))
	}
	copy(nb[:], p[1:17])
	if want := f4(pkB[:32], pkA[:32], nb, 0); subtle.ConstantTimeCompare(want[:], cb[:]) != 1 {
		return c.smpFail(ctx, 0x04, &PairingError{Reason: 0x04})
	}
	dh, err := priv.ECDH(peerPub)
	if err != nil {
		return c.smpFail(ctx, 0x0b, err)
	}
	a, b := addr7(c.Own), addr7(c.Peer)
	mackey, ltk := f5(reversed(dh), na, nb, a, b)
	var zero [16]byte
	var ioA, ioB [3]byte
	copy(ioA[:], preq[1:4])
	copy(ioB[:], pres[1:4])
	ea := f6(mackey, na, nb, zero, ioA, a, b)
	if err := c.send(ctx, cidSMP, append([]byte{smpDHKeyCheck}, ea[:]...)); err != nil {
		return err
	}
	if p, err = c.smpRecv(ctx, smpDHKeyCheck); err != nil {
		return err
	}
	if len(p) < 17 {
		return c.smpFail(ctx, 0x0a, errors.New("smp: short DHKey check"))
	}
	if eb := f6(mackey, nb, na, zero, ioB, b, a); subtle.ConstantTimeCompare(eb[:], p[1:17]) != 1 {
		return c.smpFail(ctx, 0x0b, &PairingError{Reason: 0x0b})
	}
	size := int(pres[4])
	for i := size; i < 16; i++ {
		ltk[i] = 0
	}
	if err := c.Encrypt(ctx, ltk, 0, 0); err != nil {
		return fmt.Errorf("smp: encrypting with the new key: %w", err)
	}
	bond.LTK, bond.SC = hex.EncodeToString(ltk[:]), true
	return c.receiveKeys(ctx, pres[6]&^smpDistEncKey, bond)
}

func (c *Conn) pairLegacy(ctx context.Context, preq, pres [7]byte, bond *Bond) error {
	var tk, mrand, srand, sconf [16]byte // Just Works: TK is 0
	rand.Read(mrand[:])
	iat, rat := c.Own.typeByte(), c.Peer.typeByte()
	mconf := c1(tk, mrand, preq, pres, iat, rat, c.Own.B, c.Peer.B)
	if err := c.send(ctx, cidSMP, append([]byte{smpConfirm}, mconf[:]...)); err != nil {
		return err
	}
	p, err := c.smpRecv(ctx, smpConfirm)
	if err != nil {
		return err
	}
	if len(p) < 17 {
		return c.smpFail(ctx, 0x0a, errors.New("smp: short confirm"))
	}
	copy(sconf[:], p[1:17])
	if err := c.send(ctx, cidSMP, append([]byte{smpRandom}, mrand[:]...)); err != nil {
		return err
	}
	if p, err = c.smpRecv(ctx, smpRandom); err != nil {
		return err
	}
	if len(p) < 17 {
		return c.smpFail(ctx, 0x0a, errors.New("smp: short random"))
	}
	copy(srand[:], p[1:17])
	if want := c1(tk, srand, preq, pres, iat, rat, c.Own.B, c.Peer.B); subtle.ConstantTimeCompare(want[:], sconf[:]) != 1 {
		return c.smpFail(ctx, 0x04, &PairingError{Reason: 0x04})
	}
	stk := s1(tk, srand, mrand)
	for i := int(pres[4]); i < 16; i++ {
		stk[i] = 0
	}
	if err := c.Encrypt(ctx, stk, 0, 0); err != nil {
		return fmt.Errorf("smp: encrypting with the short-term key: %w", err)
	}
	if err := c.receiveKeys(ctx, pres[6], bond); err != nil {
		return err
	}
	if bond.LTK == "" {
		return errors.New("smp: the peer distributed no long-term key")
	}
	return nil
}

// receiveKeys collects the responder's key distribution.
func (c *Conn) receiveKeys(ctx context.Context, dist byte, bond *Bond) error {
	if dist&smpDistEncKey != 0 {
		p, err := c.smpRecv(ctx, smpEncryptInfo)
		if err != nil {
			return err
		}
		if len(p) < 17 {
			return errors.New("smp: short encryption information")
		}
		bond.LTK = hex.EncodeToString(p[1:17])
		if p, err = c.smpRecv(ctx, smpCentralIdent); err != nil {
			return err
		}
		if len(p) < 11 {
			return errors.New("smp: short central identification")
		}
		bond.EDiv = binary.LittleEndian.Uint16(p[1:])
		bond.Rand = binary.LittleEndian.Uint64(p[3:])
	}
	if dist&smpDistIDKey != 0 {
		p, err := c.smpRecv(ctx, smpIdentInfo)
		if err != nil {
			return err
		}
		if len(p) >= 17 {
			bond.IRK = hex.EncodeToString(p[1:17])
		}
		if p, err = c.smpRecv(ctx, smpIdentAddrInfo); err != nil {
			return err
		}
		if len(p) >= 8 { // the identity address replaces a private one
			var id Addr
			id.Random = p[1] == 1
			copy(id.B[:], p[2:8])
			bond.Addr, bond.AddrType = id.String(), id.TypeName()
		}
	}
	return nil
}

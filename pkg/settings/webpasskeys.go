package settings

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// webPasskeysSchema stores WebAuthn / passkey credentials in godeep.db.
// Private keys, PRF secrets, and large blobs are AES-256-GCM encrypted with the
// same OS-protected vault key (web_vault_keys / board/osvault) used for site
// passwords.
const webPasskeysSchema = `
CREATE TABLE IF NOT EXISTS web_passkeys (
	credential_id   BLOB PRIMARY KEY,
	rp_id           TEXT NOT NULL,
	user_handle     BLOB NOT NULL,
	user_name       TEXT NOT NULL DEFAULT '',
	user_display    TEXT NOT NULL DEFAULT '',
	algorithm       INTEGER NOT NULL,
	nonce           BLOB NOT NULL,
	private_key_enc BLOB NOT NULL,
	prf_nonce       BLOB,
	prf_secret_enc  BLOB,
	blob_nonce      BLOB,
	large_blob_enc  BLOB,
	sign_count      INTEGER NOT NULL DEFAULT 0,
	resident        INTEGER NOT NULL DEFAULT 1,
	backup_eligible INTEGER NOT NULL DEFAULT 1,
	backed_up       INTEGER NOT NULL DEFAULT 0,
	created_at      INTEGER NOT NULL,
	last_used       INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS web_passkeys_rp ON web_passkeys(rp_id, last_used DESC, created_at DESC);
CREATE INDEX IF NOT EXISTS web_passkeys_user ON web_passkeys(rp_id, user_handle);
`

// WebPasskey is a stored WebAuthn passkey credential.
type WebPasskey struct {
	CredentialID   []byte
	RPID           string
	UserHandle     []byte
	UserName       string
	UserDisplay    string
	Algorithm      int    // COSE algorithm identifier (-7, -8, -35, -257, etc.)
	PrivateKey     []byte // PKCS#8 DER private key (nil from WebPasskeyList)
	PRFSecret      []byte // optional 64-byte PRF secret (32B unverified + 32B verified)
	LargeBlob      []byte // optional largeBlob payload
	SignCount      uint32
	Resident       bool
	BackupEligible bool
	BackedUp       bool
	CreatedAt      int64 // Unix seconds
	LastUsed       int64 // Unix milliseconds
}

func passkeySeal(key []byte, rpID string, credID []byte, kind string, plain []byte) (nonce, ct []byte, err error) {
	if len(plain) == 0 {
		return nil, nil, nil
	}
	gcm, err := vaultCipher(key, "passkey:"+rpID)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, gcm.NonceSize())
	_, _ = rand.Read(nonce)
	aad := []byte(rpID + "\x00" + hex.EncodeToString(credID) + "\x00" + kind)
	return nonce, gcm.Seal(nil, nonce, plain, aad), nil
}

func passkeyUnseal(keys [][]byte, rpID string, credID []byte, kind string, nonce, ct []byte) ([]byte, bool) {
	if len(ct) == 0 {
		return nil, true
	}
	aad := []byte(rpID + "\x00" + hex.EncodeToString(credID) + "\x00" + kind)
	for _, k := range keys {
		gcm, err := vaultCipher(k, "passkey:"+rpID)
		if err != nil || len(nonce) != gcm.NonceSize() {
			continue
		}
		if p, err := gcm.Open(nil, nonce, ct, aad); err == nil {
			return p, true
		}
	}
	return nil, false
}

// reencryptPasskeys rotates encrypted web_passkeys columns when the vault key changes.
func reencryptPasskeys(db *sqlite3.Conn, old [][]byte, key []byte) error {
	type row struct {
		credID    []byte
		rpID      string
		nonce, pk []byte
		pN, pCT   []byte
		bN, bCT   []byte
	}
	var rows []row
	err := eachRow(db, `SELECT credential_id, rp_id, nonce, private_key_enc, prf_nonce, prf_secret_enc, blob_nonce, large_blob_enc FROM web_passkeys`, func(st *sqlite3.Stmt) {
		rows = append(rows, row{
			credID: st.ColumnBlob(0, nil),
			rpID:   st.ColumnText(1),
			nonce:  st.ColumnBlob(2, nil),
			pk:     st.ColumnBlob(3, nil),
			pN:     st.ColumnBlob(4, nil),
			pCT:    st.ColumnBlob(5, nil),
			bN:     st.ColumnBlob(6, nil),
			bCT:    st.ColumnBlob(7, nil),
		})
	})
	if err != nil {
		if noTable(err) {
			return nil
		}
		return err
	}
	for _, r := range rows {
		pk, ok := passkeyUnseal(old, r.rpID, r.credID, "pk", r.nonce, r.pk)
		if !ok || len(pk) == 0 {
			continue
		}
		nNonce, nPK, err := passkeySeal(key, r.rpID, r.credID, "pk", pk)
		if err != nil {
			return err
		}
		var nPN, nPCT, nBN, nBCT []byte
		if len(r.pCT) > 0 {
			if plain, ok := passkeyUnseal(old, r.rpID, r.credID, "prf", r.pN, r.pCT); ok {
				nPN, nPCT, err = passkeySeal(key, r.rpID, r.credID, "prf", plain)
				if err != nil {
					return err
				}
			}
		}
		if len(r.bCT) > 0 {
			if plain, ok := passkeyUnseal(old, r.rpID, r.credID, "blob", r.bN, r.bCT); ok {
				nBN, nBCT, err = passkeySeal(key, r.rpID, r.credID, "blob", plain)
				if err != nil {
					return err
				}
			}
		}
		if err := eachRow(db, `UPDATE web_passkeys SET nonce = ?, private_key_enc = ?, prf_nonce = ?, prf_secret_enc = ?, blob_nonce = ?, large_blob_enc = ? WHERE credential_id = ?`,
			nil, nNonce, nPK, nPN, nPCT, nBN, nBCT, r.credID); err != nil {
			return err
		}
	}
	return nil
}

// WebPasskeySave encrypts and persists p in godeep.db. When p.Resident is true,
// any older resident passkey for the same (RPID, UserHandle) is replaced, per
// the WebAuthn discoverable credential rule.
func (s *Store) WebPasskeySave(ctx context.Context, p WebPasskey) error {
	p.RPID = strings.ToLower(strings.TrimSpace(p.RPID))
	if p.RPID == "" || len(p.CredentialID) == 0 || len(p.PrivateKey) == 0 {
		return errors.New("settings: passkey rp_id, credential_id and private_key required")
	}
	if p.CreatedAt == 0 {
		p.CreatedAt = time.Now().Unix()
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		key, err := vault(db)
		if err != nil {
			return err
		}
		nonce, pkCT, err := passkeySeal(key, p.RPID, p.CredentialID, "pk", p.PrivateKey)
		if err != nil {
			return err
		}
		prfNonce, prfCT, err := passkeySeal(key, p.RPID, p.CredentialID, "prf", p.PRFSecret)
		if err != nil {
			return err
		}
		blobNonce, blobCT, err := passkeySeal(key, p.RPID, p.CredentialID, "blob", p.LargeBlob)
		if err != nil {
			return err
		}
		if p.Resident && len(p.UserHandle) > 0 {
			if err := eachRow(db, `DELETE FROM web_passkeys WHERE rp_id = ? AND user_handle = ? AND resident = 1 AND credential_id != ?`,
				nil, p.RPID, p.UserHandle, p.CredentialID); err != nil {
				return err
			}
		}
		return eachRow(db, `INSERT INTO web_passkeys(
			credential_id, rp_id, user_handle, user_name, user_display, algorithm,
			nonce, private_key_enc, prf_nonce, prf_secret_enc, blob_nonce, large_blob_enc,
			sign_count, resident, backup_eligible, backed_up, created_at, last_used
		) VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13,?14,?15,?16,?17,?18)
		ON CONFLICT(credential_id) DO UPDATE SET
			rp_id = excluded.rp_id,
			user_handle = excluded.user_handle,
			user_name = excluded.user_name,
			user_display = excluded.user_display,
			algorithm = excluded.algorithm,
			nonce = excluded.nonce,
			private_key_enc = excluded.private_key_enc,
			prf_nonce = excluded.prf_nonce,
			prf_secret_enc = excluded.prf_secret_enc,
			blob_nonce = excluded.blob_nonce,
			large_blob_enc = excluded.large_blob_enc,
			sign_count = excluded.sign_count,
			resident = excluded.resident,
			backup_eligible = excluded.backup_eligible,
			backed_up = excluded.backed_up,
			last_used = excluded.last_used`,
			nil,
			p.CredentialID, p.RPID, p.UserHandle, p.UserName, p.UserDisplay, p.Algorithm,
			nonce, pkCT, prfNonce, prfCT, blobNonce, blobCT,
			int64(p.SignCount), boolInt(p.Resident), boolInt(p.BackupEligible), boolInt(p.BackedUp), p.CreatedAt, p.LastUsed)
	})
}

// WebPasskeysOf returns all decrypted passkeys for rpID, most recently used first.
func (s *Store) WebPasskeysOf(ctx context.Context, rpID string) ([]WebPasskey, error) {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	if rpID == "" {
		return nil, nil
	}
	var out []WebPasskey
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		vks, _, err := vaultKeys(db)
		if err != nil {
			return err
		}
		var keys [][]byte
		for _, vk := range vks {
			keys = append(keys, vk.key)
		}
		return eachRow(db, `SELECT credential_id, rp_id, user_handle, user_name, user_display, algorithm,
			nonce, private_key_enc, prf_nonce, prf_secret_enc, blob_nonce, large_blob_enc,
			sign_count, resident, backup_eligible, backed_up, created_at, last_used
			FROM web_passkeys WHERE rp_id = ? ORDER BY last_used DESC, created_at DESC`,
			func(st *sqlite3.Stmt) {
				credID := st.ColumnBlob(0, nil)
				rp := st.ColumnText(1)
				pk, ok := passkeyUnseal(keys, rp, credID, "pk", st.ColumnBlob(6, nil), st.ColumnBlob(7, nil))
				if !ok || len(pk) == 0 {
					return
				}
				prf, _ := passkeyUnseal(keys, rp, credID, "prf", st.ColumnBlob(8, nil), st.ColumnBlob(9, nil))
				blob, _ := passkeyUnseal(keys, rp, credID, "blob", st.ColumnBlob(10, nil), st.ColumnBlob(11, nil))
				out = append(out, WebPasskey{
					CredentialID:   credID,
					RPID:           rp,
					UserHandle:     st.ColumnBlob(2, nil),
					UserName:       st.ColumnText(3),
					UserDisplay:    st.ColumnText(4),
					Algorithm:      st.ColumnInt(5),
					PrivateKey:     pk,
					PRFSecret:      prf,
					LargeBlob:      blob,
					SignCount:      uint32(st.ColumnInt64(12)),
					Resident:       st.ColumnInt(13) != 0,
					BackupEligible: st.ColumnInt(14) != 0,
					BackedUp:       st.ColumnInt(15) != 0,
					CreatedAt:      st.ColumnInt64(16),
					LastUsed:       st.ColumnInt64(17),
				})
			}, rpID)
	})
	return out, err
}

// WebPasskeyList returns metadata for every stored passkey (without decrypting
// private keys) for display in Password Manager.
func (s *Store) WebPasskeyList(ctx context.Context) (out []WebPasskey, err error) {
	err = s.read(ctx, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT credential_id, rp_id, user_handle, user_name, user_display, algorithm,
			sign_count, resident, backup_eligible, backed_up, created_at, last_used
			FROM web_passkeys ORDER BY rp_id, user_name, created_at DESC`, func(st *sqlite3.Stmt) {
			out = append(out, WebPasskey{
				CredentialID:   st.ColumnBlob(0, nil),
				RPID:           st.ColumnText(1),
				UserHandle:     st.ColumnBlob(2, nil),
				UserName:       st.ColumnText(3),
				UserDisplay:    st.ColumnText(4),
				Algorithm:      st.ColumnInt(5),
				SignCount:      uint32(st.ColumnInt64(6)),
				Resident:       st.ColumnInt(7) != 0,
				BackupEligible: st.ColumnInt(8) != 0,
				BackedUp:       st.ColumnInt(9) != 0,
				CreatedAt:      st.ColumnInt64(10),
				LastUsed:       st.ColumnInt64(11),
			})
		})
	})
	return out, err
}

// WebPasskeyUse updates sign_count, last_used, and optionally the encrypted largeBlob.
func (s *Store) WebPasskeyUse(ctx context.Context, rpID string, credID []byte, signCount uint32, largeBlob []byte, updateBlob bool) error {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	now := time.Now().UnixMilli()
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if !updateBlob {
			return eachRow(db, `UPDATE web_passkeys SET sign_count = ?, last_used = ? WHERE credential_id = ?`,
				nil, int64(signCount), now, credID)
		}
		key, err := vault(db)
		if err != nil {
			return err
		}
		bn, bct, err := passkeySeal(key, rpID, credID, "blob", largeBlob)
		if err != nil {
			return err
		}
		return eachRow(db, `UPDATE web_passkeys SET sign_count = ?, last_used = ?, blob_nonce = ?, large_blob_enc = ? WHERE credential_id = ?`,
			nil, int64(signCount), now, bn, bct, credID)
	})
}

// WebPasskeyDelete removes one passkey by credential ID.
func (s *Store) WebPasskeyDelete(ctx context.Context, credID []byte) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return eachRow(db, `DELETE FROM web_passkeys WHERE credential_id = ?`, nil, credID)
	})
}

// WebPasskeyDeleteForRP removes one passkey if it belongs to rpID (used by signalUnknownCredential).
func (s *Store) WebPasskeyDeleteForRP(ctx context.Context, rpID string, credID []byte) error {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return eachRow(db, `DELETE FROM web_passkeys WHERE rp_id = ? AND credential_id = ?`, nil, rpID, credID)
	})
}

// WebPasskeyUpdateUser updates username and display name for all passkeys matching
// (rpID, userHandle) (used by signalCurrentUserDetails).
func (s *Store) WebPasskeyUpdateUser(ctx context.Context, rpID string, userHandle []byte, name, displayName string) error {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return eachRow(db, `UPDATE web_passkeys SET user_name = ?, user_display = ? WHERE rp_id = ? AND user_handle = ?`,
			nil, name, displayName, rpID, userHandle)
	})
}

// WebPasskeyKeepOnly removes any passkey for (rpID, userHandle) whose credential ID
// is not in accepted (used by signalAllAcceptedCredentials).
func (s *Store) WebPasskeyKeepOnly(ctx context.Context, rpID string, userHandle []byte, accepted [][]byte) error {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		var gone [][]byte
		if err := eachRow(db, `SELECT credential_id FROM web_passkeys WHERE rp_id = ? AND user_handle = ?`, func(st *sqlite3.Stmt) {
			id := st.ColumnBlob(0, nil)
			keep := false
			for _, a := range accepted {
				if bytes.Equal(a, id) {
					keep = true
					break
				}
			}
			if !keep {
				gone = append(gone, id)
			}
		}, rpID, userHandle); err != nil {
			return err
		}
		for _, id := range gone {
			if err := eachRow(db, `DELETE FROM web_passkeys WHERE credential_id = ?`, nil, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// WebPasskeyClear deletes all stored passkeys.
func (s *Store) WebPasskeyClear(ctx context.Context) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return eachRow(db, `DELETE FROM web_passkeys`, nil)
	})
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

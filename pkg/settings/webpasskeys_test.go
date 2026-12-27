package settings

import (
	"bytes"
	"context"
	"testing"

	"godeep/fs/memfs"
)

func TestWebPasskeysLifecycle(t *testing.T) {
	ctx := context.Background()
	st := Open(memfs.New("GODEEPDATA"))

	p1 := WebPasskey{
		CredentialID:   []byte{1, 2, 3, 4},
		RPID:           "Example.COM",
		UserHandle:     []byte("user-1"),
		UserName:       "alice@example.com",
		UserDisplay:    "Alice",
		Algorithm:      -7,
		PrivateKey:     []byte("secret-pkcs8-key-1"),
		PRFSecret:      bytes.Repeat([]byte{0xab}, 64),
		LargeBlob:      []byte("hello-blob"),
		SignCount:      1,
		Resident:       true,
		BackupEligible: true,
	}
	if err := st.WebPasskeySave(ctx, p1); err != nil {
		t.Fatal(err)
	}

	got, err := st.WebPasskeysOf(ctx, "example.com")
	if err != nil || len(got) != 1 {
		t.Fatalf("WebPasskeysOf: %d, %v", len(got), err)
	}
	if !bytes.Equal(got[0].PrivateKey, p1.PrivateKey) || !bytes.Equal(got[0].PRFSecret, p1.PRFSecret) || !bytes.Equal(got[0].LargeBlob, p1.LargeBlob) {
		t.Fatalf("decrypted fields mismatch: %+v", got[0])
	}

	// List must not expose PrivateKey.
	list, err := st.WebPasskeyList(ctx)
	if err != nil || len(list) != 1 || len(list[0].PrivateKey) != 0 {
		t.Fatalf("WebPasskeyList: %+v, %v", list, err)
	}

	// Increment signCount and update largeBlob.
	if err := st.WebPasskeyUse(ctx, "example.com", p1.CredentialID, 5, []byte("updated-blob"), true); err != nil {
		t.Fatal(err)
	}
	got, _ = st.WebPasskeysOf(ctx, "example.com")
	if got[0].SignCount != 5 || string(got[0].LargeBlob) != "updated-blob" {
		t.Fatalf("after Use: count=%d blob=%q", got[0].SignCount, got[0].LargeBlob)
	}

	// Signal user details update.
	if err := st.WebPasskeyUpdateUser(ctx, "example.com", p1.UserHandle, "alice2@example.com", "Alice Two"); err != nil {
		t.Fatal(err)
	}
	got, _ = st.WebPasskeysOf(ctx, "example.com")
	if got[0].UserName != "alice2@example.com" || got[0].UserDisplay != "Alice Two" {
		t.Fatalf("after UpdateUser: %+v", got[0])
	}

	// Saving another resident passkey for same (RP, UserHandle) replaces p1.
	p2 := p1
	p2.CredentialID = []byte{5, 6, 7, 8}
	p2.PrivateKey = []byte("secret-pkcs8-key-2")
	if err := st.WebPasskeySave(ctx, p2); err != nil {
		t.Fatal(err)
	}
	got, _ = st.WebPasskeysOf(ctx, "example.com")
	if len(got) != 1 || !bytes.Equal(got[0].CredentialID, p2.CredentialID) {
		t.Fatalf("expected resident replacement, got %d creds", len(got))
	}

	// KeepOnly with empty accepted list deletes p2.
	if err := st.WebPasskeyKeepOnly(ctx, "example.com", p2.UserHandle, nil); err != nil {
		t.Fatal(err)
	}
	got, _ = st.WebPasskeysOf(ctx, "example.com")
	if len(got) != 0 {
		t.Fatalf("expected 0 passkeys after KeepOnly(nil), got %d", len(got))
	}
}

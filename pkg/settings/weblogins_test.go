package settings

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"godeep/board/osvault"
	"godeep/fs/memfs"
)

func TestWebLogins(t *testing.T) {
	ctx := t.Context()
	vol := memfs.New("GODEEPDATA")
	st := Open(vol)
	if l, err := st.WebLoginsOf(ctx, "https://a.example"); err != nil || len(l) != 0 {
		t.Fatal("without a database:", l, err)
	}
	login := func(origin, user, password string) WebLogin {
		return WebLogin{WebSecretCredential: WebSecretCredential{WebSecretMeta: WebSecretMeta{Origin: origin, Username: user}, Password: password}, Action: "https://a.example/in", UsernameField: "u", PasswordField: "p"}
	}
	for _, l := range []WebLogin{login("https://a.example/login", "one", "first-secret"), login("https://a.example", "two", "other-secret"), login("https://a.example", "one", "second-secret"), login("https://b.example", "", "nameless-secret")} {
		if err := st.WebLoginSave(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.WebLoginUsed(ctx, "https://a.example", "one"); err != nil {
		t.Fatal(err)
	}
	l, err := st.WebLoginsOf(ctx, "https://A.example/x")
	if err != nil || len(l) != 2 || l[0].Username != "one" || l[0].Password != "second-secret" || l[0].Used != 1 || l[0].Action != "https://a.example/in" || l[1].Password != "other-secret" {
		t.Errorf("of a.example: %d, %v", len(l), err)
	}
	if s := fmt.Sprintf("%v %+v %#v", l, l[0], l[0].WebSecretCredential); bytes.Contains([]byte(s), []byte("second-secret")) {
		t.Error("printing a login shows its password")
	}
	if n, err := st.WebLoginsOf(ctx, "https://b.example"); err != nil || len(n) != 1 || n[0].Username != "" || n[0].Password != "nameless-secret" {
		t.Error("without a user name:", len(n), err)
	}
	if err := st.WebLoginNever(ctx, "https://c.example", true); err != nil {
		t.Fatal(err)
	}
	if n, err := st.WebLoginNevers(ctx); err != nil || len(n) != 1 || n[0] != "https://c.example" {
		t.Error("never:", n, err)
	}
	if err := st.WebLoginDelete(ctx, l[1].ID); err != nil {
		t.Fatal(err)
	}
	all, err := st.WebLoginList(ctx)
	if err != nil || len(all) != 2 || all[0].Password != "" {
		t.Errorf("after a deletion: %d, %v", len(all), err)
	}
	raw, err := fs.ReadFile(vol, File)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"first-secret", "second-secret", "other-secret", "nameless-secret"} {
		if bytes.Contains(raw, []byte(p)) {
			t.Error("the file shows a password")
		}
	}
}

func TestWebLoginEdit(t *testing.T) {
	ctx := t.Context()
	vol := memfs.New("GODEEPDATA")
	st := Open(vol)
	var all []WebLogin
	for _, l := range [][4]string{{"https://a.example", "one", "secret-1", "note-1"}, {"https://a.example", "two", "secret-2", ""}, {"https://b.example", "one", "secret-3", "note-3"}} {
		w := WebLogin{Note: l[3]}
		w.Origin, w.Username, w.Password = l[0], l[1], l[2]
		all = append(all, w)
	}
	if err := st.WebLoginsSave(ctx, append(all, WebLogin{})); err == nil {
		t.Error("one without a password is saved")
	}
	if n, _ := st.WebLoginList(ctx); len(n) != 0 {
		t.Error("some were saved, although one couldn't be")
	}
	if err := st.WebLoginsSave(ctx, all); err != nil {
		t.Fatal(err)
	}
	is := func(want ...string) {
		t.Helper()
		l, err := st.WebLoginsAll(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, l := range l {
			got = append(got, fmt.Sprint(strings.TrimPrefix(l.Origin, "https://"), " ", l.Username, " ", l.Password, " ", l.Note, " ", l.Asks))
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("they are %q, want %q", got, want)
		}
	}
	if err := st.WebLoginsAsk(ctx, "https://a.example"); err != nil {
		t.Fatal(err)
	}
	if err := st.WebLoginAsksNot(ctx, "https://a.example", "two"); err != nil {
		t.Fatal(err)
	}
	is("a.example one secret-1 note-1 true", "a.example two secret-2  false", "b.example one secret-3 note-3 false")
	id := func(origin, user string) int64 {
		l, _ := st.WebLoginList(ctx)
		return l[slices.IndexFunc(l, func(l WebLogin) bool { return l.Origin == origin && l.Username == user })].ID
	}
	one := id("https://a.example", "one")
	if err := st.WebLoginEdit(ctx, one, "two", "x", ""); !errors.Is(err, ErrLoginExists) {
		t.Error("a user name that is taken:", err)
	}
	if err := st.WebLoginEdit(ctx, one, "three", "secret-4", "note-4"); err != nil {
		t.Fatal(err)
	}
	is("a.example three secret-4 note-4 true", "a.example two secret-2  false", "b.example one secret-3 note-3 false")
	all[1].Password = "secret-5" // as a page does it: the note stays
	if err := errors.Join(st.WebLoginEdit(ctx, id("https://a.example", "two"), "two", "secret-2", "note-2"), st.WebLoginSave(ctx, all[1]),
		st.WebLoginEdit(ctx, one, "three", "secret-4", ""), st.WebLoginDelete(ctx, id("https://b.example", "one"))); err != nil {
		t.Fatal(err)
	}
	is("a.example three secret-4  true", "a.example two secret-5 note-2 false")
	raw, err := fs.ReadFile(vol, File)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"secret-", "note-"} {
		if bytes.Contains(raw, []byte(s)) {
			t.Errorf("the file shows a %s", s)
		}
	}
}

// A database of before December 24, 2026 has the key as a secret: its
// passwords stay, the key becomes another one that the system protects, and
// neither goes to another machine.
func TestOldVaultKey(t *testing.T) {
	ctx := t.Context()
	vol := memfs.New("GODEEPDATA")
	st := Open(vol)
	old := bytes.Repeat([]byte{7, 9}, 16)
	if err := st.PutSecret(ctx, oldVaultKey, hex.EncodeToString(old), "web-vault"); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSecret(ctx, "OTHER", "x", ""); err != nil {
		t.Fatal(err)
	}
	other := bytes.Repeat([]byte{1}, 32)
	if err := st.tx(ctx, true, func(db *sqlite3.Conn) error {
		for user, key := range map[string][]byte{"one": old, "elsewhere": other} {
			nonce, text, err := sealed(key, "https://a.example", user, "secret of "+user)
			if err == nil {
				err = eachRow(db, `INSERT INTO web_secrets(origin, username, nonce, ciphertext, created_at, updated_at) VALUES('https://a.example', ?, ?, ?, 5, 5)`, nil, user, nonce, text)
			}
			if err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if m, err := st.ExportSecrets(ctx); err != nil || len(m) != 1 {
		t.Errorf("%d secrets go to other machines, %v", len(m), err)
	}
	for range 2 {
		if c, ok, err := st.WebSecretGet(ctx, "https://a.example", "one"); err != nil || !ok || c.Password != "secret of one" || c.CreatedAt != 5 {
			t.Fatal("the password is gone:", ok, err)
		}
	}
	if _, ok, _ := st.Secret(ctx, oldVaultKey); ok {
		t.Error("the old key is still there")
	}
	if all, err := st.WebLoginList(ctx); err != nil || len(all) != 2 {
		t.Error("one that can't be read must stay:", len(all), err)
	}
	if got, err := st.MergeSecrets(ctx, map[string]SecretCopy{oldVaultKey: {Value: hex.EncodeToString(other)}}, "image"); err != nil || len(got) != 0 {
		t.Error("a key of another machine came in:", got, err)
	}
	raw, _ := fs.ReadFile(vol, File)
	if bytes.Contains(raw, []byte(hex.EncodeToString(old))) {
		t.Error("the file still has the old key")
	}
	if err := st.tx(ctx, false, func(db *sqlite3.Conn) error {
		keys, good, err := vaultKeys(db)
		if len(keys) != 1 || !good {
			t.Errorf("%d keys, good: %v", len(keys), good)
		} else if osvault.Kind() != osvault.None && bytes.Contains(raw, keys[0].key) {
			t.Error("the file shows the key")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

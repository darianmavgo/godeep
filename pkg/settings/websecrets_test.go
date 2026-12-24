package settings

import (
	"context"
	"testing"

	"godeep/fs/memfs"
)

func TestWebSecrets(t *testing.T) {
	ctx := context.Background()
	st := Open(memfs.New("GODEEPDATA"))
	for _, s := range [][3]string{{"https://a.example/login", "one", "first"}, {"https://a.example", "one", "second"}, {"https://b.example", "two", "other"}} {
		if err := st.WebSecretSet(ctx, s[0], s[1], s[2]); err != nil {
			t.Fatal(err)
		}
	}
	l, err := st.WebSecretList(ctx, "https://a.example/elsewhere")
	if err != nil || len(l) != 1 || l[0].Username != "one" {
		t.Fatalf("list: %+v, %v", l, err)
	}
	c, ok, err := st.WebSecretGet(ctx, "a.example", "one")
	if err != nil || !ok || c.Password != "second" {
		t.Fatalf("found %v, %v", ok, err)
	}
	if l, err := st.WebSecretList(ctx, "https://c.example"); err != nil || len(l) != 0 {
		t.Fatalf("of a site without one: %+v, %v", l, err)
	}
}

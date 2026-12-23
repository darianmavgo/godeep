package settings

import (
	"context"
	"testing"
	"time"

	"godeep/fs/hostdir"
)

func TestSecrets(t *testing.T) {
	ctx := context.Background()
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	st := Open(vol)
	if _, ok, err := st.Secret(ctx, "ANTHROPIC_API_KEY"); err != nil || ok {
		t.Fatalf("empty: ok=%v err=%v", ok, err)
	}
	if err := st.PutSecret(ctx, "ANTHROPIC_API_KEY", "sk-test", "secrets set"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := st.Secret(ctx, "ANTHROPIC_API_KEY"); err != nil || !ok || v != "sk-test" {
		t.Fatalf("got %q %v %v", v, ok, err)
	}
	list, err := st.SecretList(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "ANTHROPIC_API_KEY" || list[0].Source != "secrets set" {
		t.Fatalf("list %+v %v", list, err)
	}
	// The view has no value column.
	res, err := st.Query(ctx, "SELECT * FROM secrets", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range res.Columns {
		if c == "value" {
			t.Fatal("the secrets view shows values")
		}
	}
	for _, row := range res.Rows {
		for _, cell := range row {
			if cell == "sk-test" {
				t.Fatal("the secrets view shows a value")
			}
		}
	}
	if err := st.DeleteSecret(ctx, "ANTHROPIC_API_KEY"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.Secret(ctx, "ANTHROPIC_API_KEY"); ok {
		t.Fatal("still there after DeleteSecret")
	}
}

// Newer wins: an older copy never replaces a secret changed since.
func TestMergeSecrets(t *testing.T) {
	ctx := context.Background()
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	st := Open(vol)
	old := time.Now().Add(-time.Hour)
	got, err := st.MergeSecrets(ctx, map[string]SecretCopy{"XAI_API_KEY": {Value: "a", Source: "env on dev", Updated: old}}, "image")
	if err != nil || len(got) != 1 {
		t.Fatalf("first merge %v %v", got, err)
	}
	if v, _, _ := st.Secret(ctx, "XAI_API_KEY"); v != "a" {
		t.Fatalf("got %q", v)
	}
	if l, _ := st.SecretList(ctx); l[0].Source != "env on dev (image)" {
		t.Fatalf("source %q", l[0].Source)
	}
	if err := st.PutSecret(ctx, "XAI_API_KEY", "b", "secrets set"); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.MergeSecrets(ctx, map[string]SecretCopy{"XAI_API_KEY": {Value: "a", Updated: old}}, "image"); len(got) != 0 {
		t.Fatalf("older copy replaced a newer secret: %v", got)
	}
	if got, _ := st.MergeSecrets(ctx, map[string]SecretCopy{"XAI_API_KEY": {Value: "c", Updated: time.Now().Add(time.Hour)}}, "image"); len(got) != 1 {
		t.Fatal("newer copy not stored")
	}
	exp, err := st.ExportSecrets(ctx)
	if err != nil || exp["XAI_API_KEY"].Value != "c" {
		t.Fatalf("export %+v %v", exp, err)
	}
}

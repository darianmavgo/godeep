package settings

import (
	"testing"
	"time"

	"godeep/fs/memfs"
)

func TestWebSiteSettings(t *testing.T) {
	st, ctx := Open(memfs.New("GODEEPDATA")), t.Context()
	if got, err := st.WebSiteSettings(ctx); err != nil || len(got) != 0 {
		t.Fatalf("of no database: %v %v", got, err)
	}
	at := time.Unix(1_700_000_000, 0)
	for _, w := range []WebSiteSetting{
		{"https://a.test", "local-network", "", 1, at}, {"https://a.test", "local-network", "allow", 1, at},
		{"https://a.test", "camera", "block", 0, at}, {"https://b.test", "camera", "allow", 0, at}, {"https://b.test", "camera", "", 0, at},
	} {
		if err := st.WebSiteSettingPut(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.WebSiteSettings(ctx)
	if err != nil || len(got) != 2 || got[0] != (WebSiteSetting{"https://a.test", "camera", "block", 0, at}) || got[1] != (WebSiteSetting{"https://a.test", "local-network", "allow", 1, at}) {
		t.Errorf("%+v %v", got, err)
	}
}

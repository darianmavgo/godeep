package youtube

import (
	"strings"
	"testing"
	"time"
)

func TestParseAccountMenuAndDisplayLabel(t *testing.T) {
	sample := []byte(`{
		"actions": [{
			"openPopupAction": {
				"popup": {
					"multiPageMenuRenderer": {
						"header": {
							"activeAccountHeaderRenderer": {
								"accountName": {"simpleText": "Darian Hickman"},
								"channelHandle": {"simpleText": "@darian"},
								"email": {"simpleText": "darian@example.com"},
								"accountPhoto": {"thumbnails": [{"url": "https://yt3.ggpht.com/avatar.jpg"}]}
							}
						}
					}
				}
			}
		}]
	}`)
	got := ParseAccountMenu(sample)
	if !got.SignedIn {
		t.Fatalf("SignedIn = false, want true")
	}
	if got.Name != "Darian Hickman" || got.Handle != "@darian" || got.Email != "darian@example.com" {
		t.Fatalf("got %+v", got)
	}
	if got.AvatarURL != "https://yt3.ggpht.com/avatar.jpg" {
		t.Fatalf("AvatarURL = %q", got.AvatarURL)
	}
	if label := got.DisplayLabel(); label != "Darian Hickman (@darian)" {
		t.Fatalf("DisplayLabel = %q", label)
	}
	html := RenderBrowseHTMLWithAccount("", nil, got)
	if !strings.Contains(html, "Darian Hickman (@darian)") {
		t.Errorf("rendered HTML missing account label")
	}
	if !strings.Contains(html, "https://yt3.ggpht.com/avatar.jpg") {
		t.Errorf("rendered HTML missing avatar URL")
	}
}

func TestSAPISIDHash(t *testing.T) {
	got := SAPISIDHash("test-sapisid", "https://www.youtube.com", time.Unix(1700000000, 0))
	if !strings.HasPrefix(got, "SAPISIDHASH 1700000000_") || len(got) != len("SAPISIDHASH 1700000000_")+40 {
		t.Fatalf("unexpected SAPISIDHash = %q", got)
	}
}

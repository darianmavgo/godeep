package content

import "testing"

func TestSecurityLeads(t *testing.T) {
	p := &Page{URL: "https://a.test/"}
	for _, c := range []struct{ to, says string }{
		{"https://b.test/", ""},
		{"mailto:a@b.test", "Failed to launch 'mailto:a@b.test' because the scheme does not have a registered handler."},
		{"steam://run/1", "Failed to launch 'steam://run/1' because the scheme does not have a registered handler."},
		{"data:text/html,x", "Not allowed to navigate top frame to data URL: data:text/html,x"},
		{"file:///etc/passwd", "Not allowed to load local resource: file:///etc/passwd"},
		{"chrome://settings", "Not allowed to load local resource: chrome://settings"},
	} {
		p.Console = nil
		ok, says := p.Leads(c.to), ""
		if len(p.Console) > 0 {
			says = p.Console[0].Text
		}
		if ok != (c.says == "") || says != c.says {
			t.Errorf("%s: %v, %q", c.to, ok, says)
		}
	}
}

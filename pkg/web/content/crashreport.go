package content

import "encoding/json"

// CrashReport is what p's scripts have put into window.crashReport, by names and values.
func (p *Page) CrashReport() (l [][2]string) {
	if p.Runtime == nil {
		return nil
	}
	v, _ := p.Runtime.Call("__crashReport")
	text, _ := v.(string)
	_ = json.Unmarshal([]byte(text), &l)
	return l
}

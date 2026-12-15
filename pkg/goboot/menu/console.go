package menu

import "strings"

// VisibleConsole is an Omarchy command line that prints on the panel.
// quiet, splash and loglevel hide kernel messages, and this Mac's device
// tree sends stdout to a serial port the panel does not show. Root, LUKS
// and the rest of the line are kept. GoDeep has no command line and is
// not passed through here.
func VisibleConsole(args string) string {
	var out []string
	for _, tok := range strings.Fields(args) {
		switch tok {
		case "quiet", "splash", "console=tty0":
			continue
		}
		if strings.HasPrefix(tok, "loglevel=") {
			continue
		}
		out = append(out, tok)
	}
	out = append(out, "console=tty0", "loglevel=7")
	return strings.Join(out, " ")
}

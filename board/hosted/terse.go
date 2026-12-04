//go:build !godeep

package hosted

import "strings"

// SplitTerse splits one line of nmcli's terse output (-t) into its fields:
// fields are separated by ':', and a ':' or '\' inside a field is escaped
// with '\'.
func SplitTerse(line string) []string {
	var fields []string
	var cur strings.Builder
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\\' && i+1 < len(line):
			i++
			cur.WriteByte(line[i])
		case c == ':':
			fields = append(fields, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	return append(fields, cur.String())
}

// UnescapeTerse is one terse value (nmcli -g, which escapes ':' and '\'
// too) as it really is.
func UnescapeTerse(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) {
			i++
		}
		b.WriteByte(v[i])
	}
	return b.String()
}

package fdt

import "strings"

// HasArg reports whether word is one of the space-separated words of
// bootargs (/chosen/bootargs): godeep.smp, godeep.nodesktop...
func HasArg(bootargs, word string) bool {
	for _, a := range strings.Fields(bootargs) {
		if a == word {
			return true
		}
	}
	return false
}

// ArgValue returns the value of key=VALUE from space-separated bootargs, or "".
func ArgValue(bootargs, key string) string {
	prefix := key + "="
	for _, a := range strings.Fields(bootargs) {
		if strings.HasPrefix(a, prefix) {
			return a[len(prefix):]
		}
	}
	return ""
}

// Bootargs is /chosen/bootargs of the tree under root, "" if none.
func Bootargs(root *Node) string {
	if root == nil {
		return ""
	}
	ch := root.Find("/chosen")
	if ch == nil {
		return ""
	}
	return strings.Join(ch.Strings("bootargs"), " ")
}

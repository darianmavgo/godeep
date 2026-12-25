package dom

import "strings"

// Attributes are kept by their name, and the prefix of that tells the namespace. A
// script can also make one in a namespace that its name doesn't show, such as
// "onclick" in "urn:x", which is no event handler. SpaceKey is the key of that
// in Attr. No name in markup can have a NUL.
func SpaceKey(space, name string) string { return "\x00" + space + "\x00" + name }

// SplitKey returns the namespace and name of an attribute with such a key; ok is
// false for another, and name is key then.
func SplitKey(key string) (space, name string, ok bool) {
	if key == "" || key[0] != 0 {
		return "", key, false
	}
	space, name, _ = strings.Cut(key[1:], "\x00")
	return space, name, true
}

// attrLabel is the name under which markup has the attribute with a key.
func attrLabel(key string) string {
	_, name, _ := SplitKey(key)
	return name
}

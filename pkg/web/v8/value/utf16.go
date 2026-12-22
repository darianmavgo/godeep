package value

import "unicode/utf16"

// IsASCII reports whether s consists exclusively of ASCII bytes (< 0x80).
func IsASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// UTF16Len returns the JavaScript string length (number of UTF-16 code units).
func UTF16Len(s string) int {
	if IsASCII(s) {
		return len(s)
	}
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// UTF16CharCodeAt returns the UTF-16 code unit at index idx.
func UTF16CharCodeAt(s string, idx int) (uint16, bool) {
	if idx < 0 {
		return 0, false
	}
	if IsASCII(s) {
		if idx >= len(s) {
			return 0, false
		}
		return uint16(s[idx]), true
	}
	u := utf16.Encode([]rune(s))
	if idx >= len(u) {
		return 0, false
	}
	return u[idx], true
}

// UTF16CharAt returns the single UTF-16 code unit string at index idx.
func UTF16CharAt(s string, idx int) (string, bool) {
	if idx < 0 {
		return "", false
	}
	if IsASCII(s) {
		if idx >= len(s) {
			return "", false
		}
		return s[idx : idx+1], true
	}
	u := utf16.Encode([]rune(s))
	if idx >= len(u) {
		return "", false
	}
	return string(utf16.Decode(u[idx : idx+1])), true
}

// UTF16Slice slices s by UTF-16 code unit indices [start:end].
func UTF16Slice(s string, start, end int) string {
	if end <= start {
		return ""
	}
	if IsASCII(s) {
		if start < 0 {
			start = 0
		}
		if end > len(s) {
			end = len(s)
		}
		if end <= start {
			return ""
		}
		return s[start:end]
	}
	u := utf16.Encode([]rune(s))
	if start < 0 {
		start = 0
	}
	if end > len(u) {
		end = len(u)
	}
	if end <= start {
		return ""
	}
	return string(utf16.Decode(u[start:end]))
}

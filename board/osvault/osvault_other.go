//go:build !windows

package osvault

// GoDeep has nothing yet that binds a key to the machine (the M1's Secure
// Enclave has no driver), and macOS' Keychain and Linux' Secret Service aren't
// asked yet.
const kind = None

func wrap(key []byte) ([]byte, error)       { return append([]byte(nil), key...), nil }
func unwrap(wrapped []byte) ([]byte, error) { return append([]byte(nil), wrapped...), nil }

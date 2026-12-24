// Package osvault has the operating system encrypt a key so that only the same
// person on the same machine gets it back, where there is such a thing.
package osvault

import "errors"

// ErrOther is for a key that was wrapped elsewhere, or by a system that this
// program doesn't run on.
var ErrOther = errors.New("osvault: the key belongs to another person or machine")

// None is the Kind of systems without such a thing: a key is kept as it is.
const None = "none"

// Kind is what Wrap uses here.
func Kind() string { return kind }

// Wrap encrypts key.
func Wrap(key []byte) ([]byte, error) { return wrap(key) }

// Unwrap gives back a key that Wrap encrypted where Kind was of.
func Unwrap(of string, wrapped []byte) ([]byte, error) {
	if of == None {
		return append([]byte(nil), wrapped...), nil
	}
	if of == kind {
		return unwrap(wrapped)
	}
	return nil, ErrOther
}

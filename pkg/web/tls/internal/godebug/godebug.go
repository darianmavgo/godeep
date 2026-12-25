// Package godebug stands where Go's internal/godebug does: every setting has
// its default, so that nothing in the environment weakens a page's TLS.
package godebug

type Setting struct{}

func New(string) *Setting       { return &Setting{} }
func (*Setting) Value() string  { return "" }
func (*Setting) IncNonDefault() {}

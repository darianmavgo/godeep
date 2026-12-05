//go:build godeep

package tailscale

func newBackend() (backend, error) {
	return nil, ErrUnsupported
}

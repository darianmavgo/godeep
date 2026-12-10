//go:build godeep

package sh

// hostSecrets: bare metal has no host environment to import from.
func hostSecrets() (map[string]string, string) { return nil, "" }

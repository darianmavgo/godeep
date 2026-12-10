//go:build !godeep

package sh

import "os"

// hostSecrets is the known secrets in the host's environment.
func hostSecrets() (map[string]string, string) {
	name, _ := os.Hostname()
	return hostEnvSecrets(), "env on " + name
}

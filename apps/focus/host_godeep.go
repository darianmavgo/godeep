//go:build godeep

package focus

import "context"

// SyncHost has nothing to write on bare metal: the network stack is the
// only network, and Guard is what refuses the names.
func SyncHost(context.Context, Policy) (string, error) { return "", nil }

// HostNote is what `focus` prints where a hosted build prints the hosts file.
func HostNote() string { return "enforced in the network stack" }

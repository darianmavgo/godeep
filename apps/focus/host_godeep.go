//go:build godeep

package focus

import (
	"context"
	"errors"
)

// SyncHost has nothing to write on bare metal: the network stack is the
// only network, and Guard is what refuses the names.
func SyncHost(context.Context, Policy) (string, error) { return "", nil }

// HostNote is what `focus` prints where a hosted build prints the hosts file.
func HostNote() string { return "enforced in the network stack" }

// HostsFile and PlanHosts: on godeep the block lives in the network
// stack; there is no system hosts file to plan.
type HostsFile struct {
	Path    string
	Want    string
	InSync  bool
	Names   []string
	Cleared string
}

func PlanHosts(Policy) (HostsFile, error) {
	return HostsFile{}, errors.New("focus: no system hosts file on godeep")
}

// PlanFirewall: godeep's own network stack enforces address blocks.
func PlanFirewall(context.Context, Policy) (addrs, exempt []string) { return nil, nil }

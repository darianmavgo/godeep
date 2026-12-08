//go:build godeep

package focus

import (
	"context"
	"errors"

	"godeep/pkg/settings"
)

func defaultHostsPath() string { return "" }

// SyncHost has nothing to write on bare metal: the network stack is the
// only network, and Guard is what refuses the names.
func SyncHost(context.Context, Policy) (string, error) { return "", nil }

// SyncHostStore matches the host-side store-aware helper on godeep native.
func SyncHostStore(context.Context, *settings.Store, Policy) (string, error) { return "", nil }

// HostNote is what `focus` prints where a hosted build prints the hosts file.
func HostNote() string { return "enforced in the network stack" }

// HostNoteStore matches the host-side store-aware helper on godeep native.
func HostNoteStore(context.Context, *settings.Store) string { return HostNote() }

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

// PlanHostsStore matches the host-side store-aware helper on godeep native.
func PlanHostsStore(context.Context, *settings.Store, Policy) (HostsFile, error) {
	return PlanHosts(Policy{})
}

// PlanFirewall: godeep's own network stack enforces address blocks.
func PlanFirewall(context.Context, Policy) (addrs, exempt []string) { return nil, nil }

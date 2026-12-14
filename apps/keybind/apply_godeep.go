//go:build godeep

package keybind

import "context"

func defaultApplyTarget() string { return TargetGoDeep }

// HostStatusNote reports bare-metal status: GoDeep is the OS here.
func HostStatusNote() string {
	return "GoDeep bare-metal OS (active profile applies live to GoDeep desktop)"
}

// ApplyHost on bare metal explains that GoDeep is the OS itself.
func ApplyHost(_ context.Context, p Profile) (HostApplyResult, error) {
	return HostApplyResult{
		Applied: true,
		Summary: "godeep bare metal: GoDeep is the host OS here; profile " + p.Name + " is live in GoDeep desktop",
	}, nil
}

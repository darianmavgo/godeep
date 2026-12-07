package sh

import (
	"context"
	"sort"

	"godeep/kernel/dev"
)

// BuiltinInfo describes one registered shell builtin for host UI discovery.
type BuiltinInfo struct {
	Name  string
	Usage string
}

// Builtins returns all registered shell builtins sorted by name.
func Builtins() []BuiltinInfo {
	out := make([]BuiltinInfo, 0, len(builtins))
	for name, b := range builtins {
		out = append(out, BuiltinInfo{Name: name, Usage: b.usage})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Features returns the board's optional runtime features for host UI discovery.
func Features(env Env) []dev.Feature {
	return boardFeatures(env)
}

// CompleteLine runs shell Tab-completion on before using cwd (default "/").
func CompleteLine(ctx context.Context, env Env, cwd, before string) (int, []string) {
	e := env
	if cwd != "" {
		e.Cwd = cwd
	}
	return (completer{env: e}).Complete(ctx, before)
}

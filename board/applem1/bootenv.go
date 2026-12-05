package applem1

import "strings"

// bootEnv is the runtime's environment from the boot arguments (godeep.Env):
// each NAME=VALUE whose NAME is an environment variable's (capitals,
// digits, underscores, not starting with a digit), as Linux hands unknown
// NAME=VALUE arguments to init. So `GODEBUG=gctrace=1` or
// `GOTRACEBACK=system` among the bootargs works as on any other OS.
func bootEnv(bootargs string) []string {
	var env []string
	for _, a := range strings.Fields(bootargs) {
		name, _, ok := strings.Cut(a, "=")
		if ok && envName(name) {
			env = append(env, a)
		}
	}
	return env
}

func envName(s string) bool {
	if s == "" || s[0] >= '0' && s[0] <= '9' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

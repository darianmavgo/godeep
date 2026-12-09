package sh

import "testing"

func TestShellEnvVar(t *testing.T) {
	t.Setenv("GODEEP_GH_TEST", "process")
	if got := shellEnvVar(Env{}, "GODEEP_GH_TEST"); got != "process" {
		t.Fatalf("process env: %q", got)
	}
	env := Env{EnvVars: []string{"GODEEP_GH_TEST=first", "OTHER=x", "GODEEP_GH_TEST=last"}}
	if got := shellEnvVar(env, "GODEEP_GH_TEST"); got != "last" {
		t.Fatalf("command env (last wins): %q", got)
	}
	if got := shellEnvVar(Env{EnvVars: []string{"GODEEP_GH_TEST="}}, "GODEEP_GH_TEST"); got != "process" {
		t.Fatalf("empty command value should fall through: %q", got)
	}
}

package mode

import "testing"

func TestOnThisComputer(t *testing.T) {
	m, err := Builtin().Mode(Default, "windows")
	if err != nil {
		t.Fatal(err)
	}
	const gb = 1 << 30
	for _, tc := range []struct {
		key  string
		on   Computer
		want string
	}{
		{"navigator.device_memory", Computer{}, "8"},
		{"navigator.device_memory", Computer{Memory: 1 * gb}, "2"},
		{"navigator.device_memory", Computer{Memory: 6 * gb}, "4"}, // as far from 4 as from 8
		{"navigator.device_memory", Computer{Memory: 6*gb + 1<<20}, "8"},
		{"navigator.device_memory", Computer{Memory: 16*gb - 300<<20}, "16"},
		{"navigator.device_memory", Computer{Memory: 128 * gb}, "32"},
		{"client_hints.platform_version", Computer{}, "19.0.0"},
		{"client_hints.platform_version", Computer{System: "15.0.0"}, "15.0.0"},
		{"storage.quota_bytes", Computer{Disk: 500 * gb}, "10737418240"},
		{"storage.quota_bytes", Computer{Disk: 3*gb + 1}, "4294967296"},
	} {
		if got := m.On(tc.on).Get(tc.key); got != tc.want {
			t.Errorf("%s on %+v: %q, want %q", tc.key, tc.on, got, tc.want)
		}
	}
	// A value that somebody chose isn't asked for.
	if got := m.With("navigator.device_memory", "4").On(Computer{Memory: 16 * gb}).Get("navigator.device_memory"); got != "4" {
		t.Errorf("chosen 4, got %q", got)
	}
}

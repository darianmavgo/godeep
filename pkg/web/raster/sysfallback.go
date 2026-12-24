//go:build windows || darwin

package skia

import "os"

// addFallbacks puts the system's fonts before the other fallbacks. Each is
// the file of the regular font and that of the bold one ("" for the same).
// They are only read once a page has a character for them.
func addFallbacks(files ...[2]string) {
	var add []*fallback
	for _, f := range files {
		add = append(add, &fallback{load: func(bold bool) ([]byte, error) {
			name := f[0]
			if bold && f[1] != "" {
				name = f[1]
			}
			return os.ReadFile(name)
		}})
	}
	fallbacks = append(add, fallbacks...)
}

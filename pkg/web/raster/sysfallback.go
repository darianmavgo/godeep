//go:build windows || darwin

package skia

import (
	"os"

	"golang.org/x/image/font/opentype"
)

// addFallbacks puts the system's fonts before the other fallbacks. Each is
// the file of the regular font and that of the bold one ("" for the same).
// They are only read once a page has a character for them.
func addFallbacks(files ...[2]string) {
	var add []*fallback
	for _, f := range files {
		add = append(add, &fallback{load: func(bold bool) (*opentype.Font, error) {
			name := f[0]
			if bold && f[1] != "" {
				name = f[1]
			}
			b, err := os.ReadFile(name)
			if err != nil {
				return nil, err
			}
			c, err := opentype.ParseCollection(b) // also takes a single font
			if err != nil {
				return nil, err
			}
			return c.Font(0)
		}})
	}
	fallbacks = append(add, fallbacks...)
}

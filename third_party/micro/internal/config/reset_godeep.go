package config

// ResetForRun clears what micro's start-up adds to (bindings and settings
// marks); godeep runs micro many times in one address space.
func ResetForRun() {
	Bindings = map[string]map[string]string{
		"command":  make(map[string]string),
		"buffer":   make(map[string]string),
		"terminal": make(map[string]string),
	}
	ModifiedSettings = make(map[string]bool)
	VolatileSettings = make(map[string]bool)
}

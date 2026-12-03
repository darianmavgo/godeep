package action

// ResetForRun clears the key bindings micro builds at package init and
// adds to on every start. godeep runs micro many times in one address
// space, so each run starts from empty trees.
func ResetForRun() {
	BufBindings = NewKeyTree()
	InfoBindings = NewKeyTree()
	InfoBufBindings = NewKeyTree()
}

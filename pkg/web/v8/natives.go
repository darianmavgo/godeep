package v8

// EndNatives notes that all globals there are now are the browser's, and that a page's
// scripts make the others.
func (iso *Isolate) EndNatives() { iso.natives = iso.global.Shape.Count() }

// Natives are the names of the browser's globals, those that the page has replaced too.
func (iso *Isolate) Natives() []string {
	n, l := iso.natives, iso.global.OwnKeys(true)
	symbols := iso.global.Shape.Count() - len(l) // which are among those counted
	return l[:max(0, min(n-symbols, len(l)))]
}

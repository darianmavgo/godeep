package expctxkeys

// PlacesKey is a context.Context key: a module that is compiled with it knows where in
// its binary the calls and traps of its functions are (godeep).
type PlacesKey struct{}

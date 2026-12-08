//go:build linux && !godeep

package hosted

func setNoSigPipe(int) error { return nil }

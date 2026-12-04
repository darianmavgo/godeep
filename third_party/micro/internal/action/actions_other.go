//go:build plan9 || nacl || windows || godeep || aix || js || wasip1

package action

func (*BufPane) Suspend() bool {
	InfoBar.Error("Suspend is only supported on BSD/Linux")
	return false
}

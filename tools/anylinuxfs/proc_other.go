//go:build !unix

package anylinuxfs

import "syscall"

func detachSysProcAttr() *syscall.SysProcAttr {
	return nil
}

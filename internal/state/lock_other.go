//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd)

package state

import "os"

func tryLock(*os.File) (bool, error) { return false, ErrLockUnsupported }

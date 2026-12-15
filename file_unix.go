//go:build unix

package zipstream

import (
	"os"
	"syscall"
)

const regularOpenFlags = os.O_RDONLY | syscall.O_NONBLOCK | syscall.O_CLOEXEC | syscall.O_NOFOLLOW

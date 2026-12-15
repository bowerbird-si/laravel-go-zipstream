//go:build !unix

package zipstream

import "os"

const regularOpenFlags = os.O_RDONLY

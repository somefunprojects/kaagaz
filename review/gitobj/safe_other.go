//go:build !unix

package gitobj

import "os"

const openFlags = os.O_RDONLY

const openFlagsFollow = os.O_RDONLY

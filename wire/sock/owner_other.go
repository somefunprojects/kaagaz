//go:build !unix

package sock

import "os"

func checkOwner(os.FileInfo) error { return nil }

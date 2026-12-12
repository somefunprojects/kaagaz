//go:build gc && (arm64 || amd64)

package goid

import "unsafe"

const asmGetg = true

// getg is the calling goroutine's runtime record (getg_*.s).
func getg() unsafe.Pointer

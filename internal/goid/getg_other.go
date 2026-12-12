//go:build !gc || !(arm64 || amd64)

package goid

import "unsafe"

const asmGetg = false

func getg() unsafe.Pointer { return nil }

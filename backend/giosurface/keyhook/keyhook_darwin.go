//go:build darwin && !ios

package keyhook

/*
#cgo CFLAGS: -Werror -Wno-deprecated-declarations -fobjc-arc -x objective-c
#cgo LDFLAGS: -framework AppKit

#include <stdint.h>

void keyhookInstall(void);
void keyhookRemove(void);
unsigned long keyhookSwallowedUps(void);
*/
import "C"

import (
	"sync/atomic"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

var current atomic.Pointer[Func]

// Install makes fn the process-wide key hook, replacing any earlier one. It
// may be called from any goroutine, before or after the application loop
// starts. The returned function takes fn away; the monitor stays (it also
// hands Cmd key-ups to Gio views: keyhook_darwin.m).
func Install(fn Func) (remove func()) {
	current.Store(&fn)
	C.keyhookInstall()
	return func() {
		current.Store(nil)
		C.keyhookRemove()
	}
}

// SwallowedKeyUps reports how many key-ups the hook has dropped because their
// key-down was consumed. For tests.
func SwallowedKeyUps() uint64 { return uint64(C.keyhookSwallowedUps()) }

const (
	nsCapsLock = 1 << 16
	nsShift    = 1 << 17
	nsControl  = 1 << 18
	nsOption   = 1 << 19
	nsCommand  = 1 << 20
	nsFunction = 1 << 23
)

//export keyhookGoKeyDown
func keyhookGoKeyDown(code C.ushort, flags C.ulong, repeat C.int, chars *C.char, composing C.int, responder C.uintptr_t) C.int {
	return C.int(keyDown(uint16(code), uint64(flags), repeat != 0, C.GoString(chars), composing != 0, uintptr(responder)))
}

// dead: the key hook stopped on a panic (R100, front's ruling: a shared
// service that panics is marked dead for the process, report and run).
// Every key then goes where AppKit sends it, as with no hook installed: the
// host's and the views' keys work, the hook's routing is absent.
var dead atomic.Bool

// Revive starts the hook again after it stopped on a panic: a new view
// (a new editor) does, never the hook by itself.
func Revive() { dead.Store(false) }

// keyDown is the hook's decision on one key-down: 0 AppKit's way, 1
// consumed, 2 to the host. A panic in it (the installed Func, this code)
// stops the hook for the process and leaves the key to AppKit.
func keyDown(code uint16, flags uint64, repeat bool, chars string, composing bool, responder uintptr) (out int) {
	if dead.Load() {
		return 0
	}
	defer safego.Catch("keyhook: a key-down (a callback from the main thread)", func(what string, r any, stack []byte) {
		out = 0
		if dead.CompareAndSwap(false, true) {
			safego.ServiceDown("the key hook", what, r, stack)
		}
	}) // R100: never into the host's run loop
	fn := current.Load()
	if fn == nil {
		return 0
	}
	var m Mods
	for _, p := range []struct {
		ns  uint64
		mod Mods
	}{{nsShift, Shift}, {nsControl, Ctrl}, {nsOption, Option}, {nsCommand, Cmd}, {nsCapsLock, CapsLock}, {nsFunction, Fn}} {
		if flags&p.ns != 0 {
			m |= p.mod
		}
	}
	k := Key{Code: code, Mods: m, Repeat: repeat, Chars: chars, Composing: composing, Responder: responder}
	d := (*fn)(k)
	if k.Composing { // rule 5: an open composition keeps every key
		return 0
	}
	switch d {
	case Consume:
		return 1
	case ToHost:
		return 2
	}
	return 0
}

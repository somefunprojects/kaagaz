package giosurface

import (
	"reflect"
	"sync"
	"unsafe"

	"gioui.org/app"
)

// Gio's unexported Window state that the X11 view reads (view_linux.go,
// x11Ended): Window.driver (an interface, nil once the driver has let go of
// the window) and Window.coalesced.destroy (a *DestroyEvent, the end Gio has
// queued). Written for Gio v0.10.3. The fields live in Gio's portable
// window.go, so the check, and its test (gio_internals_test.go), run on
// every platform: a Gio upgrade that changes them fails the default suite,
// and an X11 view made with it ends with ErrGioInternals instead of
// misreading Gio's state.

// gioWindowFields reports ErrGioInternals when Gio's Window does not have
// the fields gioQueuedDestroy reads, with the types it reads them as.
var gioWindowFields = sync.OnceValue(func() error { return windowFields(reflect.TypeOf(app.Window{})) })

func windowFields(t reflect.Type) error {
	drv, ok := t.FieldByName("driver")
	if !ok || drv.Type.Kind() != reflect.Interface {
		return ErrGioInternals
	}
	co, ok := t.FieldByName("coalesced")
	if !ok || co.Type.Kind() != reflect.Struct {
		return ErrGioInternals
	}
	d, ok := co.Type.FieldByName("destroy")
	if !ok || d.Type != reflect.TypeOf((*app.DestroyEvent)(nil)) {
		return ErrGioInternals
	}
	return nil
}

// gioQueuedDestroy: the DestroyEvent Gio has queued for w once its driver
// has let go of the window (nil while the driver is there or nothing is
// queued), or ErrGioInternals. Only on the goroutine that calls w.Event,
// which writes both fields.
func gioQueuedDestroy(w *app.Window) (*app.DestroyEvent, error) {
	if err := gioWindowFields(); err != nil {
		return nil, err
	}
	v := reflect.ValueOf(w).Elem()
	if !v.FieldByName("driver").IsNil() {
		return nil, nil
	}
	d := v.FieldByName("coalesced").FieldByName("destroy")
	p := reflect.NewAt(d.Type(), unsafe.Pointer(d.UnsafeAddr())).Elem().Interface().(*app.DestroyEvent)
	if p == nil {
		return nil, nil
	}
	e := *p
	return &e, nil
}

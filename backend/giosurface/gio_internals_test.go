package giosurface

import (
	"errors"
	"reflect"
	"testing"
	"unsafe"

	"gioui.org/app"
)

// Gio's Window fields the X11 view reads (gio_internals.go). No display, any
// platform: a Gio upgrade that renames, retypes or drops them fails here.
func TestGioInternalsWindowFieldsPinned(t *testing.T) {
	if err := gioWindowFields(); err != nil {
		t.Fatalf("this Gio's Window has not the driver / coalesced.destroy fields x11Ended reads: %v (X11 views would end with ErrGioInternals)", err)
	}
	w := new(app.Window)
	if d, err := gioQueuedDestroy(w); d != nil || err != nil {
		t.Fatalf("a fresh window: queued %v, %v; want nothing", d, err)
	}
	want := errors.New("gpu gone")
	f := reflect.ValueOf(w).Elem().FieldByName("coalesced").FieldByName("destroy")
	reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().Set(reflect.ValueOf(&app.DestroyEvent{Err: want}))
	if d, err := gioQueuedDestroy(w); err != nil || d == nil || d.Err != want {
		t.Fatalf("queued %v, %v; want Gio's DestroyEvent with its error", d, err)
	}
}

// A Window of another shape is reported, not read.
func TestGioInternalsOtherShapeIsReported(t *testing.T) {
	type coNoDestroy struct{ other *app.DestroyEvent }
	type coWrongType struct{ destroy *int }
	type coOK struct{ destroy *app.DestroyEvent }
	for name, typ := range map[string]reflect.Type{
		"no driver": reflect.TypeOf(struct{ coalesced coOK }{}),
		"driver not iface": reflect.TypeOf(struct {
			driver    int
			coalesced coOK
		}{}),
		"no destroy": reflect.TypeOf(struct {
			driver    any
			coalesced coNoDestroy
		}{}),
		"destroy retyped": reflect.TypeOf(struct {
			driver    any
			coalesced coWrongType
		}{}),
	} {
		if err := windowFields(typ); err != ErrGioInternals {
			t.Errorf("%s: %v; want ErrGioInternals", name, err)
		}
	}
	if err := windowFields(reflect.TypeOf(struct {
		driver    any
		coalesced coOK
	}{})); err != nil {
		t.Errorf("the expected shape: %v", err)
	}
}

package fyneembed

import (
	"reflect"
	"unsafe"
)

// R45: a click gives the keyboard on button-down; no delayed tap may move
// it later.
//
// Fyne (GLFW driver) holds back the Tapped of a click on a DoubleTappable
// widget (Fyne's terminal, an entry) for DoubleTapDelay after the release,
// in case a second click comes, and delivers it then only if no press on
// another Fyne widget came in between (its window's mousePressed is still
// that widget). A press in the view is not Fyne's: it never sees it, so a
// person who clicks the terminal and then, within the delay, the view, got
// the keyboard in the view and then lost it to the terminal's late Tapped
// (keys, and an Enter, ran in the shell).
//
// So when the view takes the keyboard the pane tells Fyne's window what a
// press on one of its own widgets would: the earlier press is over
// (mousePressed nil, and the click count restarts, so a click back on the
// same widget within the delay is a new click, not a double one). The held
// Tapped then finds no press of its own and does nothing, whatever widget
// it belongs to. Fyne has no public call for this; the fields are set by
// reflection, on the main thread (Fyne's own), and a window without them
// (another driver, a Fyne that changed them) is left alone (ok false).
func endHeldPress(win any) (cleared, ok bool) {
	v := reflect.ValueOf(win)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return false, false
	}
	pressed := v.Elem().FieldByName("mousePressed")
	count := v.Elem().FieldByName("mouseClickCount")
	if !pressed.IsValid() || pressed.Kind() != reflect.Interface || !count.IsValid() || !count.CanInt() && !count.CanUint() {
		return false, false
	}
	if !pressed.CanAddr() || !count.CanAddr() {
		return false, false
	}
	cleared = !pressed.IsNil()
	settable(pressed).Set(reflect.Zero(pressed.Type()))
	settable(count).SetZero()
	return cleared, true
}

// settable is f (an addressable, unexported field) made writable.
func settable(f reflect.Value) reflect.Value {
	return reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
}

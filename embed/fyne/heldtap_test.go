package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

// fakeGLFWWindow has the fields of Fyne's GLFW window that endHeldPress
// sets (fyne v2.8.2 internal/driver/glfw window: mousePressed
// fyne.CanvasObject, mouseClickCount int).
type fakeGLFWWindow struct {
	mousePressed    fyne.CanvasObject
	mouseClickCount int
}

// R45: the view's press ends the press Fyne holds a Tapped for, so the
// Tapped (delivered DoubleTapDelay later only if mousePressed is still its
// widget) never comes; and a window without the fields is left alone.
func TestEndHeldPress(t *testing.T) {
	w := &fakeGLFWWindow{mousePressed: widget.NewLabel("terminal"), mouseClickCount: 1}
	cleared, ok := endHeldPress(w)
	if !ok || !cleared || w.mousePressed != nil || w.mouseClickCount != 0 {
		t.Fatalf("held press not ended: cleared %v ok %v pressed %v count %d", cleared, ok, w.mousePressed, w.mouseClickCount)
	}
	if cleared, ok := endHeldPress(w); !ok || cleared {
		t.Fatalf("nothing held: cleared %v ok %v", cleared, ok)
	}
	if _, ok := endHeldPress(&struct{ x int }{}); ok {
		t.Fatal("a window without the fields was written")
	}
	if _, ok := endHeldPress(nil); ok {
		t.Fatal("nil window")
	}
}

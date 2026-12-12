package main

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

// heldTap reads Fyne's private field by name: what it reports for a
// window shaped like the GLFW driver's, and that it says so when the
// field is not there (then the self-test waits the delay out).
func TestHeldTapReadsFynesField(t *testing.T) {
	type glfwLike struct {
		mouseLastClick fyne.CanvasObject
	}
	w := &glfwLike{}
	if held, ok := heldTap(w); held || !ok {
		t.Fatalf("no click: held %v ok %v", held, ok)
	}
	w.mouseLastClick = widget.NewLabel("x")
	if held, ok := heldTap(w); !held || !ok {
		t.Fatalf("click held: held %v ok %v", held, ok)
	}
	if _, ok := heldTap(&struct{ other int }{}); ok {
		t.Fatal("no such field: ok")
	}
	if _, ok := heldTap(nil); ok {
		t.Fatal("nil: ok")
	}
}

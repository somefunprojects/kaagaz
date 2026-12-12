package embed

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// An Open whose file is being read says so in the view's strip, as the
// person's own opens do; the note goes when the file is shown.
func TestOpenSaysOpeningWhileReading(t *testing.T) {
	st := &gatedReadStore{
		memStore: newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package b\n"}),
		slow:     "/mem/ws/b.go", release: make(chan struct{}),
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	msg := func() string {
		var m string
		r.sf.on(func(port.Client, port.Host) { m = r.ed.cl.ws.Load().Message() })
		return m
	}
	waitFor(t, "the opening note", func() bool { return strings.Contains(msg(), "opening b.go") })
	close(st.release)
	waitFor(t, "b.go shown", func() bool { return r.shown() == "b.go" })
	if m := msg(); strings.Contains(m, "opening") {
		t.Fatalf("message %q after b.go was shown", m)
	}
}

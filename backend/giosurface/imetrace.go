package giosurface

import (
	"fmt"
	"io"
	"strconv"
	"sync"

	"github.com/somefunprojects/kaagaz/port"
)

// The input-method trace (ruling R17).
//
// What the platform's input method does to an editor is a sequence of calls
// of port.TextInputClient, and the order and the arguments are Gio's and
// the operating system's business, not ours to guess: the editor's tests
// once modelled it by hand and left out that Gio follows every edit with a
// selection event. So the backend can write down the calls it really makes,
// with the answers it got, and the editor's tests replay such recordings
// (view/testdata/imetrace, view/ime_trace_test.go).
//
// A trace is lines of text:
//
//	ReplaceText 5 5 "k"            a call, arguments as the port has them
//	SetMarkedRange 5 6
//	SetSelection 6 6
//	Selection = 6 6                a question and its answer
//	Len = 12
//	TextForRange 0 12 = "aa\nbbk\ncc\n"
//	MarkedRange = 5 6 true
//	CaretGeom                      asked; the answer is geometry and not recorded
//	# anything                     a note: the Gio event a call came from, a frame
//
// Strings are Go-quoted. Set DT_IME_TRACE to a file name and the window
// appends the trace of the session to it: that is how a sequence nobody
// thought of (another input method, dictation, the accent popup) gets from
// a real machine into a test.

// imeTrace is a port.TextInputClient that passes every call on and writes
// it down.
type imeTrace struct {
	mu sync.Mutex
	w  io.Writer
	ti port.TextInputClient
}

func (r *imeTrace) line(format string, a ...any) {
	r.mu.Lock()
	fmt.Fprintf(r.w, format+"\n", a...)
	r.mu.Unlock()
}

// note writes a comment line; on a nil recorder it does nothing.
func (r *imeTrace) note(format string, a ...any) {
	if r != nil {
		r.line("# "+format, a...)
	}
}

func (r *imeTrace) Len() int {
	n := r.ti.Len()
	r.line("Len = %d", n)
	return n
}

func (r *imeTrace) TextForRange(s, t int) string {
	out := r.ti.TextForRange(s, t)
	r.line("TextForRange %d %d = %s", s, t, strconv.Quote(out))
	return out
}

func (r *imeTrace) Selection() (int, int) {
	a, b := r.ti.Selection()
	r.line("Selection = %d %d", a, b)
	return a, b
}

func (r *imeTrace) SetSelection(s, t int) {
	r.line("SetSelection %d %d", s, t)
	r.ti.SetSelection(s, t)
}

func (r *imeTrace) MarkedRange() (int, int, bool) {
	s, t, ok := r.ti.MarkedRange()
	r.line("MarkedRange = %d %d %t", s, t, ok)
	return s, t, ok
}

func (r *imeTrace) SetMarkedRange(s, t int) {
	r.line("SetMarkedRange %d %d", s, t)
	r.ti.SetMarkedRange(s, t)
}

func (r *imeTrace) ReplaceText(s, t int, text string) {
	r.line("ReplaceText %d %d %s", s, t, strconv.Quote(text))
	r.ti.ReplaceText(s, t, text)
}

func (r *imeTrace) CaretGeom() (port.CaretGeom, bool) {
	r.line("CaretGeom")
	return r.ti.CaretGeom()
}

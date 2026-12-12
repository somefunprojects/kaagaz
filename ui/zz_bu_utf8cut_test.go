package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// stopLines (ui/agentorder.go:686) checks whether an open modified buffer ends
// with '\n' via t.Slice(t.Len()-1, t.Len()), which panics when the last byte
// belongs to a multi-byte UTF-8 character.
func TestZZBUStopLinesTrailingMultiByte(t *testing.T) {
	r := newOrderRig(t)
	tab := r.w.tabs["other.txt"]
	if tab == nil {
		t.Fatal("other.txt not open")
	}
	snap := tab.doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{
		Start: 0,
		End:   snap.Text().Len(),
		Text:  "line one\nhello日",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tab.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	r.frames()
	if _, err := r.order("other.txt:1-2\n"); err != nil {
		t.Fatalf("order on modified buffer ending with multi-byte UTF-8 failed: %v", err)
	}
}

type smartQuoteLayer struct{ view.InputLayer }

func (l smartQuoteLayer) Text(text string, h view.LayerHost) {
	if text == "\"" {
		h.Exec("edit.insert", view.Args{Text: "“"})
		return
	}
	l.InputLayer.Text(text, h)
}

// typedBy (view/ime.go:190) slices e.text at [at, at+len(text)) without
// clipping to a UTF-8 rune boundary. When the input layer replaces a 1-byte
// keystroke with a multi-byte rune, at+len(text) splits that rune and panics.
func TestZZBUTypedByMultiByteReplacement(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "hello\n"}, "a.go", nil)
	s.frame()
	ed := w.FileEditor()
	ed.Input = smartQuoteLayer{ed.Input}

	ti := w.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(a, b, "\"")
	s.frame()

	if got := w.Text(); got != "“hello\n" {
		t.Fatalf("text = %q, want %q", got, "“hello\n")
	}
}

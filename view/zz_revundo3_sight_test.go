package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Reviewer (rev-undo3). Attacks on R52's promise "the person never has text
// undone out of sight": every case below has a last painted frame that does
// not show the target, and one cmd-Z must change nothing.

func rev3View(t *testing.T, text string, wrap bool) (*Document, *Editor, *textsurface.Surface, func()) {
	t.Helper()
	doc := NewDocument(text, buffer.Options{})
	t.Cleanup(doc.Close)
	ed := NewEditor(doc, port.FontSpec{Family: "Go Mono", Size: 14})
	ed.Wrap = wrap
	t.Cleanup(ed.Close)
	sf := textsurface.New(ed, textsurface.Options{Cols: 80, Rows: 20})
	now := time.Now().Add(time.Minute)
	frame := func() { now = now.Add(time.Second); sf.Frame(now) }
	sf.Send(port.FocusEvent{Focused: true})
	frame()
	return doc, ed, sf, frame
}

func rev3Lines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func rev3Agent(t *testing.T, doc *Document, start, end int, text string) {
	t.Helper()
	snap := doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: start, End: end, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

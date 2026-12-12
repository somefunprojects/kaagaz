package ui

import (
	"bytes"
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// A lone CR right before a CR LF is two of the file's lines; deleting a line
// next to them marks no untouched line in the gutter (the review's diff
// reads them the same way, reviewcomp crLines; the gutter does not yet: skipped by name).
func TestLoneCRBeforeCRLFGutterMarksNoUntouchedLine(t *testing.T) {
	for _, c := range []struct{ base, now string }{
		{"a\r\r\nb\n", "a\rb\n"},          // the empty CR LF line deleted
		{"a\rx\n\r\nb\n", "a\r\r\nb\n"},   // "x" deleted between them
		{"\r\r\nx\nb\r\n", "\r\r\nb\r\n"}, // "x" deleted below them, at the start of the file
	} {
		b, err := buffer.Open(bytes.NewReader([]byte(c.now)), buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		base, none := chgText([]byte(c.base))
		if none {
			t.Fatal("premise: base is text")
		}
		spans, _, ok := chgDiffSnap(context.Background(), base, b.Snapshot())
		if !ok || len(spans) != 1 {
			t.Errorf("%q -> %q: ok=%v marks %v, want one deletion mark", c.base, c.now, ok, spans)
			continue
		}
		if spans[0].to > spans[0].from {
			t.Errorf("%q -> %q: mark %v covers an untouched line, want a deletion mark only", c.base, c.now, spans[0])
		}
	}
}

package mbuf

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Appending a new line below a stop that sits on the last line of a file
// without a trailing newline leaves the stop's own line text unchanged, so
// Sum must not change and trigger a false "code changed" mark.
func TestZZNeonTours2SumAtEOFUnchangedWhenLineAppendedBelow(t *testing.T) {
	d := newDisk(map[string]string{"a": "line 1\nline 2"})
	m := New(d)
	defer m.Close()
	m.Set([]Entry{code("x", "a", 2, 2)})

	sum0, ok := m.Sum("x")
	if !ok {
		t.Fatal("Sum returned ok=false on live excerpt")
	}

	doc := d.docs["a"]
	snap := doc.Buf.Snapshot()
	end := snap.Text().Len()
	cs, err := change.New(end, change.Replace{Start: end, End: end, Text: "\nline 3"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}

	sum1, ok := m.Sum("x")
	if !ok {
		t.Fatal("Sum returned ok=false after appending line below")
	}
	if sum1 != sum0 {
		t.Fatalf("Sum changed when a line was appended below an EOF stop without trailing newline")
	}
}

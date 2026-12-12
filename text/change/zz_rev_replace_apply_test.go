package change

import (
	"runtime"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// SMALL. A person with thousands of carets (select every occurrence in a 8 MB
// log) types 30 letters: each keystroke is a set of ≥4096 edits. The
// history keeps every keystroke's inverse; those inverses delete nothing
// but must not each hold the whole old text alive (the splicing Apply
// kept a few bytes per keystroke).
func TestZZRevReplaceInverseDoesNotPinText(t *testing.T) {
	line := strings.Repeat("x", 1600) + "\n"
	s := strings.Repeat(line, 8<<20/len(line))
	doc := rope.FromString(s)
	var carets []int
	for i := 0; i < len(s); i += len(line) {
		carets = append(carets, i)
	}
	var invs []Set
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	for k := range 30 {
		eds := make([]Replace, len(carets))
		for i, c := range carets {
			eds[i] = Replace{Start: c + i*k, End: c + i*k + 1, Text: "yy"}
		}
		set, err := New(doc.Len(), eds...)
		if err != nil {
			t.Fatal(err)
		}
		var inv Set
		doc, inv = set.Apply(doc)
		invs = append(invs, inv)
	}
	doc = rope.Rope{}
	runtime.GC()
	runtime.ReadMemStats(&m1)
	held := int64(m1.HeapInuse) - int64(m0.HeapInuse)
	t.Logf("%d carets, 30 keystrokes: inverses hold %d MB", len(carets), held>>20)
	if held > 40<<20 {
		t.Fatalf("30 inverses hold %d MB (the old texts, 8 MB each)", held>>20)
	}
	runtime.KeepAlive(invs)
}

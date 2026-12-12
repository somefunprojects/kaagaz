package changeset_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// R117 B 3c gap, copies (regress_test.go TestCopyShowsContent, reviewcomp
// TestBinaryBaseAllShapes data/copy.txt). The walk labelled an exact copy
// "copied from a.go"; git's list pairs no copies (front's ruling, review
// DECISIONS "Pairing": "no copies"; fromgit.go pair). What the old test
// guards for the person, "copied code is new code at its destination,
// shown line by line, even when the copy is exact", holds: the copy is an
// added file, every line of it shown. This test asserts the ruled shape
// and passes; only the "copied from" provenance label is gone.
func TestZZR117b3cGapCopyExactCopyIsAddedLineByLine(t *testing.T) {
	f := newWalkFix(t)
	body := strings.Repeat("func f() { return }\n", 20)
	f.write("a.go", body)
	latin := "caf\xe9\n" + strings.Repeat("a line that stays the same in both files\n", 40)
	f.write("data/src.txt", latin)
	f.commit()
	f.write("a.go", body+"// edited\n")
	f.write("b.go", body) // an exact copy of a.go's base
	f.write("data/src.txt", "caf\xe9 changed\n"+latin[len("caf\xe9\n"):])
	copyTxt := "café\n" + latin[len("caf\xe9\n"):]
	f.write("data/copy.txt", copyTxt) // the reviewcomp shape: a copy of a Latin-1 source
	cs := f.load()
	wantRows(t, cs, "modified a.go", "added b.go", "modified data/src.txt", "added data/copy.txt")
	for p, want := range map[string]string{"b.go": body, "data/copy.txt": copyTxt} {
		fc := fileAt(cs, p)
		if fc.Status != changeset.Added || fc.OldPath != "" {
			t.Errorf("%s: %v from %q, want added (no copies, by ruling)", p, fc.Status, fc.OldPath)
		}
		if !bytes.Equal(fc.New.Data, []byte(want)) {
			t.Errorf("%s: %d bytes held, want the %d bytes on disk", p, len(fc.New.Data), len(want))
		}
		var added int
		for _, c := range fc.Changes {
			switch c.Kind {
			case changeset.KindAdd:
				if c.Content != changeset.Text {
					t.Errorf("%s: added as %v, want text", p, c.Content)
				}
			case changeset.KindHunk:
				for _, h := range c.Hunks {
					added += bytes.Count(h.New, []byte("\n"))
				}
			default:
				t.Errorf("%s: change %v (%s), want an add and its lines", p, c.Kind, c.Detail)
			}
		}
		if n := strings.Count(want, "\n"); added != n {
			t.Errorf("%s: %d lines shown as added, want every one of its %d", p, added, n)
		}
	}
	if err := cs.Verify(); err != nil {
		t.Fatal(err)
	}
}

package reviewcomp

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Job B / R115: a folded item opens again when the lines it was reviewed
// over change after it folded (changedUnderFold: drifted, and LiveSig no
// longer the fold's). LiveSig says it digests "every line ... as Drifted
// reads". Drift still reads editor's unbounded default context (lv.shown),
// but LiveSig now reads only the painted, neighbour-bounded lines. Item A
// (line 6) is folded; an edit lands on line 8 (item B's line, inside A's
// default context). A drifts, as on editor, but its painted lines 3..7 did
// not change, so LiveSig is the fold's and A stays folded over the change.
// On editor A's LiveSig covers 3..9 and A opens.
func TestZZICFBFoldedItemOpensWhenDriftedLineChanges(t *testing.T) {
	for _, actor := range []struct {
		name string
		who  buffer.ActorID
	}{{"reader_unsaved", view.Human}, {"agent_write", view.Agent}} {
		t.Run(actor.name, func(t *testing.T) {
			lines := make([]string, 20)
			for i := range lines {
				lines[i] = "line" + string(rune('A'+i))
			}
			newLines := append([]string(nil), lines...)
			newLines[6] = "changedA"
			newLines[8] = "changedB"
			oldSrc := strings.Join(lines, "\n") + "\n"
			newSrc := strings.Join(newLines, "\n") + "\n"
			doc, vd, bufs := buildReviewDocSplit(t, "notes.txt", oldSrc, newSrc, false)
			if len(doc.Items) != 2 {
				t.Fatalf("premise: want 2 items, got %d", len(doc.Items))
			}
			var a reviewdoc.ContentID
			for _, it := range doc.Items {
				if strings.Contains(string(it.Excerpts[0].Parts[0].New), "changedA") {
					a = it.Content
				}
			}
			src := New(bufs)
			t.Cleanup(src.Close)
			o := Options{Context: 3}
			src.Update(doc, o)
			sig := src.Current().LiveSig(a)
			o.Fold = map[reviewdoc.ContentID]bool{a: true}
			o.FoldSig = map[reviewdoc.ContentID][32]byte{a: sig}
			src.Update(doc, o)
			folded := func() bool {
				s := src.Current()
				id, ok := s.Head(a)
				if !ok {
					t.Fatal("premise: no head for item A")
				}
				i, ok := s.Index(id)
				if !ok {
					t.Fatal("premise: head not indexed")
				}
				h := s.Item(i).Head
				return h != nil && h.Folded
			}
			if !folded() {
				t.Fatal("premise: item A not folded")
			}

			// edit item B's line 8, inside A's default context
			s0 := vd.Buf.Snapshot()
			off := strings.Index(newSrc, "changedB")
			cs, err := change.New(s0.Text().Len(), change.Replace{Start: off, End: off + len("changedB"), Text: "changedB2"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := vd.Buf.Apply(buffer.Tx{Actor: actor.who, Base: s0.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
			if !src.Current().Drifted(a) {
				t.Fatal("premise: item A not drifted after an edit inside its default context (editor drifts it)")
			}
			if folded() {
				t.Errorf("item A drifted (its reviewed lines changed) yet stays folded: LiveSig reads only the painted lines 3..7, not line 8 as Drifted does; editor opens it")
			}
		})
	}
}

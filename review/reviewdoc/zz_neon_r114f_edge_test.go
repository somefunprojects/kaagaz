package reviewdoc

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

// SMALL: gounits.ChangedLines counts lines using bytetext (which treats bare
// '\r' as a line ending), while reviewdoc.Item.ChangedLines uses lineCount
// (which counts only '\n'). A CR-only file over FoldLines therefore has
// gounits.Whole(f) == true while Item.StartsFolded() == false and the file
// header reports +1 instead of +8050.
func TestZZNeonR114fCROnlyLargeFileCountsLines(t *testing.T) {
	var b strings.Builder
	const n = gounits.FoldLines + 50
	for i := range n {
		fmt.Fprintf(&b, "line %d\r", i)
	}
	cs := synth(t, "base-cr-large", tree{}, tree{"data/cr.txt": []byte(b.String())})
	if !gounits.Whole(cs.Files[0]) {
		t.Fatal("premise: gounits.Whole should be true for >FoldLines CR-only file")
	}
	d, err := Build(build(t, gounits.Split(cs)), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	it := byPath(t, d, "data/cr.txt")
	a, _ := d.FileLines(it.Header.Title)
	if !it.StartsFolded() || a != n {
		t.Fatalf("CR-only %d-line file: StartsFolded=%v FileLines=+%d (gounits.Whole=true disagrees with reviewdoc.ChangedLines)",
			n, it.StartsFolded(), a)
	}
}

// SMALL: store compatibility / threshold crossing. A file whose declarations
// were ticked before crossing FoldLines (or a generated file whose declarations
// were ticked before R114 landing 2 merged it into one unit) turns every
// unchanged declaration's tick into a lapsed "changed since tick" warning on
// the merged whole-file item, even though those declarations did not change.
func TestZZNeonR114fThresholdCrossPreservesUntouchedDeclTicks(t *testing.T) {
	baseSrc := "package big\n\n" + r114Funcs("Keep", 10, 1) + r114Funcs("Grow", 1, 1)
	// Below threshold (7,900 added lines): Keep0..Keep9 are separate decl items.
	underSrc := "package big\n\n" + r114Funcs("Keep", 10, 2) + r114Funcs("Grow", 1, 1) + r114Funcs("Extra", gounits.FoldLines/4-25, 1)
	// Above threshold (8,100 added lines): Keep0..Keep9 did not change at all;
	// only Extra grew past FoldLines.
	overSrc := "package big\n\n" + r114Funcs("Keep", 10, 2) + r114Funcs("Grow", 1, 1) + r114Funcs("Extra", gounits.FoldLines/4+25, 1)

	store := NewMemStore()
	l1 := build(t, gounits.Split(synth(t, "base-thresh", tree{"big/big.go": []byte(baseSrc)}, tree{"big/big.go": []byte(underSrc)})))
	sess, err := Open(store, l1, Options{})
	if err != nil {
		t.Fatal(err)
	}
	// Tick Keep0..Keep9 while under threshold.
	ticked := 0
	for _, it := range sess.Doc().Items {
		if len(it.Decls) == 1 && strings.HasPrefix(it.Decls[0], "func Keep") {
			if err := sess.Mark(it.Content); err != nil {
				t.Fatal(err)
			}
			ticked++
		}
	}
	if ticked != 10 {
		t.Fatalf("premise: wanted 10 Keep decls ticked under threshold, got %d", ticked)
	}

	// Reload after Extra crosses FoldLines; Keep0..Keep9 bytes are unchanged.
	l2 := build(t, gounits.Split(synth(t, "base-thresh", tree{"big/big.go": []byte(baseSrc)}, tree{"big/big.go": []byte(overSrc)})))
	if err := sess.Reload(l2); err != nil {
		t.Fatal(err)
	}
	if p := sess.Doc().Progress(); p.Lapsed != 0 {
		t.Fatalf("crossing FoldLines turned %d untouched declaration ticks into false lapsed warnings (State=%v, items=%d)",
			p.Lapsed, sess.Doc().Items[0].State, len(sess.Doc().Items))
	}
}

package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// MUST BE TRUE (the promise: a line that differs from the base is tinted
// in the frame it is first painted, or its item says "loading…" and no
// code is shown as settled): TestZZAddedTintBigPasteDuringBuild, with the
// build under way one of other options than the composite shown (the
// reader toggled the long form of the claim; any change of the words above
// the items, the hidden sections or their unsaved items does the same).
// patchTinted then patches nothing till the build ends: meanwhile the
// shown composite paints the pasted lines as code, red beside them, and
// no green.
func TestZZTint3PasteDuringBuildOfOtherOptions(t *testing.T) {
	var old, neu strings.Builder
	old.WriteString("package big\n\nfunc Big() {\n")
	neu.WriteString("package big\n\nfunc Big() {\n")
	for i := range 60000 { // ~900 KB: its diff off the UI goroutine takes longer than a frame
		if i == 50 {
			fmt.Fprintf(&old, "\tv%05d := %d // GONE big\n", i, i)
			fmt.Fprintf(&neu, "\tv%05d := %d // ADDED big\n", i, i+1)
			continue
		}
		fmt.Fprintf(&old, "\tv%05d := %d\n", i, i)
		fmt.Fprintf(&neu, "\tv%05d := %d\n", i, i)
	}
	old.WriteString("}\n")
	neu.WriteString("}\n")
	base := map[string]string{"big/big.go": old.String(), tintPath(1): tintFile(1, false), tintPath(2): tintFile(2, false)}
	now := map[string]string{"big/big.go": neu.String(), tintPath(1): tintFile(1, true), tintPath(2): tintFile(2, true)}
	r := newTintRigFiles(t, base, now, 3)
	r.toTop()
	tb := r.w.tabs["big/big.go"]
	if tb == nil {
		t.Fatal("premise: big/big.go is not open for the review")
	}
	comp := r.w.ReviewComposite()
	for i := range comp.Len() {
		if it := comp.Item(i); it.Text != nil && it.Text.Doc == tb.doc {
			r.w.ReviewList().ScrollToItem(it.ID)
			break
		}
	}
	r.frame()
	r.frame()
	if miss, a, _ := r.c.check(r.w, "ADDED big", "GONE big"); a == 0 || len(miss) > 0 {
		t.Fatalf("premise: the big file's added line painted %d times, %d unmarked", a, len(miss))
	}

	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 64 // a build of many slices
	r.w.rv.long = !r.w.rv.long
	r.w.refreshCode()
	if !r.w.codeBuilding() {
		t.Fatal("premise: no build under way")
	}

	text := tb.doc.Buf.Snapshot().Text().String()
	at := strings.Index(text, "\tv00052 := 52\n")
	pasted := text[:at] + "\tw00052 := 1 // ADDED pasted\n" + strings.ReplaceAll(text[at:], "\tv", "\tu")
	human(t, tb.doc, 0, len(text), pasted)
	building := 0
	bad := r.framesChecked("paste during a build of other options", func() bool {
		if r.w.codeBuilding() {
			building++
		}
		return !r.w.codeBuilding() && !r.w.Busy() && slices.ContainsFunc(r.c.rows, func(w tintRow) bool { return strings.Contains(w.text, "ADDED pasted") })
	})
	if building == 0 {
		t.Fatal("premise: the build ended in the paste's frame")
	}
	if len(bad) > 0 {
		t.Fatalf("%d frames building; %s", building, strings.Join(bad, "\n"))
	}
}

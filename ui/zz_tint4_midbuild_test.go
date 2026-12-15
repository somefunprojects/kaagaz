package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// slowEdit modifies every other line from afterLine onward so the diff region
// exceeds 128 KB and the whole-file background diff takes tens of milliseconds
// (longer than one or two frames), without hitting any multi-second timeout.
func slowEdit(text, marker, insert string) string {
	at := strings.Index(text, marker)
	var b strings.Builder
	b.Grow(len(text) + len(insert) + 64)
	b.WriteString(text[:at])
	b.WriteString(insert)
	rest := text[at:]
	for i := 0; len(rest) > 0; i++ {
		nl := strings.IndexByte(rest, '\n')
		var line string
		if nl < 0 {
			line, rest = rest, ""
		} else {
			line, rest = rest[:nl+1], rest[nl+1:]
		}
		if i%5 == 0 {
			b.WriteString(strings.Replace(line, "\tv", "\tu", 1))
		} else {
			b.WriteString(line)
		}
	}
	return b.String()
}

// MUST BE TRUE (the promise: when the tint for a region is not known, the
// item says "loading…" in that same frame rather than painting untinted
// added lines): a build of other options (toggling More) is under way and
// has already bound big/big.go as a live excerpt in an earlier slice while
// its tint was known. Then a >128 KB paste lands in big/big.go before the
// build ends. patchTinted succeeds and replaces big/big.go in the shown
// composite with "loading…", setting t.said = true, without marking the
// build stale (cur.Doc == ns.Doc). When the build commits a frame later,
// its pre-paste live excerpt overwrites "loading…", and SettleTints sees
// t.unknown == t.said (both true) and does nothing — painting the pasted
// lines untinted until the background diff lands.
func TestZZTint4PasteAfterBuildBoundFileOverwritesLoading(t *testing.T) {
	var old, neu strings.Builder
	old.WriteString("package big\n\nfunc Big() {\n")
	neu.WriteString("package big\n\nfunc Big() {\n")
	for i := range 30000 { // ~450 KB: Patience diff takes ~30-50ms (longer than 2 frames, well under 1s)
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

	base := map[string]string{"big/big.go": old.String()}
	now := map[string]string{"big/big.go": neu.String()}
	for i := 1; i <= 8; i++ {
		base[tintPath(i)] = tintFile(i, false)
		now[tintPath(i)] = tintFile(i, true)
	}
	r := newTintRigFiles(t, base, now, 9)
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
		t.Fatalf("premise: big/big.go added line painted %d times, %d unmarked", a, len(miss))
	}

	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 2048 // enough to advance 1 file per slice
	r.w.rv.long = !r.w.rv.long
	r.w.refreshCode()
	// Advance slices until only 1 file remains (so big/big.go is already bound
	// in the build under way, and the build will commit on the very next slice).
	for i := 0; i < 40; i++ {
		done, total, building := r.w.ReviewProgress()
		if !building {
			t.Fatalf("premise: build finished before reaching total-1 (done=%d total=%d)", done, total)
		}
		if total > 0 && done >= total-1 {
			break
		}
		r.frame()
	}
	if done, total, building := r.w.ReviewProgress(); !building || total == 0 || done < total-1 {
		t.Fatalf("premise: want build nearly done (done>=total-1), got done=%d total=%d building=%v", done, total, building)
	}

	// Now paste >128 KB into big/big.go while the build still has 1 file left.
	// Frame 1: build steps 64 ticks (stays in flight), patchTinted succeeds and
	// replaces big/big.go with "loading…" (t.said = true), without marking the
	// build stale.
	codeStep = 64
	text := tb.doc.Buf.Snapshot().Text().String()
	pasted := slowEdit(text, "\tv00052 := 52\n", "\tw00052 := 1 // ADDED pasted\n")
	human(t, tb.doc, 0, len(text), pasted)
	r.frame()
	if !r.w.codeBuilding() {
		t.Fatal("premise: build already finished on frame 1")
	}
	if len(r.w.rv.code.tinted) != 0 {
		t.Fatalf("premise: patchTinted was refused on frame 1 (refusal=%q, tinted=%v)", r.w.rv.code.src.Refusal(), r.w.rv.code.tinted)
	}

	// Frame 2: restore the full production codeStep so the build finishes and
	// commits immediately (while big/big.go's 900 KB background diff is still in
	// flight). Its committed snapshot holds big/big.go's pre-paste live excerpt,
	// overwriting "loading…", while t.said is still true so SettleTints does
	// nothing — painting "ADDED pasted" untinted.
	codeStep = 512 * 64
	r.frame()
	if r.w.codeBuilding() {
		t.Fatal("premise: build did not commit on frame 2")
	}
	if miss, _, _ := r.c.check(r.w, "ADDED pasted", "GONE big"); len(miss) > 0 {
		t.Fatalf("build commit overwrote loading… with pre-paste live excerpt and painted %d untinted added row(s), first %q",
			len(miss), miss[0].text)
	}

	bad := r.framesChecked("paste after build already bound big/big.go", func() bool {
		return !r.w.codeBuilding() && !r.w.Busy() && slices.ContainsFunc(r.c.rows, func(w tintRow) bool {
			return strings.Contains(w.text, "ADDED pasted")
		})
	})
	if len(bad) > 0 {
		t.Fatal(strings.Join(bad, "\n"))
	}
}

// MUST BE TRUE (the promise: when the tint for a region is not known, the
// item says "loading…" in that same frame rather than painting untinted
// added lines; not one of the three known open-case refusal triggers):
// while a build is under way, file a/a.go settles from "loading…" back to
// known. patchTinted tries to patch a/a.go, which Patch refuses ("a build
// under way owns the excerpts") because it would create live excerpts, and
// leaves a/a.go in cv.tinted. When b/b.go then gets a >128 KB paste during
// the same build, patchTinted passes [a/a.go, b/b.go] to Patch together;
// a/a.go still makes len(b.live) > 0 and refuses the entire patch — so
// b/b.go is never turned into "loading…" and paints its pasted lines
// untinted until the build finishes.
func TestZZTint4SettledFileBlocksUnknownPatchMidBuild(t *testing.T) {
	makeBig := func(pkg, tag string, lines int) (string, string) {
		var old, neu strings.Builder
		fmt.Fprintf(&old, "package %s\n\nfunc F() {\n", pkg)
		fmt.Fprintf(&neu, "package %s\n\nfunc F() {\n", pkg)
		for i := range lines {
			if i == 50 {
				fmt.Fprintf(&old, "\tv%05d := %d // GONE %s\n", i, i, tag)
				fmt.Fprintf(&neu, "\tv%05d := %d // ADDED %s\n", i, i+1, tag)
				continue
			}
			fmt.Fprintf(&old, "\tv%05d := %d\n", i, i)
			fmt.Fprintf(&neu, "\tv%05d := %d\n", i, i)
		}
		old.WriteString("}\n")
		neu.WriteString("}\n")
		return old.String(), neu.String()
	}

	// a/a.go is just past 128 KB so its background diff settles fast;
	// b/b.go is ~450 KB with scattered edits so its diff stays in flight across frames.
	aOld, aNeu := makeBig("a", "a", 12000)
	bOld, bNeu := makeBig("b", "b", 30000)
	base := map[string]string{"a/a.go": aOld, "b/b.go": bOld}
	now := map[string]string{"a/a.go": aNeu, "b/b.go": bNeu}
	for i := 1; i <= 10; i++ {
		base[tintPath(i)] = tintFile(i, false)
		now[tintPath(i)] = tintFile(i, true)
	}
	step, tries := codeStep, 0
	defer func() { codeStep = step }()
again: // a try whose a/a.go diff ended before the build is built again
	codeStep = step
	r := newTintRigFiles(t, base, now, 12)
	r.toTop()
	ta, tb := r.w.tabs["a/a.go"], r.w.tabs["b/b.go"]
	if ta == nil || tb == nil {
		t.Fatalf("premise: tabs not open (a=%v b=%v)", ta != nil, tb != nil)
	}
	// Scroll to b/b.go so its lines are painted on every frame.
	comp := r.w.ReviewComposite()
	for i := range comp.Len() {
		if it := comp.Item(i); it.Text != nil && it.Text.Doc == tb.doc {
			r.w.ReviewList().ScrollToItem(it.ID)
			break
		}
	}
	r.frame()
	r.frame()
	if miss, a, _ := r.c.check(r.w, "ADDED b", "GONE b"); a == 0 || len(miss) > 0 {
		t.Fatalf("premise: b/b.go added line painted %d times, %d unmarked", a, len(miss))
	}

	// Put a/a.go into "loading…" (starts its background diff).
	aText := ta.doc.Buf.Snapshot().Text().String()
	aAt := strings.Index(aText, "\tv00052 := 52\n")
	human(t, ta.doc, 0, len(aText), aText[:aAt]+strings.ReplaceAll(aText[aAt:], "\tv", "\tu"))
	r.frame() // patchTinted turns a/a.go into "loading…" and starts its job

	// Start a slow multi-frame build before a/a.go's background diff settles.
	codeStep = 64
	r.w.rv.long = !r.w.rv.long
	r.w.refreshCode()
	if !r.w.codeBuilding() {
		t.Fatal("premise: no build under way")
	}
	// Premise: a/a.go's diff still under way as the build starts, so it
	// settles under the build. Ended before, it settles unrefused and never
	// reaches cv.tinted.
	if r.again("a/a.go", &tries, false) {
		goto again
	}

	// Wait until a/a.go's diff lands and patchTinted puts a/a.go into cv.tinted
	// (refused because the build is under way). Hold codeStep at 0 while polling
	// so the build cannot finish before a/a.go settles under load.
	savedStep := codeStep
	codeStep = 0
	deadline := time.Now().Add(10 * time.Second)
	for len(r.w.rv.code.tinted) == 0 {
		if !r.w.codeBuilding() {
			t.Fatal("premise: build finished before a/a.go settled")
		}
		r.frame()
		if time.Now().After(deadline) {
			t.Fatal("premise: a/a.go did not settle into cv.tinted")
		}
		time.Sleep(time.Millisecond)
	}
	codeStep = savedStep
	if !r.w.codeBuilding() {
		t.Fatal("premise: build ended before pasting into b/b.go")
	}
	// Make sure b/b.go is on screen right before pasting.
	comp = r.w.ReviewComposite()
	for i := range comp.Len() {
		if it := comp.Item(i); it.Text != nil && it.Text.Doc == tb.doc {
			r.w.ReviewList().ScrollToItem(it.ID)
			break
		}
	}
	r.frame()
	if !r.w.codeBuilding() || len(r.w.rv.code.tinted) == 0 {
		t.Fatalf("premise: want building with a/a.go in cv.tinted, got building=%v tinted=%v", r.w.codeBuilding(), r.w.rv.code.tinted)
	}
	if _, a, _ := r.c.check(r.w, "ADDED b", "GONE b"); a == 0 {
		t.Fatal("premise: b/b.go is not painted on screen right before pasting")
	}

	// Now paste >128 KB into b/b.go while a/a.go sits refused in cv.tinted.
	// Give PatchBudget plenty of room (8192 ticks; 10 remaining files still keep
	// the build in flight) so the refusal is strictly "a build under way owns the
	// excerpts" (from a/a.go), not PatchBudget.
	codeStep = 8192
	bText := tb.doc.Buf.Snapshot().Text().String()
	bPasted := slowEdit(bText, "\tv00052 := 52\n", "\tw00052 := 1 // ADDED pasted\n")
	human(t, tb.doc, 0, len(bText), bPasted)

	// One frame immediately after the paste: patchTinted must turn b/b.go into
	// "loading…", not refuse it because a/a.go is in cv.tinted and paint
	// "ADDED pasted" untinted.
	r.frame()
	if !r.w.codeBuilding() {
		t.Fatal("premise: build finished on the paste frame")
	}
	if miss, a, _ := r.c.check(r.w, "ADDED pasted", "GONE b"); len(miss) > 0 {
		t.Fatalf("paste into b/b.go painted %d untinted added row(s) (first %q, refusal=%q, tinted=%v) instead of loading…",
			len(miss), miss[0].text, r.w.rv.code.src.Refusal(), r.w.rv.code.tinted)
	} else if a > 0 {
		t.Fatalf("premise: ADDED pasted was already tinted on frame 1 (diff finished too fast?)")
	}

	bad := r.framesChecked("b/b.go paste while a/a.go sits refused in cv.tinted", func() bool {
		return !r.w.codeBuilding() && !r.w.Busy() && slices.ContainsFunc(r.c.rows, func(w tintRow) bool {
			return strings.Contains(w.text, "ADDED pasted")
		})
	})
	if len(bad) > 0 {
		t.Fatal(strings.Join(bad, "\n"))
	}
}

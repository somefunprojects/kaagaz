package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// extractUncoveredStops parses the "not covered" list from kgz review order's
// response, returning citable line stops and non-line items separately.
func extractUncoveredStops(answer string) (citable []string, noLines []string) {
	inList := false
	for _, l := range strings.Split(answer, "\n") {
		if strings.HasPrefix(l, "not covered (") {
			inList = true
			continue
		}
		if !inList {
			continue
		}
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "(and ") {
			continue
		}
		if strings.Contains(l, " (") {
			noLines = append(noLines, l)
		} else {
			citable = append(citable, l)
		}
	}
	return citable, noLines
}

// walkAll steps forward through the entire agent walk and returns every status
// message and 1-based caret line ("msg @line").
func walkAll(r *orderRig) []string {
	r.t.Helper()
	var out []string
	for range 200 {
		msg, line := r.step(CmdCallNext)
		if msg == "No more stops in the agent order" {
			return out
		}
		out = append(out, fmt.Sprintf("%s @%d", msg, line))
	}
	r.t.Fatalf("walk did not end within 200 steps: %v", out)
	return nil
}

// Pure deletions at the start and end of a file must be reported as base:
// places, never covered by files'-side stops, walked in their place, and
// pasteable back to reach "every changed line is covered".
func TestZZHydOrder2PureDeletionsStartAndEnd(t *testing.T) {
	base := map[string]string{
		"del.txt":  "first1\nfirst2\nkeep1\nkeep2\nkeep3\nlast1\nlast2\n",
		"gone.txt": "alpha\nbeta\n",
		"keep.txt": "ok\n",
	}
	r := newCustomOrderRig(t, base, "keep.txt", func(root string) {
		if err := os.WriteFile(filepath.Join(root, "del.txt"), []byte("keep1\nkeep2\nkeep3\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "gone.txt"), []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	places := r.places()
	for _, want := range []string{"base:del.txt:1-2\t", "base:del.txt:6-7\t", "base:gone.txt:1-2\t"} {
		if !strings.Contains(places, want) {
			t.Fatalf("places missing %q:\n%s", want, places)
		}
	}
	// Context stops on the remaining lines of del.txt must NOT cover either pure deletion.
	got, err := r.order("del.txt:1-3\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "order set: 1 stops, 1 context\nnot covered (3):\n") {
		t.Fatalf("context stop swallowed pure deletions:\n%s", got)
	}
	citable, noLines := extractUncoveredStops(got)
	if len(noLines) != 0 || strings.Join(citable, ",") != "base:del.txt:1-2,base:del.txt:6-7,base:gone.txt:1-2" {
		t.Fatalf("unexpected uncovered stops: citable=%v noLines=%v\n%s", citable, noLines, got)
	}
	// Walk all stops + not ordered tail, then reverse back.
	steps := walkAll(r)
	wantSteps := []string{
		"1/1 context del.txt:1-3 @0",
		"not ordered 1/3 base:del.txt:1-2 @1",
		"not ordered 2/3 base:del.txt:6-7 @4",
		"not ordered 3/3 base:gone.txt:1-2 @1",
	}
	if strings.Join(steps, "\n") != strings.Join(wantSteps, "\n") {
		t.Fatalf("walk steps:\n%s\nwant:\n%s", strings.Join(steps, "\n"), strings.Join(wantSteps, "\n"))
	}
	// Paste uncovered back as stops -> every changed line is covered.
	got2, err := r.order("del.txt:1-3\n" + strings.Join(citable, "\n") + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if got2 != "order set: 4 stops, 1 context\nevery changed line is covered\n" {
		t.Fatalf("after pasting uncovered back:\n%s", got2)
	}
}

// Adjacent hunks and mid-hunk stops: a stop starting at h.nf+1 leaves both
// h.nf and the hunk's removed lines uncovered; a stop ending at h.nf-1
// leaves the next hunk's removed lines uncovered; overlapping/repeated stops
// subtract cleanly and uncovered pastes back to full coverage.
func TestZZHydOrder2AdjacentMidHunkAndOverlaps(t *testing.T) {
	base := map[string]string{
		"adj.txt":  "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n",
		"keep.txt": "ok\n",
	}
	r := newCustomOrderRig(t, base, "keep.txt", func(root string) {
		// Hunk 1: lines 2-3 replaced by 2a-3a. Line 4 unchanged.
		// Hunk 2: lines 5-7 replaced by 5a-7a. Line 8 unchanged.
		// Hunk 3: lines 9-10 deleted (pure deletion at EOF).
		now := "1\n2a\n3a\n4\n5a\n6a\n7a\n8\n"
		if err := os.WriteFile(filepath.Join(root, "adj.txt"), []byte(now), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	// Stop 1 covers hunk 1 + unchanged line 4 (2-4).
	// Stop 2 repeats 2-3 and overlaps 3-4.
	// Stop 3 starts mid-hunk on hunk 2 (line 6-7, omitting line 5 where removed rows sit).
	got, err := r.order("adj.txt:2-4\nadj.txt:2-3\nadj.txt:3-4\nadj.txt:6-7\n")
	if err != nil {
		t.Fatal(err)
	}
	citable, noLines := extractUncoveredStops(got)
	if len(noLines) != 0 {
		t.Fatalf("unexpected noLines: %v\n%s", noLines, got)
	}
	wantCitable := []string{"base:adj.txt:5-7", "adj.txt:5", "base:adj.txt:9-10"}
	if strings.Join(citable, ",") != strings.Join(wantCitable, ",") {
		t.Fatalf("uncovered = %v, want %v\nfull:\n%s", citable, wantCitable, got)
	}
	steps := walkAll(r)
	wantSteps := []string{
		"1/4 adj.txt:2-4 @2",
		"2/4 adj.txt:2-3 @2",
		"3/4 adj.txt:3-4 @3",
		"4/4 adj.txt:6-7 @6",
		"not ordered 1/3 base:adj.txt:5-7 @5",
		"not ordered 2/3 adj.txt:5 @5",
		"not ordered 3/3 base:adj.txt:9-10 @9",
	}
	if strings.Join(steps, "\n") != strings.Join(wantSteps, "\n") {
		t.Fatalf("walk steps:\n%s\nwant:\n%s", strings.Join(steps, "\n"), strings.Join(wantSteps, "\n"))
	}
	// Pasting uncovered back covers every changed line.
	got2, err := r.order("adj.txt:2-4\nadj.txt:6-7\n" + strings.Join(citable, "\n") + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(got2, "every changed line is covered\n") {
		t.Fatalf("after pasting uncovered back:\n%s", got2)
	}
}

// Renamed files (both pure rename and rename with edits): base: stops name
// the old path, new-side stops name the new path, a new-side stop holding
// the hunk's first new line covers the old path's removed lines, and
// uncovered items (including pure rename) paste back leaving only rename.
func TestZZHydOrder2RenamedFiles(t *testing.T) {
	base := map[string]string{
		"pure_old.txt": "same1\nsame2\nsame3\nsame4\n",
		"edit_old.txt": "a\nb\nc\nd\ne\nf\n",
		"keep.txt":     "ok\n",
	}
	r := newCustomOrderRig(t, base, "keep.txt", func(root string) {
		if err := os.Rename(filepath.Join(root, "pure_old.txt"), filepath.Join(root, "pure_new.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(root, "edit_old.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "edit_new.txt"), []byte("a\nb\nc2\nd2\ne\nf\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	places := r.places()
	for _, want := range []string{"pure_new.txt\t-\trename: not a stop", "base:edit_old.txt:3-4\t", "edit_new.txt:3-4\t"} {
		if !strings.Contains(places, want) {
			t.Fatalf("places missing %q:\n%s", want, places)
		}
	}
	// Mid-hunk stop on edit_new.txt:4 must leave base:edit_old.txt:3-4 and edit_new.txt:3 uncovered.
	got, err := r.order("edit_new.txt:4\n")
	if err != nil {
		t.Fatal(err)
	}
	citable, noLines := extractUncoveredStops(got)
	if len(noLines) != 2 || noLines[0] != "edit_new.txt (rename)" || noLines[1] != "pure_new.txt (rename)" {
		t.Fatalf("noLines = %v, want [edit_new.txt (rename) pure_new.txt (rename)]\n%s", noLines, got)
	}
	if strings.Join(citable, ",") != "base:edit_old.txt:3-4,edit_new.txt:3" {
		t.Fatalf("citable = %v, want [base:edit_old.txt:3-4 edit_new.txt:3]\n%s", citable, got)
	}
	// Paste back: leaves only rename items (no lines).
	got2, err := r.order("edit_new.txt:4\n" + strings.Join(citable, "\n") + "\n")
	if err != nil {
		t.Fatal(err)
	}
	citable2, noLines2 := extractUncoveredStops(got2)
	if len(citable2) != 0 || len(noLines2) != 2 {
		t.Fatalf("after pasting back: citable=%v noLines=%v\n%s", citable2, noLines2, got2)
	}
}

// CRLF files: line numbers in places, order coverage, walk, and EOF checks
// must match the CRLF lines identically to LF files.
func TestZZHydOrder2CRLF(t *testing.T) {
	base := map[string]string{
		"crlf.txt": "one\r\ntwo\r\nthree\r\nfour\r\nfive\r\n",
		"keep.txt": "ok\n",
	}
	r := newCustomOrderRig(t, base, "keep.txt", func(root string) {
		now := "one\r\ntwo2\r\nthree2\r\nfour\r\n"
		if err := os.WriteFile(filepath.Join(root, "crlf.txt"), []byte(now), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	places := r.places()
	for _, want := range []string{"base:crlf.txt:2-3\t", "crlf.txt:2-3\t", "base:crlf.txt:5\t"} {
		if !strings.Contains(places, want) {
			t.Fatalf("places missing %q:\n%s", want, places)
		}
	}
	got, err := r.order("crlf.txt:3\n")
	if err != nil {
		t.Fatal(err)
	}
	citable, _ := extractUncoveredStops(got)
	if strings.Join(citable, ",") != "base:crlf.txt:2-3,crlf.txt:2,base:crlf.txt:5" {
		t.Fatalf("uncovered = %v\n%s", citable, got)
	}
	steps := walkAll(r)
	wantSteps := []string{
		"1/1 crlf.txt:3 @3",
		"not ordered 1/3 base:crlf.txt:2-3 @2",
		"not ordered 2/3 crlf.txt:2 @2",
		"not ordered 3/3 base:crlf.txt:5 @5",
	}
	if strings.Join(steps, "\n") != strings.Join(wantSteps, "\n") {
		t.Fatalf("walk steps:\n%s\nwant:\n%s", strings.Join(steps, "\n"), strings.Join(wantSteps, "\n"))
	}
}

// Reload mid-walk dropping the stop the walk is currently on (and dropping
// all stops): forward and backward steps must resume cleanly and walk every
// remaining changed line.
func TestZZHydOrder2ReloadMidWalkDropsCurrentStop(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("notes.txt:5-6\nnotes.txt:21-26\nbase:old.txt:1-3\n"); err != nil {
		t.Fatal(err)
	}
	// Step onto stop 1 (notes.txt:5-6).
	r.wantSteps(CmdCallNext, "1/3 notes.txt:5-6 @5")
	// Revert lines 5-6 on disk and reload -> stop 1 drops while agentAt == "s0".
	r.change(false)
	r.reload()
	if got := r.w.Message(); got != "Agent order: 1 of 3 stops no longer on changed lines (now not ordered)" {
		t.Fatalf("reload message: %q", got)
	}
	r.wantSteps(CmdCallNext,
		"1/2 notes.txt:21-26 @21",
		"2/2 base:old.txt:1-3 @1",
		"not ordered 1/1 base:notes.txt:30-32 @36",
	)
	// Revert notes.txt completely so only base:old.txt:1-3 remains as an ordered stop (1/1).
	base := orderBase()["notes.txt"]
	if err := os.WriteFile(filepath.Join(r.root, "notes.txt"), []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	r.reload()
	r.wantSteps(CmdCallPrevious, "1/1 base:old.txt:1-3 @1")
}

// BIG: When an open file has unsaved edits (lines inserted above a multi-hunk
// item), kgz review order still accepts the disk-line stops from
// kgz review places and answers "every changed line is covered", yet the walk
// fails to match the shifted window of the second hunk and lands on the first
// hunk twice, never showing the second hunk at any stop.
func TestZZHydOrder2UnsavedEditsMakeSecondHunkUnreachable(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nfunc F() int {\n")
	for i := 4; i <= 40; i++ {
		fmt.Fprintf(&b, "\tv%d := %d\n", i, i)
	}
	b.WriteString("\treturn v4 + v35\n}\n")
	base := map[string]string{
		"flow.go": b.String(),
		"keep.go": "package p\n\nvar K = 1\n",
	}
	r := newCustomOrderRig(t, base, "keep.go", func(root string) {
		now := strings.Replace(b.String(), "\tv5 := 5\n", "\tv5 := 555\n", 1)
		now = strings.Replace(now, "\tv35 := 35\n", "\tv35 := 355\n", 1)
		if err := os.WriteFile(filepath.Join(root, "flow.go"), []byte(now), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	// Add 10 unsaved lines at the top of flow.go's live buffer.
	r.s.until("flow.go loaded", func() bool { return r.w.tabs["flow.go"] != nil })
	tab := r.w.tabs["flow.go"]
	agentInsert(t, tab.doc.Buf, 0, strings.Repeat("// unsaved\n", 10))
	r.frames()
	if !tab.doc.Modified() {
		t.Fatal("expected flow.go to have unsaved edits")
	}

	places := r.places()
	if !strings.Contains(places, "flow.go:5\t") || !strings.Contains(places, "flow.go:35\t") {
		t.Fatalf("unexpected places:\n%s", places)
	}
	got, err := r.order("flow.go:5\nflow.go:35\n")
	if err != nil {
		t.Fatal(err)
	}
	if got != "order set: 2 stops, 0 context\nevery changed line is covered\n" {
		t.Fatalf("unexpected order response:\n%s", got)
	}
	// Step 1 visits stop 1; step 2 MUST visit hunk 2 (shifted to line 45 in buffer,
	// or at least a different excerpt window than hunk 1!).
	_, line1 := r.step(CmdCallNext)
	id1, _ := r.w.rv.code.list.Focused()
	_, line2 := r.step(CmdCallNext)
	id2, _ := r.w.rv.code.list.Focused()
	if id1 == id2 {
		t.Fatalf("stop 2 (flow.go:35) landed on the SAME excerpt %v as stop 1 (line1=%d, line2=%d); hunk 2 was never shown", id2, line1, line2)
	}
}

// BIG: When an open file has unsaved deletions shrinking the buffer below
// a disk hunk's line numbers, kgz review places prints those disk lines,
// yet kgz review order refuses its own places output.
func TestZZHydOrder2UnsavedDeletionRefusesPlacesOutput(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	base := map[string]string{"shrink.txt": b.String(), "keep.txt": "ok\n"}
	r := newCustomOrderRig(t, base, "keep.txt", func(root string) {
		now := strings.Replace(b.String(), "line 16\n", "changed 16\n", 1)
		if err := os.WriteFile(filepath.Join(root, "shrink.txt"), []byte(now), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	r.s.until("shrink.txt loaded", func() bool { return r.w.tabs["shrink.txt"] != nil })
	tab := r.w.tabs["shrink.txt"]
	// Delete lines 1-10 in the unsaved buffer (buffer now has 10 lines).
	txt := tab.doc.Buf.Snapshot().Text()
	end10 := txt.LineStart(10)
	agentDelete(t, tab.doc.Buf, 0, end10)
	r.frames()
	if !tab.doc.Modified() {
		t.Fatal("expected shrink.txt to have unsaved edits")
	}

	places := r.places()
	if !strings.Contains(places, "shrink.txt:16\t") {
		t.Fatalf("expected shrink.txt:16 in places:\n%s", places)
	}
	if _, err := r.order("shrink.txt:16\n"); err != nil {
		t.Fatalf("kgz review order refused its own places output shrink.txt:16 due to unsaved buffer length: %v", err)
	}
}

// SMALL: On a clean file ending in "\n" (N lines), a stop ending at line N+1
// (past EOF) is accepted by kgz review order, whereas base: and modified
// buffers refuse N+1.
func TestZZHydOrder2CleanFileAcceptsLinePastEOF(t *testing.T) {
	r := newOrderRig(t)
	// notes.txt has 43 lines (40 - 3 deleted + 6 inserted = 43 lines ending in "\n").
	// other.txt has 1 line ("not changed\n").
	for _, stop := range []string{"other.txt:2\n", "other.txt:1-2\n", "notes.txt:44\n", "notes.txt:21-44\n"} {
		if got, err := r.order(stop); err == nil {
			t.Errorf("clean file accepted range past EOF %q:\n%s", strings.TrimSpace(stop), got)
		}
	}
}

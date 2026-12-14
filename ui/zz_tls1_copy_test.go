package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/claim"
)

// Round 1 found ensureReviewText building from LapsedNow item copies, leaving
// ReviewItems with Off=-1 and State="reviewed" while ReviewText showed "[!]".
// Ruling 2 (2026-12-14): Workspace.ReviewText and ReviewItems keep the
// document's own text as loaded; only kgz review text says the pane's lapses.
func TestZZTls1ReviewItemsOffAndStateWhenLapsed(t *testing.T) {
	r := threeItems(t, -1)
	w, s := r.w, r.s
	r.mark(0, 1)
	tlEdit(t, r, "// Point is", "/*x*/ ")
	// Mark another item so refreshReview sets rv.textDirty = true while item 1 is lapsed.
	r.mark(2)
	if !w.rv.textDirty {
		t.Fatal("premise: expected rv.textDirty == true after r.mark(2)")
	}

	kgz := tls1KgzText(t, w, s)
	txt := w.ReviewText()
	items := w.ReviewItems()
	if len(items) != 3 {
		t.Fatalf("premise: expected 3 items, got %d", len(items))
	}
	wantLapsed := "\n[!] " + items[1].Title + "  "
	idx := strings.Index(kgz, wantLapsed)
	if idx < 0 {
		t.Fatalf("premise: kgz review text did not mark item 1 (%q) as [!]:\n%s", items[1].Title, kgz)
	}
	rest := kgz[idx+1:]
	if nl := strings.IndexByte(rest, '\n'); nl < 0 || !strings.HasPrefix(rest[nl+1:], "    "+claim.ChangedShort+"\n") {
		t.Fatalf("premise: kgz review text did not print %q under item 1 (%q):\n%s", claim.ChangedShort, items[1].Title, kgz)
	}

	if strings.Contains(txt, "\n[!] ") {
		t.Errorf("ReviewText contains [!] from the drift:\n%s", txt)
	}
	if strings.Contains(txt, claim.ChangedShort) {
		t.Errorf("ReviewText contains %q from the drift:\n%s", claim.ChangedShort, txt)
	}
	for i, it := range items {
		if it.Off < 0 || it.Off >= len(txt) {
			t.Errorf("ReviewItems()[%d] (%q) has Off=%d, out of range [0, %d)", i, it.Title, it.Off, len(txt))
			continue
		}
		if it.Off > 0 && txt[it.Off-1] != '\n' {
			t.Errorf("ReviewItems()[%d] (%q) Off=%d is not at the start of a line", i, it.Title, it.Off)
		}
		line := txt[it.Off:]
		if nl := strings.IndexByte(line, '\n'); nl >= 0 {
			line = line[:nl]
		}
		if !strings.Contains(line, it.Title) {
			t.Errorf("ReviewItems()[%d] title %q not found on ReviewText title line at Off=%d: %q", i, it.Title, it.Off, line)
		}
	}
	if items[1].State != "reviewed" {
		t.Errorf("ReviewItems()[1].State = %q, want %q", items[1].State, "reviewed")
	}
	if off := items[1].Off; off >= 0 && off < len(txt) {
		if !strings.HasPrefix(txt[off:], "[x] ") {
			line := txt[off:]
			if nl := strings.IndexByte(line, '\n'); nl >= 0 {
				line = line[:nl]
			}
			t.Errorf("ReviewItems()[1].State is %q, but ReviewText title line at Off=%d does not start with \"[x] \": %q", items[1].State, off, line)
		}
	}
}

// Round 1 found rv.textDirty stayed false across tab edits and undos, leaving
// ReviewText stuck on "[!]" after undo or "[x]" after edit relative to kgz.
// Ruling 2 (2026-12-14): ReviewText does not follow open-tab drift either way
// and stays byte-equal across edit and undo, while kgz review text follows it.
func TestZZTls1ReviewTextStaleAcrossEditAndUndo(t *testing.T) {
	t.Run("StuckOnLapsedAfterUndo", func(t *testing.T) {
		r := threeItems(t, -1)
		w, s := r.w, r.s
		r.mark(0, 1, 2)
		before := w.ReviewText()
		if strings.Contains(before, "\n[!] ") || strings.Count(before, "\n[x] ") != 3 {
			t.Fatalf("premise: ReviewText before edit should have 3 [x] and no [!]:\n%s", before)
		}

		tlEdit(t, r, "// Point is", "/*x*/ ")
		// Untick and re-tick item 2 so refreshReview sets rv.textDirty = true while item 1 is lapsed.
		r.mark(2)
		r.mark(2)
		if !w.rv.textDirty {
			t.Fatal("premise: expected rv.textDirty == true while item 1 is lapsed")
		}

		kgzAfterEdit := tls1KgzText(t, w, s)
		if !strings.Contains(kgzAfterEdit, "\n[!] ") || !strings.Contains(kgzAfterEdit, "\n    "+claim.ChangedShort+"\n") {
			t.Fatalf("premise: kgz review text did not show lapsed item after edit:\n%s", kgzAfterEdit)
		}
		if got := w.ReviewText(); got != before {
			t.Errorf("ReviewText changed after edit that lapsed a ticked item (with textDirty rebuild):\ngot:\n%s\nwant:\n%s", got, before)
		}

		// Undo the edit: kgz review text goes back to three [x]; ReviewText stays equal to before.
		w.setFocus(s.h, paneLeft)
		s.driver().Chord('Z', 0)
		w.setFocus(s.h, paneRight)
		r.frames()

		kgzAfterUndo := tls1KgzText(t, w, s)
		if strings.Contains(kgzAfterUndo, claim.ChangedShort) || strings.Count(kgzAfterUndo, "\n[x] ") != 3 {
			t.Fatalf("premise: kgz review text did not return to 3 [x] after undo:\n%s", kgzAfterUndo)
		}
		if got := w.ReviewText(); got != before {
			t.Errorf("ReviewText changed after undo:\ngot:\n%s\nwant:\n%s", got, before)
		}
	})

	t.Run("StuckOnReviewedAfterEdit", func(t *testing.T) {
		r := threeItems(t, -1)
		w, s := r.w, r.s
		r.mark(0, 1, 2)
		before := w.ReviewText() // clears rv.textDirty while all 3 items are clean
		if strings.Contains(before, "\n[!] ") || strings.Count(before, "\n[x] ") != 3 {
			t.Fatalf("premise: ReviewText before edit should have 3 [x] and no [!]:\n%s", before)
		}

		tlEdit(t, r, "// Point is", "/*x*/ ")
		kgzAfterEdit := tls1KgzText(t, w, s)
		if !strings.Contains(kgzAfterEdit, "\n[!] ") || !strings.Contains(kgzAfterEdit, "\n    "+claim.ChangedShort+"\n") {
			t.Fatalf("premise: kgz review text did not show lapsed item after edit:\n%s", kgzAfterEdit)
		}
		if got := w.ReviewText(); got != before {
			t.Errorf("ReviewText changed after edit that lapsed a ticked item:\ngot:\n%s\nwant:\n%s", got, before)
		}

		// Undo the edit: kgz review text goes back to three [x]; ReviewText stays equal to before.
		w.setFocus(s.h, paneLeft)
		s.driver().Chord('Z', 0)
		w.setFocus(s.h, paneRight)
		r.frames()

		kgzAfterUndo := tls1KgzText(t, w, s)
		if strings.Contains(kgzAfterUndo, claim.ChangedShort) || strings.Count(kgzAfterUndo, "\n[x] ") != 3 {
			t.Fatalf("premise: kgz review text did not return to 3 [x] after undo:\n%s", kgzAfterUndo)
		}
		if got := w.ReviewText(); got != before {
			t.Errorf("ReviewText changed after undo:\ngot:\n%s\nwant:\n%s", got, before)
		}
	})
}

package comments

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// Adversarial review of 555c9e3: comments on removed lines (the base side).

// A comment on removed lines is sent to an agent as `base="<label>"`: the
// label is how the prompt says which version the lines are from. AddBase
// refuses an empty base id but takes an empty label, and a journal record
// with one is replayed, so the agent is told base="".
func TestZZReviewPaneBaseNeedsALabel(t *testing.T) {
	b := must(OpenBook(&MemJournal{}, testOptions()))(t)
	sel := baseSel("func gone() {\n\treturn\n}\n")
	sel.Label = ""
	if v, err := b.AddBase("p.go", sel, "why?", Human); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a base side without a label was taken (label %q): %v", v.Base.Label, err)
	}
}

// When the review's base changes (a new session base, an amend), a comment
// made in base A is looked for in base B and may be found there on other
// lines. Then View.Now and Item.Now are lines of base B, but the only base
// the view and the sealed item name is A (Base.Base, Base.Label): nothing
// says which version the reported lines are lines of. Either the lines
// given must be those of the base named, or the base they are of is named.
func TestZZReviewPaneLinesOfAnotherBaseAreNamed(t *testing.T) {
	b := must(OpenBook(&MemJournal{}, testOptions()))(t)
	quote := "func gone() {\n\treturn\n}\n"
	v := must(b.AddBase("p.go", baseSel(quote), "why was this removed?", Human))(t)
	other := "// one\n// two\n// three\n" + baseText
	must(b.AttachBase("p.go", "manifest-2", other))(t)
	bt := must(b.Seal(SealOptions{}))(t)
	it := bt.Items[0]
	if it.Base == nil || it.Base.Base != "manifest-1" {
		t.Fatalf("item base: %+v", it.Base)
	}
	if it.Now == v.Anchor.Lines || it.Now == (Lines{}) {
		return // the lines given are of the base named, or none are given
	}
	raw, err := json.Marshal(it)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	ok(t, json.Unmarshal(raw, &fields))
	delete(fields, "now")
	rest, _ := json.Marshal(fields)
	if !json.Valid(rest) || !containsString(rest, "manifest-2") {
		t.Fatalf("the sealed item says lines %d-%d (status %s) and names only base %q (%s): they are lines of base manifest-2, which it does not name",
			it.Now.First, it.Now.Last, it.Status, it.Base.Base, it.Base.Label)
	}
}

func containsString(b []byte, s string) bool {
	for i := 0; i+len(s) <= len(b); i++ {
		if string(b[i:i+len(s)]) == s {
			return true
		}
	}
	return false
}

// "A journal written elsewhere cannot bring in ... a status that is not
// what it says" (validComment). The live API keeps file-side records off a
// base comment (Checkpoint has no marker for it, Reattach refuses it), but
// replay does not: an `anchored` or `reanchored` record naming a base
// comment is applied. The base text never changes, yet the comment then
// reads orphaned (text-deleted) in the very base it was made in, or loses
// the position its own validity rule requires, so that the Book's own
// compaction writes a journal the next load refuses.
func TestZZReviewPaneFileRecordsDoNotTouchABaseComment(t *testing.T) {
	quote := "func gone() {\n\treturn\n}\n"
	for _, name := range []string{"anchored", "reanchored"} {
		j := &MemJournal{}
		b := must(OpenBook(j, testOptions()))(t)
		v := must(b.AddBase("p.go", baseSel(quote), "why?", Human))(t)
		ok(t, b.Close())
		rec := record{V: recordVersion, T: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)}
		switch name {
		case "anchored":
			rec.Ev, rec.Path, rec.Hash = evAnchored, "p.go", hashString("the working file")
			rec.Marks = []savedMark{{ID: v.ID, SavedPos: SavedPos{Orphaned: true}}}
		case "reanchored":
			a := v.Anchor
			rec.Ev, rec.ID, rec.Anchor = evReanchored, v.ID, &a
		}
		line, err := json.Marshal(rec)
		ok(t, err)
		ok(t, j.Append(line))

		b = must(OpenBook(j, testOptions()))(t)
		_, found := b.Get(v.ID)
		if !found {
			t.Fatalf("%s: the comment is gone", name)
		}
		must(b.AttachBase("p.go", "manifest-1", baseText))(t)
		got, _ := b.Get(v.ID)
		if got.Status != Current || got.Now != (Lines{3, 5}) {
			t.Errorf("%s record replayed onto a base comment: in its own base it is %s (%s) at lines %+v, want current at 3-5",
				name, got.Status, got.Reason, got.Now)
		}
		if got.Base != nil && !validBase(got.Base, got.Saved) {
			t.Errorf("%s record replayed onto a base comment: it no longer has the position a base comment must have (saved %+v)", name, got.Saved)
		}
		// What the Book writes of it must load again.
		ok(t, b.Compact())
		ok(t, b.Close())
		b = must(OpenBook(j, testOptions()))(t)
		if _, found := b.Get(v.ID); !found {
			t.Errorf("%s: after compaction and reload the comment is gone (skipped: %+v)", name, b.Report().Skipped)
		}
		ok(t, b.Close())
	}
}

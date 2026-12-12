package reviewcomp

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Limit #9 (notes/KNOWN-LIMITS.md): a painted copy that moves on a reload
// while the reader stands on it leaves a ghost, and the ghost's old tint
// goes into the build's own table (builder.ghost). badgeOf checked that an
// owned tint is of this change (sameCopyFC) only in the previous build's
// table, so the file's new head took the ghost's stale endings badge.
//
// Promise: the review never shows an endings badge of an earlier version of
// a change; a moved copy's new head shows its own badge or none.

const (
	l9Mid    = "package mid\n\nfunc mid() int {\n\treturn 2\n}\n"
	l9MidOld = "package mid\n\nfunc mid() int {\n\treturn 1\n}\n"
	l9ZOld   = "package z\r\n\nfunc zf() int {\n\treturn 1\n}\n"
	// endings changed (CRLF -> LF on the package line), sorts before b_mid.go
	l9ZEndings = "package z\n\nfunc zf() int {\n\treturn 2 //nolint\n}\n"
)

type l9Rig struct {
	t    *testing.T
	src  *Source
	opts Options
	old  map[string]string
}

func newL9Rig(t *testing.T) *l9Rig {
	dCap := view.NewDocument(po4CapNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)
	o := tintOpts(tintTheme())
	o.MaxFiles = 1 // a_cap.go is live, z_file.go a copy past the cap
	return &l9Rig{t: t, src: src, opts: o,
		old: map[string]string{"a_cap.go": po4CapOld, "b_mid.go": l9MidOld, "z_file.go": l9ZOld}}
}

// load shows z_file.go as z, with the reader on z_file.go's card when
// onZ, painted and settled when paint.
func (r *l9Rig) load(z string, onZ, paint bool) {
	r.t.Helper()
	doc := buildReviewDocWithDeletes(r.t, r.old, map[string]string{"a_cap.go": po4CapNew, "b_mid.go": l9Mid, "z_file.go": z})
	o := r.opts
	if onZ {
		o.Reader = po5CardOf(r.t, r.src.Current(), "z_file.go")
	}
	r.opts = o
	r.src.Update(doc, o)
	if paint {
		po5PaintCopy(r.t, r.src.Current(), "z_file.go")
		settle(r.t, r.src, doc, o)
		r.src.Update(doc, o) // a full build: a Patch is refused while a ghost stands
	}
}

func (r *l9Rig) want(what, badge string) {
	r.t.Helper()
	got := po4HeadBadges(r.src.Current(), "z_file.go")
	if len(got) == 0 {
		r.t.Fatalf("%s: no head for z_file.go", what)
	}
	for _, b := range got {
		if b != badge {
			r.t.Errorf("%s: z_file.go head badge %q, want %q (all heads %q)", what, b, badge, got)
		}
	}
}

func TestLimit9MovedCopyNeverTakesGhostBadge(t *testing.T) {
	r := newL9Rig(t)
	r.load(l9ZEndings, false, true)
	r.want("premise, painted copy", "line endings changed")

	// endings restored, //nolint dropped: the change moves after b_mid.go
	r.load("package z\r\n\nfunc zf() int {\n\treturn 3\n}\n", true, false)
	if len(r.src.ghosts) == 0 {
		t.Fatal("premise: no ghost for the moved z_file.go")
	}
	r.want("unpainted new head beside a ghost", "")
	r.load("package z\r\n\nfunc zf() int {\n\treturn 3\n}\n", false, true)
	if len(r.src.ghosts) == 0 {
		t.Fatal("premise: the ghost went away")
	}
	r.want("painted new head beside a ghost, full reload", "")
}

// The new version really changes endings where the ghost's did not: its
// own badge once painted, none before (a copy head shows none before paint).
func TestLimit9MovedCopyRealEndingsChangeKeepsOwnBadge(t *testing.T) {
	r := newL9Rig(t)
	r.load("package z\r\n\nfunc zf() int {\n\treturn 3\n}\n", false, true) // after b_mid.go
	r.want("premise, painted copy without an endings change", "")
	z2 := "package z\n\nfunc zf() int {\n\treturn 4\n}\n" // its endings item ranked first, before b_mid.go
	r.load(z2, true, false)
	if len(r.src.ghosts) == 0 {
		t.Fatal("premise: no ghost for the moved z_file.go")
	}
	r.want("unpainted new head", "")
	r.load(z2, false, true)
	r.want("painted new head", "line endings changed")
}

// A copy that does not move keeps its badge across reloads.
func TestLimit9UnmovedCopyKeepsBadge(t *testing.T) {
	r := newL9Rig(t)
	r.load(l9ZEndings, false, true)
	r.load(l9ZEndings, true, false)
	if len(r.src.ghosts) != 0 {
		t.Fatal("premise: a ghost for an unchanged copy")
	}
	r.want("same change reloaded", "line endings changed")
	// the change moves nowhere but another file changes
	r.old["b_mid.go"] = "package mid\n\nfunc mid() int {\n\treturn 0\n}\n"
	r.load(l9ZEndings, true, false)
	r.want("another file changed", "line endings changed")
}

// Two ghosts of one file: the reader follows the copy across two moves.
func TestLimit9TwoGhostsOneFile(t *testing.T) {
	r := newL9Rig(t)
	r.load(l9ZEndings, false, true)
	r.load("package z\r\n\nfunc zf() int {\n\treturn 3\n}\n", true, true)
	r.want("painted second version beside a ghost", "")
	// back before b_mid.go, endings as at base: both ghosts' tints are stale
	z3 := "package z\r\n\nfunc zf() int {\n\treturn 4 //nolint\n}\n"
	r.load(z3, true, false)
	n := 0
	for _, g := range r.src.ghosts {
		if g.path == "z_file.go" {
			n++
		}
	}
	if n < 2 {
		t.Fatalf("premise: %d ghosts of z_file.go, want 2", n)
	}
	r.want("unpainted head beside two ghosts", "")
	r.load(z3, false, true)
	r.want("painted head beside two ghosts", "")
}

// l9LastCard is the card of z_file.go's last item.
func l9LastCard(snap *Snapshot) view.ItemID {
	var card view.ItemID
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind == view.Header && it.Head != nil && it.Head.Kind == view.HeadItem {
			if ri := snap.ItemOf(it.ID); ri != nil && ri.NewPath == "z_file.go" {
				card = it.ID
			}
		}
	}
	return card
}

// loadAt is load with the reader on card.
func (r *l9Rig) loadAt(z string, card view.ItemID, paint bool) {
	r.t.Helper()
	doc := buildReviewDocWithDeletes(r.t, r.old, map[string]string{"a_cap.go": po4CapNew, "b_mid.go": l9Mid, "z_file.go": z})
	r.opts.Reader = card
	r.src.Update(doc, r.opts)
	if paint {
		po5PaintCopy(r.t, r.src.Current(), "z_file.go")
		settle(r.t, r.src, doc, r.opts)
		r.src.Update(doc, r.opts)
	}
}

// Round 1: a split copy (endings item, b_mid.go, code item) whose base
// moves under the same text: the code item moves before b_mid.go as one
// item with no endings change, leaving a ghost that shares its document.
func TestLimit9SplitCopyBaseMovesDropsGhostBadge(t *testing.T) {
	r := newL9Rig(t)
	r.old["z_file.go"] = "package z\r\n\nfunc zf() int {\n\treturn 0\n}\n"
	r.load(l9ZEndings, false, true)
	if n := len(po4HeadBadges(r.src.Current(), "z_file.go")); n < 2 {
		t.Fatalf("premise: %d heads of z_file.go, want a split", n)
	}
	r.want("premise, painted split copy", "line endings changed")
	r.old["z_file.go"] = "package z\n\nfunc zf() int {\n\treturn 1\n}\n"
	r.loadAt(l9ZEndings, l9LastCard(r.src.Current()), false)
	if len(r.src.ghosts) == 0 {
		t.Fatal("premise: no ghost")
	}
	r.want("unpainted head", "")
	r.loadAt(l9ZEndings, 0, true)
	r.want("painted head", "")
	// and back: the base moves again, the copy splits and moves past the
	// ghost; its real badge shows once painted
	r.old["z_file.go"] = "package z\r\n\nfunc zf() int {\n\treturn 5\n}\n"
	r.loadAt(l9ZEndings, po5CardOf(t, r.src.Current(), "z_file.go"), false)
	// same text: the copy keeps its painted document, and its own tint
	// (of this change) says the real badge at once
	r.want("split heads on the painted document", "line endings changed")
	r.loadAt(l9ZEndings, 0, true)
	r.want("painted split heads", "line endings changed")
}

// A moved copy whose line 2 goes LF to CRLF with a code change (both sides
// partly CRLF) is tinted: its own badge once painted, not its ghost's.
// With no code change it cannot be tinted (the stated limit): no badge.
func TestLimit9PartlyCRLFMovedCopy(t *testing.T) {
	for _, tc := range []struct{ name, z2, want string }{
		{"with_code_change", "package z\r\n\r\nfunc zf() int {\n\treturn 3\n}\n", "line endings changed"},
		{"endings_only_untintable", "package z\r\n\r\nfunc zf() int {\n\treturn 1\n}\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newL9Rig(t)
			r.load(l9ZEndings, false, true) // split: endings item, b_mid.go, code item
			r.want("premise, painted copy", "line endings changed")
			r.loadAt(tc.z2, l9LastCard(r.src.Current()), false)
			if len(r.src.ghosts) == 0 {
				t.Fatal("premise: no ghost")
			}
			r.want("unpainted head", "")
			r.loadAt(tc.z2, 0, true)
			r.want("painted head", tc.want)
		})
	}
}

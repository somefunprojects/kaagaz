package serve

// Review (Fable, rv/fable-lookup), R64 across the walk and the front's
// "last sent" table (folder.sent, lookup/front feed and asIs).
//
// folder.sent records the bytes the WALK read for each Go file, not the
// bytes gopls read when it was told. gopls reads the disk itself, a moment
// later. A write that lands between the walk's read and gopls's read leaves
// the table saying "gopls holds W" while gopls holds G. That lookup itself
// is safe (finish sees the disk moved: FedMoved). But when the file then
// returns to W (an agent's edit undone, a checkout back), every later walk
// reads W, the table says nothing changed, gopls is told nothing and keeps
// G: its lines are judged against W's bytes, and a line that spells the
// same name there is shown as the fresh definition. It stays so until the
// file changes again or gopls restarts.
//
// The order is forced at the hand-off, not found by repeats: the walk
// (Workspace.Refresh) and the question (Handle.Definition with that
// snapshot) are the two steps of service.Lookup, made here one after the
// other with the write between them.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

func TestZZFabLookup1SentTableTrustsWalkBytesGoplsNeverRead(t *testing.T) {
	const (
		use = "package p\n\nvar _ = A{}.Do\n" // Do at 3:13
		// A.Do on line 6, B.Do on line 7
		first = "package p\n\ntype A struct{}\ntype B struct{}\n\nfunc (A) Do() {}\nfunc (B) Do() {}\n"
		// the same, one comment more at the end: what the walk reads (W)
		walked = first + "\n// touched\n"
		// the two methods swapped: what gopls reads (G). A.Do on line 7
		swapped = "package p\n\ntype A struct{}\ntype B struct{}\n\nfunc (B) Do() {}\nfunc (A) Do() {}\n"
	)
	r := newFastRepo(t, map[string]string{"go.mod": afMod, "a.go": use, "x.go": first})
	r.warm("a.go", 3, 13, "Do", "x.go:6")
	ctx := context.Background()

	// One lookup, a write landing between its walk and its question.
	r.put("x.go", walked)
	snap, err := r.ws.Refresh(ctx) // the walk reads W
	if err != nil {
		t.Fatal(err)
	}
	r.put("x.go", swapped) // an agent writes G
	at := lookup.Loc{Path: filepath.Join(r.root, "a.go"), Line: 3, Col: 13}
	if _, err := r.h.Definition(ctx, at, snap); err != nil { // gopls is told x.go changed and reads G
		t.Fatal(err)
	}
	r.put("x.go", walked) // the edit is undone: the disk is W again

	// Every later question. The disk says A.Do is on line 6.
	v := r.today("a.go", 3, 13, "Do")
	if got := hitsOf(v); got != "x.go:6" {
		t.Errorf("walk-first, the disk back at the bytes the walk read: hits %q, stale %v, notes %q\n"+
			"want x.go:6 (func (A) Do, as the disk has it); x.go:7 is func (B) Do, from text gopls read and the disk no longer has, not marked", got, v.Stale, v.Notes)
	}
	fv, conf := r.fast("a.go", 3, 13, "Do")
	if got := hitsOf(fv); got != "x.go:6" {
		same := false
		if conf != nil {
			_, same, _ = conf(ctx)
		}
		t.Errorf("answer-first: hits %q, stale %v, a confirm %v that says same %v\nwant x.go:6, or a mark", got, fv.Stale, conf != nil, same)
	}
}

package lookup_test

// Another process holds the repo's gopls (R49a, ErrElsewhere): definitions
// and by-name references answer from the index by name, saying why; a
// definition click's walk says "walked: gopls elsewhere". References, by
// name or at a position, list the definitions with a Fallback saying they
// are not references. Implementations stay refusals.

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// elsewhereLS is the front of a second process: DefinitionAsIs finds the
// lock held (front heldElsewhere), every question asked of it says ErrElsewhere.
type elsewhereLS struct{ fakels.LS }

func (e *elsewhereLS) DefinitionAsIs(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{}, ErrElsewhere
}

func (e *elsewhereLS) Implementations(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{}, ErrElsewhere
}

func elsewhereFx(t *testing.T) (*fx, *elsewhereLS) {
	t.Helper()
	f := newFx(t, nil)
	ls := &elsewhereLS{}
	ls.Any = &fakels.Reply{Err: ErrElsewhere}
	f.svc = New(f.ws, ls)
	return f, ls
}

// the definition of ItemID: a.go:3:6 ("type ItemID int").
func isItemIDDef(res *Result) bool { return isItemIDAs(res, ErrElsewhere.Error()) }

func isItemIDAs(res *Result, why string) bool {
	return res.Layer == index.LayerIndex && res.Fallback == why && len(res.Hits) == 1 && res.Notes[0] == why &&
		res.Hits[0].Path == "a.go" && res.Hits[0].Line == 3 && res.Hits[0].Col == 6
}

func TestZZElsewhereDefAnswersFromTheIndex(t *testing.T) {
	f, ls := elsewhereFx(t)
	use := &Pos{Path: "a.go", Line: 7, Col: 12} // "func Use() ItemID"
	for name, r := range map[string]Request{
		"by name (kgz def)":               {Kind: KindDef, Name: "ItemID"},
		"qualified name":                  {Kind: KindDef, Name: "m.ItemID"},
		"click, name sent":                {Kind: KindDef, Pos: use, Name: "ItemID"},
		"click, no name: read at a saved": {Kind: KindDef, Pos: use},
	} {
		res := f.lookup(r)
		if !isItemIDDef(res) || res.Hits[0].Disk == (workspace.Blob{}) {
			t.Fatalf("%s: %+v", name, res)
		}
		if res.Notes[0] != ErrElsewhere.Error() || !hasNote(res, "matched by name") || slices.ContainsFunc(res.Notes, func(n string) bool { return strings.HasPrefix(n, NoteWalked) }) {
			t.Fatalf("%s: notes %q", name, res.Notes)
		}
	}
	if n := len(ls.Calls()); n != 4 { // gopls is asked each time: the next question may take the lock
		t.Fatalf("asked %d times, want 4", n)
	}
}

// Unsaved buffers: the name comes from the buffer (Request.Name); the index
// reads the disk, so a hit in an unsaved file is stale and the note says so.
// With no name, a position in an unsaved file is never read on disk.
func TestZZElsewhereUnsavedBuffer(t *testing.T) {
	f, _ := elsewhereFx(t)
	dirty := map[string]int64{"a.go": 3}
	res := f.lookup(Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 7, Col: 12}, Name: "ItemID", Dirty: dirty})
	if !isItemIDDef(res) || !res.Hits[0].Stale || !res.Stale || !hasNote(res, "1 unsaved files not searched") {
		t.Fatalf("named: %+v", res)
	}
	res = f.lookup(Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 7, Col: 12}, Dirty: dirty})
	if res.Layer != "" || len(res.Hits) != 0 || res.Fallback != ErrElsewhere.Error() {
		t.Fatalf("unnamed: %+v", res)
	}
}

func TestZZElsewhereRefsAndImpl(t *testing.T) {
	f, _ := elsewhereFx(t)
	for name, r := range map[string]Request{ // the definition, the strip's line saying these are not references
		"kgz refs":           {Kind: KindRefs, Name: "ItemID"},
		"refs at a position": {Kind: KindRefs, Pos: &Pos{Path: "a.go", Line: 7, Col: 12}, Name: "ItemID"},
	} {
		if res := f.lookup(r); !isItemIDAs(res, NoteRefsElsewhere) || hasNote(res, NoteCandidates) {
			t.Fatalf("%s: %+v", name, res)
		}
	}
	res := f.lookup(Request{Kind: KindImpl, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}, Name: "ItemID"})
	if res.Layer != "" || len(res.Hits) != 0 || res.Fallback != ErrElsewhere.Error() {
		t.Fatalf("implementations: %+v", res)
	}
}

// Not elsewhere: the cap's busy start stays its own refusal, no index answer.
func TestZZElsewhereNotTheCap(t *testing.T) {
	f := newFx(t, nil)
	f.ls.Any = &fakels.Reply{Err: &RetryError{Reason: "waiting for a free slot (3 of 3 running)"}}
	res := f.lookup(Request{Kind: KindDef, Name: "ItemID"})
	if res.Layer != "" || len(res.Hits) != 0 || res.Fallback != "gopls waiting for a free slot (3 of 3 running)" {
		t.Fatalf("%+v", res)
	}
}

// Answer first in the second process: gopls is not running here, the
// click walks at once (never waits on gopls) and the index answers.
func TestZZElsewhereFastWalks(t *testing.T) {
	f, _ := elsewhereFx(t)
	if _, err := f.ws.Refresh(context.Background()); err != nil { // a last walk to answer from
		t.Fatal(err)
	}
	fast := f.svc.(Fast)
	for name, r := range map[string]Request{
		"saved":   {Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 7, Col: 12}, Name: "ItemID", Budget: time.Minute},
		"unsaved": {Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 7, Col: 12}, Name: "ItemID", Budget: time.Minute, Dirty: map[string]int64{"a.go": 2}},
	} {
		begun := time.Now()
		res, conf, err := fast.LookupFast(context.Background(), r)
		if err != nil || conf != nil || !isItemIDDef(res) || time.Since(begun) > 10*time.Second {
			t.Fatalf("%s: %+v %v %v", name, res, conf != nil, err)
		}
		if last := res.Notes[len(res.Notes)-1]; last != NoteWalkedElsewhere || NoteWalkedElsewhere != "walked: gopls elsewhere" {
			t.Fatalf("%s: notes %q", name, res.Notes)
		}
	}
}

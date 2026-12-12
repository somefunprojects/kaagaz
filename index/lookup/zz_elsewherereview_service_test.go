package lookup_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
)

// TestZZElsewhereReviewRefsZeroDefsDoesNotClaimDefinitionsShown reproduces a
// false Fallback from service.elsewhere (index/lookup/service.go:361-366):
// when Find References is asked at a position on an identifier with no
// package-level Go definition in the index (for example a local variable,
// parameter, or stdlib symbol), index.Definitions returns 0 hits, yet
// elsewhere still sets Fallback to NoteRefsElsewhere ("references need gopls
// (in the other window): definitions shown"), claiming definitions were shown
// when none exist.
func TestZZElsewhereReviewRefsZeroDefsDoesNotClaimDefinitionsShown(t *testing.T) {
	f := newFx(t, map[string]string{
		"local.go": "package m\n\nfunc useLocal() int {\n\tlocalVar := 1\n\treturn localVar\n}\n",
	})
	ls := &elsewhereLS{}
	ls.Any = &fakels.Reply{Err: ErrElsewhere}
	f.svc = New(f.ws, ls)

	res := f.lookup(Request{
		Kind: KindRefs,
		Pos:  &Pos{Path: "local.go", Line: 5, Col: 9},
		Name: "localVar",
	})
	if len(res.Hits) != 0 {
		t.Fatalf("expected 0 index definitions for local variable, got %d: %+v", len(res.Hits), res.Hits)
	}
	if strings.Contains(res.Fallback, "definitions shown") {
		t.Fatalf("0 hits returned, yet Fallback claims definitions were shown: %q (notes=%q)", res.Fallback, res.Notes)
	}
}

// TestZZElsewhereReviewWalkedEmptyNoteAddsNone reproduces Walked ignoring an
// empty note argument (index/lookup/service.go:207-215): Walked is documented
// as `"" adds none`, and LookupFast passes why="" for a by-name KindDef
// (r.Pos == nil, not a click walk). Because Walked rewrites note to
// NoteWalkedElsewhere before checking note != "", both Walked(res, "") and
// LookupFast on a by-name KindDef append "walked: gopls elsewhere".
func TestZZElsewhereReviewWalkedEmptyNoteAddsNone(t *testing.T) {
	f, _ := elsewhereFx(t)
	if _, err := f.ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	t.Run("direct Walked with empty note", func(t *testing.T) {
		plain := f.lookup(Request{Kind: KindDef, Name: "ItemID"})
		if plain.Layer != index.LayerIndex || plain.Fallback != ErrElsewhere.Error() {
			t.Fatalf("unexpected plain lookup result: %+v", plain)
		}
		before := slices.Clone(plain.Notes)
		got := Walked(plain, "")
		if !slices.Equal(got.Notes, before) {
			t.Fatalf("Walked(res, \"\") modified notes: got %q, want %q", got.Notes, before)
		}
	})

	t.Run("LookupFast by name (Pos == nil)", func(t *testing.T) {
		res, conf, err := f.svc.(Fast).LookupFast(context.Background(), Request{
			Kind:   KindDef,
			Name:   "ItemID",
			Budget: time.Minute,
		})
		if err != nil || conf != nil {
			t.Fatalf("LookupFast by name: conf=%v err=%v", conf != nil, err)
		}
		if slices.ContainsFunc(res.Notes, func(n string) bool { return strings.HasPrefix(n, NoteWalked) }) {
			t.Fatalf("by-name LookupFast appended walk note: %q", res.Notes)
		}
	})
}

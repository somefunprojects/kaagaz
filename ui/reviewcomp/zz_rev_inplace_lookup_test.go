package reviewcomp

// Fresh review of R103 Stage 0 part 3 (7d29c99e): the patch's lookups
// (pmap) are laid over the last full build's and never take an entry out.
// An item that left the review must not be reachable from the composite
// shown, and an agent streaming edits for a long session (no cmd-R, no
// ghost: nothing builds whole) must not grow what the composite holds
// with every reload.

import (
	"math/rand"
	"runtime"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

func TestZZRevInplaceLookupsBoundedOver1000Reloads(t *testing.T) {
	t.Run("10x2", func(t *testing.T) { revLookups(t, false, 10, 2) })
	t.Run("3x40", func(t *testing.T) { revLookups(t, false, 3, 40) })
}

// The same reloads, each built whole: what the session and fixture grow
// by alone (the heap's control).
func TestZZRevInplaceLookupsControlWhole(t *testing.T) {
	t.Run("10x2", func(t *testing.T) { revLookups(t, true, 10, 2) })
	t.Run("3x40", func(t *testing.T) { revLookups(t, true, 3, 40) })
}

func revLookups(t *testing.T, whole bool, n, hunks int) {
	fx := newFixture(t, n, hunks)
	src := New(fx.bufs)
	t.Cleanup(src.Close)
	o := Options{}
	src.Update(fx.sess.Doc(), o)
	r := rand.New(rand.NewSource(3))
	var goneHeads []view.ItemID
	var goneContents []reviewdoc.ContentID
	heap := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	var h100 uint64
	for i := 1; i <= 1000; i++ {
		before := src.Current()
		plan := fx.edit(r, 0) // the agent writes file 0 again: its items new
		var res ReloadResult
		ok := true
		if whole {
			src.Update(plan.To(), o)
		} else {
			res, ok = src.PatchReload(o, plan)
		}
		if !ok {
			t.Fatalf("reload %d refused: %q", i, src.Refusal())
		}
		for _, c := range res.Gone {
			if hd, ok := before.Head(c); ok {
				goneHeads = append(goneHeads, hd)
				goneContents = append(goneContents, c)
			}
		}
		if i == 100 {
			h100 = heap()
		}
	}
	cur := src.Current()
	h1000 := heap()
	if whole {
		t.Logf("built whole each reload: heap %d KB at 100 reloads, %d KB at 1000", h100/1024, h1000/1024)
		return
	}
	t.Logf("items shown %d; lookups held: ids %d, contents %d; heap %d KB at 100 reloads, %d KB at 1000", cur.Len(), cur.ids.n, cur.cons.n, h100/1024, h1000/1024)
	// stale entries must not be reachable
	if len(goneHeads) == 0 {
		t.Fatal("premise: items left the review")
	}
	for k, hd := range goneHeads {
		if _, still := cur.Doc.Item(goneContents[k]); still {
			continue
		}
		// (a head's ID names its place: a new item in the same place has it)
		if it := cur.ItemOf(hd); it != nil {
			if _, in := cur.Doc.Item(it.Content); !in {
				t.Fatalf("a row resolves to item %x, which left the review", it.Content[:4])
			}
		}
		if _, ok := cur.Head(goneContents[k]); ok {
			t.Fatal("an item that left the review has a head")
		}
	}
	// what the composite holds: of the items it shows, not of every
	// item a reload ever showed
	if limit := 4*cur.Len() + 64; cur.ids.n > limit || cur.cons.n > limit {
		t.Errorf("after 1000 reloads of one file the lookups hold %d IDs and %d contents for %d rows shown (limit %d): every reload's items stay reachable (with their segments, stores and excerpts) until a full build", cur.ids.n, cur.cons.n, cur.Len(), limit)
	}
	if h1000 > 2*h100+(4<<20) {
		t.Errorf("heap grows with reloads: %d KB at 100, %d KB at 1000", h100/1024, h1000/1024)
	}
	// which holds it: the lookups laid over the full build's (diagnosis
	// only: the composite is not used after this)
	src.mu.Lock()
	src.cur.ids, src.cur.cons = nil, nil
	src.mu.Unlock()
	t.Logf("heap with the snapshot's lookups let go: %d KB", heap()/1024)
}

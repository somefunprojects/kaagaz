package lookup_test

// Review 2 of t3/def-byname-loading (46b16cef8).

import (
	"context"
	"testing"
	"time"

	. "github.com/somefunprojects/kaagaz/index/lookup"
)

// NIT: the asked file saved since the last walk, gopls loaded and ready:
// LookupFast asks gopls as is (up to 1 s) only to learn it is not "not
// running"/"loading", drops that answer (the clean-tab hole) and asks
// again walk-first. Every click after a save sends gopls one wasted
// question and waits for it, up to 1 s while gopls is busy; on editor this
// click walked first at once. The front's as-is check says not running or
// loading before it asks gopls, so nothing needs the question itself.
func TestZZByNameReview2ChangedAskedFileAsksGoplsOnce(t *testing.T) {
	g, fast, ws := bnRepo(t, nil) // as is: gopls answers (Definition)
	close(g.ready)
	g.set("b.go:3:5", nil)
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	put(t, ws, "a.go", "package p\n\n// saved\nvar _ = Two\n") // saved since the walk
	res, conf, err := fast.LookupFast(context.Background(), Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 4, Col: 9}, Name: "Two", Budget: 5 * time.Second})
	if err != nil || conf != nil || places(res) != "b.go:3:5" {
		t.Fatalf("walk-first: confirm %v, %v, %+v", conf != nil, err, res)
	}
	if n := g.asked(); n != 1 {
		t.Fatalf("gopls asked %d times for one click (an as-is answer dropped, then walk-first), want 1", n)
	}
}

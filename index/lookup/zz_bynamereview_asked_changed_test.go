package lookup_test

import (
	"context"
	"testing"

	. "github.com/somefunprojects/kaagaz/index/lookup"
)

// BIG: A wrong by-name jump is silently confirmed when the asked file (a.go)
// changes on disk while gopls is loading. At click time, a.go:5:9 is a local
// variable shadowing b.go's top-level Two, so byName jumps to the wrong place
// (b.go:3:5). Before gopls answers, a.go changes on disk so a.go:5:9 now
// refers to b.go:3:5. byName's confirm runs s.Lookup on the new a.go without
// checking that at.Path is still the bytes from the click's snapshot, and
// returns same=true, silently confirming the wrong jump.
func TestZZByNameReviewAskedFileChangedDuringLoadConfirmNotSame(t *testing.T) {
	g, fast, ws := bnRepo(t, &NotAsIs{Why: "gopls loading"})
	// Line 5 col 9 is the local variable Two (defined on line 4), NOT b.go:3:5.
	put(t, ws, "a.go", "package p\n\nfunc f() {\n\tTwo := 1\n\t_ = Two\n}\n")
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	res, conf, err := fast.LookupFast(context.Background(), bnAt(5, 6, "Two"))
	byName(t, g, res, conf, err, "b.go:3:5")

	// While gopls loads, a.go changes on disk so line 5 col 6 now refers to b.go:3:5.
	put(t, ws, "a.go", "package p\n\nfunc f() {\n\t_ = 1\n\t_ = Two\n}\n")
	g.set("b.go:3:5", nil)
	close(g.ready)

	_, same, cerr := conf(context.Background())
	if cerr == nil && same {
		t.Fatal("confirm returned same=true after a.go changed on disk during gopls load, silently confirming a wrong jump")
	}
}

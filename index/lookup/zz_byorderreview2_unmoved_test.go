package lookup_test

// The promise: the "N first" text appears only when something moved first.
// Here the own package's c.go already leads the index's order (c.go, d/d.go),
// so nothing moved; the Fallback should be editor's.

import (
	"context"
	"testing"

	. "github.com/somefunprojects/kaagaz/index/lookup"
)

func TestZZByOrderReview2NoTextWhenNothingMoved(t *testing.T) {
	g, fast, _ := bnRepo(t, &NotAsIs{Why: "gopls loading"})
	res, conf, err := fast.LookupFast(context.Background(), bnAt(5, 9, "Many"))
	byName(t, g, res, conf, err, "c.go:3:6 d/d.go:3:6") // editor's order
	if res.Fallback != NoteByName {
		t.Fatalf("nothing moved, yet the Fallback is %q", res.Fallback)
	}
}

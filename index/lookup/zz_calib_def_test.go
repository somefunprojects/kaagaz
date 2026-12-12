package lookup_test

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/wire"
)

// SMALL: finish.go reads the asked identifier name from snap (disk) even when
// InBuffer is true and at.Path is in r.Dirty. When an unsaved line was added
// above the cursor in use.go, the buffer position points to a different token
// (or nothing, "}") on disk, so asked == "" and a clean saved target hit in
// b.go fails wholeIdent and is falsely flagged Stale.
//
// ev-calib: finding 5.
func TestZZCalibUnsavedGoplsCleanHitFalselyStale(t *testing.T) {
	f := newFx(t, map[string]string{
		"b.go":   "package m\n\nfunc Helper() {}\n",
		"use.go": "package m\n\nfunc Use() {\n\tHelper()\n}\n",
	})
	// Simulate 1 unsaved line inserted at the top of use.go so Helper() is
	// now on buffer line 5 col 2 (on disk, line 5 is "}").
	f.ls.On("def", f.loc("use.go", 5, 2), f.ans(f.loc("b.go", 3, 6)))
	// Port: Request.InBuffer is gone (R68). A buffer position has one way in,
	// lookupwire.DefAt, so the attack goes through it: a Request built here with a
	// Name would pass whether or not that caller sends one.
	l := lookupwire.New(f.svc, func() (map[string]int64, []string) { return map[string]int64{"use.go": 1}, nil })
	res, err := l.DefAt(context.Background(), "use.go", 5, 2, "Helper")
	if err != nil {
		t.Fatal(err)
	}
	var hits []wire.LookupHit
	for _, g := range res.Groups {
		hits = append(hits, g.Hits...)
	}
	if res.Layer != wire.LayerGopls || len(hits) != 1 {
		t.Fatalf("unexpected lookup result: layer=%v hits=%d notes=%q", res.Layer, len(hits), res.Notes)
	}
	if res.Stale || hits[0].Stale {
		t.Fatalf("clean saved hit falsely flagged stale: res.Stale=%v hit.Stale=%v notes=%q", res.Stale, hits[0].Stale, res.Notes)
	}
}

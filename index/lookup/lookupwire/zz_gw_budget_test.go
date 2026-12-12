package lookupwire

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/wire"
)

// Attack: the promise states symbol lookups at a position (Def, Refs, Impl,
// cmd-click) wait for gopls for up to 30 s (wire.DefaultBudget). At/DefAt
// currently leave Budget as 0, so a hung gopls in the editor waits forever.
func TestZZGWAtSetsDefaultBudget(t *testing.T) {
	f := &fakeService{res: &lookup.Result{}}
	l := New(f, nil)
	ctx := context.Background()
	for _, k := range []lookup.Kind{lookup.KindDef, lookup.KindRefs, lookup.KindImpl} {
		if _, err := l.At(ctx, k, "a.go", 1, 2, "x"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.DefAt(ctx, "a.go", 1, 2, "x"); err != nil {
		t.Fatal(err)
	}
	for i, r := range f.got {
		if r.Budget != wire.DefaultBudget {
			t.Errorf("call %d (%v): Budget = %v, want %v (30s bound on hung gopls)", i, r.Kind, r.Budget, wire.DefaultBudget)
		}
	}
}

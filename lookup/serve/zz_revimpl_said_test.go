package serve

// Reviewer (rev-nav-impl): gopls is up and answered, with an error about
// the name (a var, a keyword): the line must not say "needs gopls", a claim
// that is false (promise 2 is for gopls off, warming, slow, elsewhere,
// crashed). Every non-gopls-layer result is worded as "needs gopls" today.

import (
	"errors"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

func TestZZRevImplGoplsAnsweredWithAnErrorIsNotNeedsGopls(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
	}{
		{"no identifier (gopls up)", lookup.ErrNoIdent},
		{"not a type or method (gopls up)", errors.New("gopls: x is a var, not a type or method")},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := implWindow(t)
			w.withBudget(&implGopls{refsGopls: refsGopls{root: w.top, err: c.err}})
			msg := w.impl(strings.Index(implSrc, "Shape") + 1)
			if strings.Contains(msg, "needs gopls") {
				t.Fatalf("gopls answered, the line says it is needed: %q", msg)
			}
		})
	}
}

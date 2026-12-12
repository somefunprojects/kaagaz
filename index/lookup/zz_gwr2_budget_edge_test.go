package lookup_test

import (
	"context"
	"strings"
	"testing"
	"time"

	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

type edgeErrLS struct {
	err error
}

func (e edgeErrLS) Definition(ctx context.Context, _ Loc, _ *workspace.Snapshot) (Answer, error) {
	<-ctx.Done()
	return Answer{}, e.err
}

func (e edgeErrLS) References(ctx context.Context, _ Loc, _ *workspace.Snapshot) (Answer, error) {
	<-ctx.Done()
	return Answer{}, e.err
}

// Attack: service.go askGopls checks `timedOut := err != nil && gctx.Err() != nil`
// before inspecting err. When the budget expires at the edge (or was already spent
// by feed/Refresh) and the Answerer returns a non-timeout error like ErrIndexOnly,
// ErrOff, or ErrNoIdent, askGopls misclassifies it as TimedOut ("gopls did not
// answer within ...: ask again").
func TestZZGWR2BudgetExpiryEdgeMisclassifiesNonTimeoutError(t *testing.T) {
	f := newFx(t, nil)
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"ErrIndexOnly", ErrIndexOnly},
		{"ErrOff", ErrOff},
		{"ErrNoIdent", ErrNoIdent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := New(f.ws, edgeErrLS{err: tc.err})
			res, err := svc.Lookup(context.Background(), Request{
				Kind:   KindDef,
				Pos:    &Pos{Path: "a.go", Line: 3, Col: 6},
				Budget: 5 * time.Millisecond,
			})
			if err != nil {
				t.Fatalf("Lookup error: %v", err)
			}
			if res.TimedOut {
				t.Fatalf("%s at budget edge misclassified as TimedOut: fallback=%q", tc.name, res.Fallback)
			}
			if !strings.Contains(res.Fallback, tc.err.Error()) {
				t.Fatalf("%s fallback=%q, want %q", tc.name, res.Fallback, tc.err.Error())
			}
		})
	}
}

package lookup_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

type gwr3EdgeLS struct {
	fn func(ctx context.Context) (Answer, error)
}

func (e gwr3EdgeLS) Definition(ctx context.Context, _ Loc, _ *workspace.Snapshot) (Answer, error) {
	return e.fn(ctx)
}

func (e gwr3EdgeLS) References(ctx context.Context, _ Loc, _ *workspace.Snapshot) (Answer, error) {
	return e.fn(ctx)
}

// Answer arriving at the exact instant the budget context expires is still an answer.
func TestZZGWR3AnswerAtBudgetEdgeStillLands(t *testing.T) {
	f := newFx(t, nil)
	ls := gwr3EdgeLS{
		fn: func(ctx context.Context) (Answer, error) {
			<-ctx.Done()
			return Answer{
				Locs:  []Loc{f.loc("a.go", 3, 6)},
				Build: "darwin/arm64",
			}, nil
		},
	}
	svc := New(f.ws, ls)
	res, err := svc.Lookup(context.Background(), Request{
		Kind:   KindDef,
		Pos:    &Pos{Path: "a.go", Line: 5, Col: 18},
		Budget: 15 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.TimedOut || res.Layer != index.LayerLanguageServer || len(res.Hits) != 1 {
		t.Fatalf("answer at edge dropped: timedOut=%v layer=%q hits=%d fb=%q", res.TimedOut, res.Layer, len(res.Hits), res.Fallback)
	}
}

// Error classification at the budget edge (when gctx.Err() != nil): only
// context errors become TimedOut; non-timeout errors keep their reasons;
// a context.Canceled returned by the Answerer BEFORE gctx expires is a gopls error.
func TestZZGWR3ErrorClassificationAtBudgetEdge(t *testing.T) {
	f := newFx(t, nil)

	edgeCases := []struct {
		name     string
		err      error
		waitEdge bool
		wantTO   bool
		wantLyr  index.Layer
		wantSub  string
	}{
		{"DeadlineExceeded at edge", context.DeadlineExceeded, true, true, "", NoteNotReady},
		{"Canceled at edge", context.Canceled, true, true, "", NoteNotReady},
		{"ErrOff at edge", ErrOff, true, false, "", ErrOff.Error()},
		{"ErrIndexOnly at edge", ErrIndexOnly, true, false, "", ErrIndexOnly.Error()},
		{"ErrNoIdent at edge", ErrNoIdent, true, false, index.LayerLanguageServer, ErrNoIdent.Error()},
		{"ErrElsewhere at edge", ErrElsewhere, true, false, index.LayerIndex, ErrElsewhere.Error()}, // the index answers by name (lookup-elsewhere-walk)
		{"ErrNoFolder at edge", ErrNoFolder, true, false, "", ErrNoFolder.Error()},
		{"RetryError at edge", &RetryError{Reason: "crashed"}, true, false, "", "crashed"},
		{"gopls RPC error at edge", errors.New("gopls: bad type"), true, false, index.LayerLanguageServer, "gopls error: bad type"},
		{"Canceled before edge", context.Canceled, false, false, index.LayerLanguageServer, "gopls error: context canceled"},
	}

	for _, tc := range edgeCases {
		t.Run(tc.name, func(t *testing.T) {
			ls := gwr3EdgeLS{
				fn: func(ctx context.Context) (Answer, error) {
					if tc.waitEdge {
						<-ctx.Done()
					}
					return Answer{}, tc.err
				},
			}
			svc := New(f.ws, ls)
			// A case that waits for the edge meets it at any budget; the one that answers
			// before it must not race a 15 ms budget (it lost under load: 2 land tries).
			budget := 15 * time.Millisecond
			if !tc.waitEdge {
				budget = time.Minute
			}
			res, err := svc.Lookup(context.Background(), Request{
				Kind:   KindDef,
				Pos:    &Pos{Path: "a.go", Line: 5, Col: 18},
				Budget: budget,
			})
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if res.TimedOut != tc.wantTO {
				t.Fatalf("TimedOut=%v, want %v (fb=%q)", res.TimedOut, tc.wantTO, res.Fallback)
			}
			if res.Layer != tc.wantLyr {
				t.Fatalf("Layer=%q, want %q (fb=%q)", res.Layer, tc.wantLyr, res.Fallback)
			}
			if !strings.Contains(res.Fallback, tc.wantSub) {
				t.Fatalf("Fallback=%q, want substring %q", res.Fallback, tc.wantSub)
			}
		})
	}
}

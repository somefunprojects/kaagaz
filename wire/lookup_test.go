package wire

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeLookups is an editor that answers lookups.
type fakeLookups struct {
	*fakeEditor
	mu    sync.Mutex
	syms  []SymbolRequest
	srch  []SearchRequest
	block chan struct{}
	res   LookupResult
}

func (f *fakeLookups) Search(ctx context.Context, r SearchRequest) (LookupResult, error) {
	if r.Pattern == "" {
		return LookupResult{}, Errorf(CodeBadRequest, "empty pattern")
	}
	f.mu.Lock()
	f.srch = append(f.srch, r)
	f.mu.Unlock()
	return f.res, nil
}

func (f *fakeLookups) sym(ctx context.Context, r SymbolRequest) (LookupResult, error) {
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return LookupResult{}, ctx.Err()
		}
	}
	f.mu.Lock()
	f.syms = append(f.syms, r)
	f.mu.Unlock()
	return f.res, nil
}

func (f *fakeLookups) Refs(ctx context.Context, r SymbolRequest) (LookupResult, error) {
	return f.sym(ctx, r)
}

func (f *fakeLookups) Def(ctx context.Context, r SymbolRequest) (LookupResult, error) {
	return f.sym(ctx, r)
}

func sampleResult() LookupResult {
	return LookupResult{
		Layer: LayerGopls, Build: "darwin/arm64",
		Groups: []HitGroup{
			{Group: "code", Count: 2, Hits: []LookupHit{
				{Path: "a.go", Line: 3, Col: 6, Text: "type T struct{}", Group: "code", Classified: true},
				{Path: "b.go", Line: 9, Col: 2, Text: "var x T", Group: "code", Stale: true},
			}},
			{Group: "tests", Count: 1, Hits: []LookupHit{{Path: "a_test.go", Line: 1, Col: 1, Text: "T{}", Group: "tests", Test: true, Classified: true}}},
			{Group: "strings and comments", Hits: []LookupHit{}},
		},
		Partial:    true,
		Dropped:    4,
		NotCovered: 1,
		Notes:      []string{"1 file not covered (build constraints)"},
		Checked:    time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC),
	}
}

func TestLookupsOverEachTransport(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		f := &fakeLookups{fakeEditor: newFake(), res: sampleResult()}
		c := dial(t, tr, f)
		v, err := c.Refs(ctx5(t), SymbolRequest{Name: "ItemID", Limit: 5, BudgetMS: 250})
		if err != nil {
			t.Fatal(err)
		}
		if v.Layer != LayerGopls || len(v.Groups) != 3 || v.Groups[0].Count != 2 || len(v.Groups[0].Hits) != 2 ||
			!v.Groups[0].Hits[1].Stale || v.Dropped != 4 || !v.Partial || !v.Checked.Equal(f.res.Checked) {
			t.Fatalf("answer changed crossing: %+v", v)
		}
		if g := f.syms[0]; g != (SymbolRequest{Name: "ItemID", Limit: 5, BudgetMS: 250}) {
			t.Fatalf("request changed crossing: %+v", g)
		}
		if _, err := c.Def(ctx5(t), SymbolRequest{Name: "view.ItemID"}); err != nil || f.syms[1].Name != "view.ItemID" {
			t.Fatal(err, f.syms)
		}
		if _, err := c.Search(ctx5(t), SearchRequest{Pattern: "a.b", Regexp: true, IgnoreCase: true, Limit: 7}); err != nil {
			t.Fatal(err)
		}
		if s := f.srch[0]; s.Pattern != "a.b" || !s.Regexp || !s.IgnoreCase || s.Limit != 7 {
			t.Fatalf("search request changed crossing: %+v", s)
		}
		if _, err := c.Search(ctx5(t), SearchRequest{}); !errors.Is(err, ErrBadRequest) {
			t.Fatalf("empty pattern: %v", err)
		}
	})
}

// The JSON names are the contract of `dt ... --json` (note 17 §11).
func TestLookupJSONNames(t *testing.T) {
	b, _ := json.Marshal(sampleResult())
	var m map[string]any
	json.Unmarshal(b, &m)
	for _, k := range []string{"layer", "fallback", "timed_out", "build", "groups", "stale", "partial", "truncated", "changed", "dropped", "not_covered", "notes", "checked"} {
		if _, ok := m[k]; !ok {
			t.Errorf("response has no %q: %s", k, b)
		}
	}
	hit := m["groups"].([]any)[0].(map[string]any)["hits"].([]any)[0].(map[string]any)
	for _, k := range []string{"path", "line", "col", "text", "group", "test", "classified", "stale", "external", "cols_unconverted"} {
		if _, ok := hit[k]; !ok {
			t.Errorf("hit has no %q", k)
		}
	}
	b, _ = json.Marshal(SymbolRequest{Name: "x", Limit: 1, BudgetMS: 2})
	if string(b) != `{"name":"x","limit":1,"budget_ms":2}` {
		t.Errorf("symbol request: %s", b)
	}
	b, _ = json.Marshal(SearchRequest{Pattern: "p", Regexp: true, IgnoreCase: true, Limit: 3})
	if string(b) != `{"pattern":"p","regexp":true,"ignore_case":true,"limit":3}` {
		t.Errorf("search request: %s", b)
	}
}

// An editor without Lookups answers the ops unsupported; the stream goes on.
func TestLookupsUnsupportedWithoutTheInterface(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		c := dial(t, tr, newFake())
		if _, err := c.Refs(ctx5(t), SymbolRequest{Name: "T"}); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("refs: %v", err)
		}
		if _, err := c.Resolve(ctx5(t), ResolveRequest{Refs: []Ref{{Path: "a.go"}}}); err != nil {
			t.Fatalf("stream broken after unsupported: %v", err)
		}
	})
}

// An answer larger than a frame is cut to fit, said; the counts stay.
func TestLookupLargerThanAFrameIsCut(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		res := sampleResult()
		line := strings.Repeat("y", 300)
		var hits []LookupHit
		for i := range 6000 {
			hits = append(hits, LookupHit{Path: "big.go", Line: i + 1, Col: 1, Text: line, Group: "code"})
		}
		res.Groups[0] = HitGroup{Group: "code", Count: 9000, Hits: hits}
		f := &fakeLookups{fakeEditor: newFake(), res: res}
		c := dial(t, tr, f)
		v, err := c.Search(ctx5(t), SearchRequest{Pattern: "y"})
		if err != nil {
			t.Fatal(err)
		}
		n := len(v.Groups[0].Hits)
		if !v.Truncated || n == 0 || n >= 6000 || v.Groups[0].Count != 9000 || len(v.Groups[1].Hits) != 1 {
			t.Fatalf("truncated %v, %d hits sent, count %d", v.Truncated, n, v.Groups[0].Count)
		}
		if last := v.Notes[len(v.Notes)-1]; !strings.Contains(last, "not sent") {
			t.Fatalf("cut not said: %q", last)
		}
		if len(f.res.Groups[0].Hits) != 6000 || len(f.res.Notes) != 1 {
			t.Fatal("the editor's answer was changed in place")
		}
	})
}

// A lookup is cancelled with its call; the stream goes on.
func TestLookupCancelled(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		f := &fakeLookups{fakeEditor: newFake(), res: sampleResult(), block: make(chan struct{})}
		c := dial(t, tr, f)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		if _, err := c.Refs(ctx, SymbolRequest{Name: "T"}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("refs: %v", err)
		}
		close(f.block)
		if _, err := c.Def(ctx5(t), SymbolRequest{Name: "T"}); err != nil {
			t.Fatal(err)
		}
	})
}

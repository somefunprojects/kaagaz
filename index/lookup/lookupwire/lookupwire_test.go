package lookupwire

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/wire"
)

type fakeService struct {
	got []lookup.Request
	res *lookup.Result
	err error
}

func (f *fakeService) Lookup(_ context.Context, r lookup.Request) (*lookup.Result, error) {
	f.got = append(f.got, r)
	return f.res, f.err
}

func h(path string, line int, g index.Group) lookup.Hit {
	return lookup.Hit{Hit: index.Hit{Path: path, Line: line, Col: 1, Text: "x", Group: g, Classified: true}}
}

func TestRequestsAreAgents(t *testing.T) {
	f := &fakeService{res: &lookup.Result{Layer: index.LayerIndex}}
	l := New(f, nil)
	ctx := context.Background()
	if _, err := l.Refs(ctx, wire.SymbolRequest{Name: "T", Limit: 9, BudgetMS: 1500}); err != nil {
		t.Fatal(err)
	}
	r := f.got[0]
	if r.Kind != lookup.KindRefs || r.Dirty != nil || r.Budget != 1500*time.Millisecond || r.Limit != 9 ||
		r.Pos != nil || r.Name != "T" {
		t.Fatalf("refs request: %+v", r)
	}
	if _, err := l.Def(ctx, wire.SymbolRequest{Name: "view.ItemID"}); err != nil {
		t.Fatal(err)
	}
	if r := f.got[1]; r.Kind != lookup.KindDef || r.Name != "view.ItemID" || r.Pos != nil || r.Budget != wire.DefaultBudget {
		t.Fatalf("def request: %+v", r)
	}
	// cmd-click's buffer position and the name there, in-process only (R68)
	if _, err := l.DefAt(ctx, "a.go", 1, 2, "x"); err != nil {
		t.Fatal(err)
	}
	if r := f.got[2]; r.Kind != lookup.KindDef || r.Pos == nil || *r.Pos != (lookup.Pos{Path: "a.go", Line: 1, Col: 2}) || r.Name != "x" || r.Budget != wire.DefaultBudget {
		t.Fatalf("cmd-click def request: %+v", r)
	}
	f.got = f.got[:2]
	if _, err := l.Search(ctx, wire.SearchRequest{Pattern: "a+", Regexp: true, IgnoreCase: true, Limit: 4}); err != nil {
		t.Fatal(err)
	}
	if r := f.got[2]; r.Kind != lookup.KindSearch || r.Query != (index.Query{Pattern: "a+", Regexp: true, IgnoreCase: true, Limit: 4}) || r.Budget != 0 || r.Limit != 0 {
		t.Fatalf("search request: %+v", r)
	}
}

func TestErrors(t *testing.T) {
	_, reErr := regexp.Compile("(")
	for _, c := range []struct {
		err  error
		want error
	}{
		{fmt.Errorf("%w: search takes a query only", lookup.ErrBadRequest), wire.ErrBadRequest},
		{index.ErrEmptyPattern, wire.ErrBadRequest},
		{fmt.Errorf("bad pattern: %w", reErr), wire.ErrBadRequest},
		{lookup.ErrOutside, wire.ErrOutside},
	} {
		_, err := New(&fakeService{err: c.err}, nil).Search(context.Background(), wire.SearchRequest{Pattern: "p"})
		if !errors.Is(err, c.want) || err.Error() != c.err.Error() {
			t.Errorf("%v: %v", c.err, err)
		}
	}
	_, err := New(&fakeService{err: context.Canceled}, nil).Def(context.Background(), wire.SymbolRequest{Name: "x"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancel: %v", err)
	}

}

func TestConvert(t *testing.T) {
	checked := time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC)
	res := &lookup.Result{
		Layer: index.LayerLanguageServer, Build: "darwin/arm64", TimedOut: false,
		Counts: [index.NumGroups]int{3, 1, 0},
		Hits: []lookup.Hit{
			h("a.go", 1, index.GroupCode), h("a.go", 5, index.GroupCode), // limit 2: the third code hit was cut
			h("a_test.go", 2, index.GroupTests),
		},
		Notes: []string{"2 dropped: in a gitignored file"}, NotCovered: 1,
		Checked: checked, Partial: true, Truncated: true, Dropped: 2, Stale: true,
	}
	res.Hits[1].Stale = true
	res.Hits[1].Unconverted = true
	f := &fakeService{res: res}
	v, err := New(f, nil).Refs(context.Background(), wire.SymbolRequest{Name: "T", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if v.Layer != "gopls" || v.Build != "darwin/arm64" || !v.Partial || !v.Truncated || !v.Stale || v.Dropped != 2 ||
		!v.Checked.Equal(checked) || v.NotCovered != 1 || len(v.Notes) != 1 {
		t.Fatalf("flags: %+v", v)
	}
	if len(v.Groups) != 3 || v.Groups[0].Group != "code" || v.Groups[1].Group != "tests" || v.Groups[2].Group != "strings and comments" {
		t.Fatalf("groups: %+v", v.Groups)
	}
	if v.Groups[0].Count != 3 || len(v.Groups[0].Hits) != 2 || v.Groups[1].Count != 1 || len(v.Groups[1].Hits) != 1 ||
		v.Groups[2].Hits == nil || len(v.Groups[2].Hits) != 0 {
		t.Fatalf("group hits: %+v", v.Groups)
	}
	if hh := v.Groups[0].Hits[1]; !hh.Stale || !hh.ColsUnconverted || hh.Line != 5 || hh.Group != "code" {
		t.Fatalf("hit: %+v", hh)
	}

	// the index layer keeps its name; External hits keep their absolute path
	f.res = &lookup.Result{Layer: index.LayerIndex, Fallback: "gopls slow (>10s)", Counts: [index.NumGroups]int{1},
		Hits: []lookup.Hit{{Hit: index.Hit{Path: "/goroot/src/fmt/print.go", Line: 9, Col: 6}, External: true}}}
	v, _ = New(f, nil).Def(context.Background(), wire.SymbolRequest{Name: "fmt.Println"})
	if v.Layer != "index" || v.Fallback != "gopls slow (>10s)" || !v.Groups[0].Hits[0].External ||
		v.Groups[0].Hits[0].Path != "/goroot/src/fmt/print.go" || v.Notes == nil {
		t.Fatalf("index layer: %+v", v)
	}
}

// The feed runs before every request: its map is the request's Dirty, its
// notes are the answer's.
func TestFeedGivesDirty(t *testing.T) {
	f := &fakeService{res: &lookup.Result{Layer: index.LayerIndex}}
	n := 0
	l := New(f, func() (map[string]int64, []string) { n++; return map[string]int64{"a.go": int64(n)}, []string{"fed"} })
	ctx := context.Background()
	l.Search(ctx, wire.SearchRequest{Pattern: "p"})
	v, _ := l.Refs(ctx, wire.SymbolRequest{Name: "T"})
	if len(f.got) != 2 || f.got[0].Dirty["a.go"] != 1 || f.got[1].Dirty["a.go"] != 2 || !slices.Contains(v.Notes, "fed") {
		t.Fatalf("requests: %+v, notes %q", f.got, v.Notes)
	}
}

package tourcheck

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

func TestCheckStopsAndCut(t *testing.T) {
	stops := make([]wire.Ref, wire.MaxRefs+3)
	for i := range stops {
		stops[i] = wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 2}}
	}
	kept, cutAt := CutStops(stops)
	if len(kept) != wire.MaxRefs || cutAt != wire.MaxRefs {
		t.Fatalf("CutStops: len=%d cutAt=%d", len(kept), cutAt)
	}

	r1 := wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 500}}
	r2 := wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 1, To: 3}}
	r3 := wire.Ref{Path: "a.go", Lines: &wire.LineRange{From: 2, To: 4}}
	r4 := wire.Ref{Path: "missing.go", Lines: &wire.LineRange{From: 1, To: 1}}
	resolved := []wire.Resolved{
		{Ref: r1, State: wire.Found, Path: "a.go", Lines: &wire.LineRange{From: 1, To: 10}, Total: 10},
		{Ref: r2, State: wire.Found, Path: "a.go", Lines: &wire.LineRange{From: 1, To: 3}, Total: 10},
		{Ref: r3, State: wire.Found, Path: "a.go", Lines: &wire.LineRange{From: 2, To: 4}, Total: 10},
		{Ref: r4, State: wire.Missing, Detail: "no such file"},
	}
	ok, probs, code := CheckStops([]wire.Ref{r1, r2, r3, r4}, resolved, nil)
	if len(ok) != 1 || code != wire.CodeNotFound || len(probs) != 3 {
		t.Fatalf("CheckStops: ok=%+v code=%q probs=%v", ok, code, probs)
	}
	msg := FormatRefusal(probs, cutAt)
	for _, want := range []string{
		"out-of-range a.go:1-500: the file has 10 line(s)",
		"overlap      a.go:2-4: overlaps reference 2 (a.go:1-3): give each line once",
		"missing      missing.go:1: no such file",
		"(stops after 500 not checked)",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("missing %q in:\n%s", want, msg)
		}
	}
}

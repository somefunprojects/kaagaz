package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// dt search and dt search --show print byte for byte what they printed
// before hitRefs moved to wire (find-3): with dropped hits, over the cap,
// and with nothing to show. DT_GOLDEN=1 rewrites the file.
func TestDtSearchGolden(t *testing.T) {
	many := wire.HitGroup{Group: "code", Count: wire.MaxRefs + 3}
	for i := range wire.MaxRefs + 3 {
		many.Hits = append(many.Hits, wire.LookupHit{Path: "a.go", Line: i + 1, Col: 2, Text: "x"})
	}
	answers := []wire.LookupResult{
		goplsAnswer(), // a stale hit, notes, coverage
		{Layer: wire.LayerIndex, Groups: []wire.HitGroup{many}, Truncated: true},
		{Layer: wire.LayerIndex, Groups: []wire.HitGroup{{Group: "code", Count: 2, Hits: []wire.LookupHit{
			{Path: "/usr/local/go/src/fmt/print.go", Line: 1, External: true},
			{Path: "b.go", Line: 3, Col: 1, Text: "y", Stale: true}}}}, Stale: true},
		{Layer: wire.LayerIndex},
		{Fallback: "the index is not ready"},
	}
	var got strings.Builder
	for i, v := range answers {
		ed := &showEditor{lookupEditor: lookupEditor{Hub: wire.NewHub(nil), res: v}}
		env, dir := serveFake(t, ed)
		for _, args := range [][]string{{"search", "x"}, {"search", "x", "--show"}} {
			code, out, errs := runDt(env, dir, args...)
			fmt.Fprintf(&got, "== answer %d: dt %s\nexit %d\n%s-- stderr\n%s", i, strings.Join(args, " "), code, out, errs)
		}
		for _, r := range ed.shows {
			fmt.Fprintf(&got, "-- shown %d refs, first %s\n", len(r.Refs), r.Refs[0])
		}
	}
	file := filepath.Join("testdata", "search_golden.txt")
	if os.Getenv("DT_GOLDEN") == "1" {
		if err := os.WriteFile(file, []byte(got.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != string(want) {
		t.Fatalf("output changed:\n%s", got.String())
	}
}

package gounits

import (
	"fmt"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// Flow names what a declaration calls and mentions: bare and after a dot,
// through parentheses and type arguments, its own name left out; a deleted
// declaration speaks from its base side.
func TestFlowCallsAndUses(t *testing.T) {
	old := "package p\n\nfunc Gone() { lost() }\n\nfunc (r *Recv) Run(c Config) {\n\ta()\n}\n"
	new := "package p\n\nimport \"x/pkg\"\n\nfunc (r *Recv) Run(c Config) {\n\ta(); x.B(); (c2)(); G[int](); H[int, string](); pkg.Value.M(); pkg.Do()\n\tRun := 1; _ = Run\n}\n"
	f := splitFile(fileChange(t, "p.go", old, new))
	a := Analyze(f)
	var flows []Flow
	for _, u := range f.Units {
		var hs []diffcore.Hunk
		for _, c := range u {
			hs = append(hs, f.Changes[c].Hunks...)
		}
		flows = append(flows, a.Flow(a.Unit(hs, false).Decls))
	}
	var run, gone *Flow
	for i := range flows {
		switch {
		case slices.Contains(flows[i].Methods, "Run"):
			run = &flows[i]
		case slices.Contains(flows[i].Funcs, "Gone"):
			gone = &flows[i]
		}
	}
	if run == nil || gone == nil {
		t.Fatalf("units' flows: %+v", flows)
	}
	want := []Ref{{Name: "a"}, {Name: "B", Sel: true}, {Name: "c2"}, {Name: "G"}, {Name: "H"}, {Name: "M", Sel: true}, {Name: "Do", Sel: true, Pkg: true}}
	if !slices.Equal(run.Calls, want) {
		t.Errorf("calls %v, want %v", run.Calls, want)
	}
	for _, r := range []Ref{{Name: "Recv"}, {Name: "Config"}, {Name: "Value", Sel: true}, {Name: "pkg"}} {
		if !slices.Contains(run.Uses, r) {
			t.Errorf("uses %v lack %v", run.Uses, r)
		}
	}
	if slices.Contains(run.Uses, Ref{Name: "_"}) {
		t.Errorf("the blank name is a use: %v", run.Uses)
	}
	if fmt.Sprint(gone.Calls) != "[{lost false false}]" {
		t.Errorf("a deleted function's calls: %v", gone.Calls)
	}
}

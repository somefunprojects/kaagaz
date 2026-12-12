package reviewdoc

// The checker's side of the fixes for the review of M3 (zz_review_m3b_*):
// each rule is re-derived by Check, so a document that lacks what the rule
// calls for, or claims what it forbids, is not proved.

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

// A method name that several types in the change set declare links
// nothing: the call does not say which.
func TestMethodNameOfSeveralTypesLinksNothing(t *testing.T) {
	base := tree{
		"x/a.go": []byte("package x\n\ntype A struct{}\n\nfunc (A) Apply() int { return 1 }\n"),
		"y/b.go": []byte("package y\n\ntype B struct{}\n\nfunc (B) Apply() int { return 1 }\n"),
		"z/c.go": []byte("package z\n\nfunc c(v interface{ Apply() int }) int { return v.Apply() }\n"),
	}
	target := tree{
		"x/a.go": []byte("package x\n\ntype A struct{}\n\nfunc (A) Apply() int { return 2 }\n"),
		"y/b.go": []byte("package y\n\ntype B struct{}\n\nfunc (B) Apply() int { return 3 }\n"),
		"z/c.go": []byte("package z\n\nfunc c(v interface{ Apply() int }) int { return v.Apply() + 1 }\n"),
	}
	d, err := Build(build(t, gounits.Split(synth(t, "base1", base, target))), nil, Options{Task: "Fix a.go"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Covered(); err != nil {
		t.Fatalf("not proved: %v", err)
	}
	if it := find(t, d, "z/c.go", "+ 1"); it.Task == nil || !it.Task.Outside {
		t.Errorf("z/c.go is linked to the task: %+v, %v", it.Task, it.Reasons)
	}
}

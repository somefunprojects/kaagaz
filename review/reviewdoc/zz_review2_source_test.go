package reviewdoc

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Promise broken: R22.2 ("the first output line names the base's source";
// a repository base is complete only "as far as this repository's object
// store is honest") and R23 ("any name resolved through refs is said";
// "never 'proved complete'" with only a repository base). The review
// document never states its base: no row and no Progress text names the
// source, the ref resolution or the qualifier, so a repository base resolved
// by name reads exactly like a reviewer-held snapshot. Complete() is true
// and ErrNotProved's wording ("not proved complete") implies the opposite.
// Repro: Build a change set with Base{Spec:"HEAD", ByName:true,
// Source:SourceRepository}; nothing in RowLines or Progress says so.
func TestReview2_DocumentDoesNotNameItsBaseSource(t *testing.T) {
	cs := metaHunks(t, changeset.KindHunk, "a.go", []byte("package a\n"), []byte("package a\n\nvar v = 1\n"))
	cs.Base = changeset.Rev{Spec: "HEAD", ID: strings.Repeat("c", 40), Tree: strings.Repeat("d", 40),
		ByName: true, Source: changeset.SourceRepository, Manifest: strings.Repeat("e", 64)}
	d, err := Build(build(t, cs), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !d.Complete() {
		t.Fatal(d.Covered())
	}
	var all strings.Builder
	for _, r := range d.Rows {
		all.WriteString(Text(RowLines(r)))
	}
	all.WriteString(d.Progress().String())
	text := all.String()
	if !strings.Contains(text, "as far as") {
		t.Errorf("a repository base is not qualified (\"as far as the repository is honest\"):\n%s", text)
	}
	if !strings.Contains(text, "HEAD") {
		t.Errorf("the base resolved through refs (HEAD) is not named:\n%s", text)
	}
	if len(d.Rows) == 0 || !strings.Contains(strings.ToLower(Text(RowLines(d.Rows[0]))), "base") {
		t.Errorf("the first row does not name the base:\n%s", text)
	}
}

package ledger

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/gounits"
)

// TestDuplicateDeclarationRefused pins a known limit (KNOWN-LIMITS, front
// 2026-12-10 and 2026-12-13): one file's new side adds the same declaration
// twice, the loader's split (gounits) makes two atoms with one fingerprint,
// and the ledger refuses the change set rather than hold two items under
// one identity, so no mark is ever kept against an ambiguous item. Whoever
// cures the ledger restates this test.
func TestDuplicateDeclarationRefused(t *testing.T) {
	for name, decl := range map[string]string{"func": "func B() error { return nil }\n\n", "init": "func init() { println() }\n\n"} {
		o := []byte("package p\n\nfunc A() {}\n")
		n := []byte("package p\n\n" + decl + decl + "func A() {}\n")
		d, err := diffcore.Diff(context.Background(), bytetext.New(o), bytetext.New(n), diffcore.Options{})
		if err != nil {
			t.Fatal(err)
		}
		f := &changeset.FileChange{Content: changeset.Text, Status: changeset.Modified, OldPath: "a.go", NewPath: "a.go",
			Old: changeset.Entry{Mode: changeset.ModeFile, Data: o}, New: changeset.Entry{Mode: changeset.ModeFile, Data: n}}
		for _, h := range d.Hunks {
			f.Changes = append(f.Changes, changeset.Change{Kind: changeset.KindHunk, Path: "a.go", Hunks: []diffcore.Hunk{h}})
		}
		_, err = Build(gounits.Split(&changeset.ChangeSet{Files: []*changeset.FileChange{f}}))
		if err == nil || !strings.Contains(err.Error(), "two atoms with fingerprint") || !strings.Contains(err.Error(), `"a.go"`) {
			t.Fatalf("%s: a declaration added twice: Build gave %v, want the refusal naming a.go", name, err)
		}
	}
}

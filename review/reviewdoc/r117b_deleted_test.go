package reviewdoc

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

// R117 deleted-files ruling (front, 2026-12-04), condition 2:
// A deleted Go file is ONE review item, and a tick made before this change on
// a per-declaration item of that deleted file (even ticks on EVERY declaration
// of it) is dropped, not carried onto the whole file.
func TestR117DeletedGoFileIsOneItemAndDropsPerDeclTicks(t *testing.T) {
	goSrc := "package p\n\nfunc Alpha() int {\n\treturn 1\n}\n\nfunc Beta() int {\n\treturn 2\n}\n"
	cs := synth(t, "base-del-tick", tree{"gone.go": []byte(goSrc)}, tree{})
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	doc0, err := Build(l, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc0.Items) != 1 {
		t.Fatalf("deleted gone.go: got %d items, want 1", len(doc0.Items))
	}
	whole := doc0.Items[0]
	if whole.Header.Status != changeset.Deleted || whole.OldPath != "gone.go" || whole.NewPath != "" {
		t.Fatalf("item header = %+v (old=%q new=%q), want deleted gone.go", whole.Header, whole.OldPath, whole.NewPath)
	}

	// Simulate ticks made before this ruling on per-declaration items of gone.go
	// (func Alpha and func Beta separately, plus the old standalone KindDelete).
	oldA := "func Alpha() int {\n\treturn 1\n}\n"
	oldB := "func Beta() int {\n\treturn 2\n}\n"
	exA := []Excerpt{{Kind: changeset.KindHunk, Path: "gone.go", Parts: []Part{{Lines: true, BaseLine: 2, BaseOff: 12, Old: []byte(oldA)}}}}
	exB := []Excerpt{{Kind: changeset.KindHunk, Path: "gone.go", Parts: []Part{{Lines: true, BaseLine: 6, BaseOff: 12 + len(oldA) + 1, Old: []byte(oldB)}}}}
	exDel := []Excerpt{{Kind: changeset.KindDelete, Path: "gone.go", OldMode: changeset.ModeFile, Content: changeset.Text}}
	var oldMarks []Mark
	for _, ex := range [][]Excerpt{exA, exB, exDel} {
		cid, oldD, newD := hashContent(doc0.Scope, "gone.go", "", ex)
		oldMarks = append(oldMarks, Mark{
			Scope:   doc0.Scope,
			Content: cid,
			Old:     oldD,
			New:     newD,
			At:      time.Now(),
			Title:   "gone.go",
			Place:   Place{OldPath: "gone.go", Kind: ex[0].Kind, Hunks: ex[0].Kind == changeset.KindHunk, Start: 12, End: 12 + len(oldA)},
		})
	}

	doc, err := Build(l, oldMarks, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Items) != 1 {
		t.Fatalf("after old marks: got %d items, want 1", len(doc.Items))
	}
	it := doc.Items[0]
	if it.State == Reviewed || it.Mark != nil {
		t.Fatalf("per-declaration ticks carried onto whole deleted file: state=%v mark=%+v", it.State, it.Mark)
	}
	if p := doc.Progress(); p.Reviewed != 0 {
		t.Fatalf("progress.Reviewed = %d, want 0", p.Reviewed)
	}
}

// R117 deleted-files ruling (front, 2026-12-04), condition 3:
// A moved or renamed file is not "deleted"; rename pairing stays as today and
// a renamed Go file with multiple changed declarations still splits per decl.
func TestR117RenamedFileIsNotDeleted(t *testing.T) {
	oldSrc := "package p\n\nfunc Alpha() int {\n\treturn 1\n}\n\n" +
		"// padding line 1\n// padding line 2\n// padding line 3\n// padding line 4\n" +
		"// padding line 5\n// padding line 6\n// padding line 7\n// padding line 8\n" +
		"func Beta() int {\n\treturn 2\n}\n"
	newSrc := "package p\n\nfunc Alpha() int {\n\treturn 10\n}\n\n" +
		"// padding line 1\n// padding line 2\n// padding line 3\n// padding line 4\n" +
		"// padding line 5\n// padding line 6\n// padding line 7\n// padding line 8\n" +
		"func Beta() int {\n\treturn 20\n}\n"
	cs := synth(t, "base-rename", tree{}, tree{})
	cs.Files = append(cs.Files, hydRenamedFile(t, "old.go", "moved.go", oldSrc, newSrc))
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Build(l, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var renamed, deleted int
	for _, it := range doc.Items {
		switch it.Header.Status {
		case changeset.Renamed:
			renamed++
			if it.OldPath != "old.go" || it.NewPath != "moved.go" {
				t.Errorf("renamed item paths = %q -> %q, want old.go -> moved.go", it.OldPath, it.NewPath)
			}
		case changeset.Deleted:
			deleted++
		}
	}
	if deleted != 0 {
		t.Fatalf("renamed file produced %d deleted items, want 0", deleted)
	}
	if renamed < 2 {
		t.Fatalf("renamed Go file with two changed declarations produced %d renamed items, want >=2 (split preserved)", renamed)
	}
}

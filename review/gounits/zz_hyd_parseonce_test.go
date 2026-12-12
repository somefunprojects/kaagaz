package gounits

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
)

func hydHunkChange(t *testing.T, status changeset.Status, oldPath, newPath, oldSrc, newSrc string) *changeset.FileChange {
	t.Helper()
	f := &changeset.FileChange{
		Content: changeset.Text,
		Status:  status,
		OldPath: oldPath,
		NewPath: newPath,
		Old:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte(oldSrc)},
		New:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte(newSrc)},
	}
	path := f.Path()
	switch status {
	case changeset.Added, changeset.Copied:
		if status == changeset.Added {
			f.OldPath, f.Old = "", changeset.Entry{}
		}
		f.Changes = append(f.Changes, changeset.Change{Kind: changeset.KindAdd, Path: path, NewMode: changeset.ModeFile, Content: changeset.Text})
		r, err := diffcore.Diff(context.Background(), bytetext.New(nil), bytetext.New([]byte(newSrc)), diffcore.Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range r.Hunks {
			f.Changes = append(f.Changes, changeset.Change{Kind: changeset.KindHunk, Path: path, Hunks: []diffcore.Hunk{h}})
		}
		return f
	case changeset.Deleted:
		f.NewPath, f.New = "", changeset.Entry{}
		f.Changes = append(f.Changes, changeset.Change{Kind: changeset.KindDelete, Path: path, OldMode: changeset.ModeFile, Content: changeset.Text})
		r, err := diffcore.Diff(context.Background(), bytetext.New([]byte(oldSrc)), bytetext.New(nil), diffcore.Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range r.Hunks {
			f.Changes = append(f.Changes, changeset.Change{Kind: changeset.KindHunk, Path: path, Hunks: []diffcore.Hunk{h}})
		}
		return f
	case changeset.Renamed:
		f.Changes = append(f.Changes, changeset.Change{Kind: changeset.KindRename, Path: newPath, From: oldPath, Similarity: 80})
	}
	r, err := diffcore.Diff(context.Background(), bytetext.New([]byte(oldSrc)), bytetext.New([]byte(newSrc)), diffcore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range r.Hunks {
		f.Changes = append(f.Changes, changeset.Change{Kind: changeset.KindHunk, Path: path, Hunks: []diffcore.Hunk{h}})
	}
	return f
}

// TestHydParseOncePathsAndTestVsNonTest verifies that identical bytes at
// different paths (including test vs non-test paths) keep separate cache
// entries, never cross-hit, and each side is parsed once.
func TestHydParseOncePathsAndTestVsNonTest(t *testing.T) {
	oldSrc := "package p\n\nimport \"testing\"\n\nfunc Helper(t *testing.T) {\n\tt.Error(\"x\")\n}\n"
	newSrc := "package p\n\nimport \"testing\"\n\nfunc Helper(t *testing.T, extra int) {\n}\n"

	cs := &changeset.ChangeSet{Files: []*changeset.FileChange{
		fileChange(t, "pkg/same.go", oldSrc, newSrc),
		fileChange(t, "pkg/same_test.go", oldSrc, newSrc),
		fileChange(t, "other/same.go", oldSrc, newSrc),
	}}
	an := NewAnalyses()
	p0 := parses.Load()
	split := SplitWith(cs, an)
	if got := parses.Load() - p0; got != 6 {
		t.Fatalf("SplitWith parsed %d sides, want 6", got)
	}
	if kept, handed := an.Stats(); kept != 3 || handed != 0 {
		t.Fatalf("after SplitWith: kept=%d handed=%d, want 3, 0", kept, handed)
	}

	// Looking up an unseen path with identical bytes must miss and re-parse.
	unseen := fileChange(t, "unseen/same_test.go", oldSrc, newSrc)
	pMiss := parses.Load()
	gotUnseen := an.Analyze(unseen)
	if parses.Load()-pMiss != 2 {
		t.Fatalf("unseen path with identical bytes did not re-parse (parses=%d)", parses.Load()-pMiss)
	}
	if got, want := analysisSummary(gotUnseen), analysisSummary(Analyze(unseen)); got != want {
		t.Fatalf("unseen path analysis differs:\n%s\nwant:\n%s", got, want)
	}
	if _, handed := an.Stats(); handed != 0 {
		t.Fatalf("handed=%d after miss, want 0", handed)
	}

	// Now take the cached entries for all 3 paths without re-parsing.
	pHit := parses.Load()
	aNonTest := an.Analyze(split.Files[0])
	aTest := an.Analyze(split.Files[1])
	aOther := an.Analyze(split.Files[2])
	if parses.Load()-pHit != 0 {
		t.Fatalf("cached Analyze parsed %d sides, want 0", parses.Load()-pHit)
	}
	if kept, handed := an.Stats(); kept != 3 || handed != 3 {
		t.Fatalf("after hits: kept=%d handed=%d, want 3, 3", kept, handed)
	}
	if aNonTest.Path != "pkg/same.go" || aTest.Path != "pkg/same_test.go" || aOther.Path != "other/same.go" {
		t.Fatalf("paths wrong: %q %q %q", aNonTest.Path, aTest.Path, aOther.Path)
	}
}

// TestHydParseOnceRenamedEditedCopiedAndModes checks renamed+edited, copied,
// mode-only, EOL-only, and BOM-only Go files parse each analyzed side once.
func TestHydParseOnceRenamedEditedCopiedAndModes(t *testing.T) {
	oldRen := "package p\n\nfunc OldName(x int) int {\n\treturn x\n}\n"
	newRen := "//go:build linux\n\npackage p\n\nfunc OldName(x int, y int) int {\n\treturn x + y\n}\n"
	srcCopy := "package p\n\nfunc Copied() int { return 1 }\n"
	srcMode := "package p\n\nfunc ModeOnly() {}\n"
	oldEOL := "package p\n\nfunc EOL() {}\n"
	newEOL := "package p\r\n\r\nfunc EOL() {}\r\n"
	oldBOM := "package p\n\nfunc BOM() {}\n"
	newBOM := "\xef\xbb\xbf" + oldBOM

	modeFile := &changeset.FileChange{
		Status:  changeset.ModeChanged,
		OldPath: "exec.go", NewPath: "exec.go",
		Content: changeset.Text,
		Old:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte(srcMode)},
		New:     changeset.Entry{Mode: changeset.ModeExec, Data: []byte(srcMode)},
		Changes: []changeset.Change{{Kind: changeset.KindMode, Path: "exec.go", OldMode: changeset.ModeFile, NewMode: changeset.ModeExec}},
	}
	eolFile := &changeset.FileChange{
		Status:  changeset.Modified,
		OldPath: "eol.go", NewPath: "eol.go",
		Content: changeset.Text,
		Old:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte(oldEOL)},
		New:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte(newEOL)},
		Changes: []changeset.Change{{Kind: changeset.KindEOL, Path: "eol.go"}},
	}
	bomFile := &changeset.FileChange{
		Status:  changeset.Modified,
		OldPath: "bom.go", NewPath: "bom.go",
		Content: changeset.Text,
		Old:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte(oldBOM)},
		New:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte(newBOM)},
		Changes: []changeset.Change{{Kind: changeset.KindBOM, Path: "bom.go"}},
	}

	cs := &changeset.ChangeSet{Files: []*changeset.FileChange{
		hydHunkChange(t, changeset.Renamed, "old/ren.go", "new/ren.go", oldRen, newRen),
		hydHunkChange(t, changeset.Copied, "old/src.go", "new/copy.go", srcCopy, srcCopy),
		modeFile,
		eolFile,
		bomFile,
	}}

	an := NewAnalyses()
	p0 := parses.Load()
	split := SplitWith(cs, an)
	// Renamed: 2 sides; Copied: 1 side (new only); ModeChanged: 2; EOL: 2; BOM: 2 -> 9.
	if got := parses.Load() - p0; got != 9 {
		t.Fatalf("SplitWith parsed %d sides, want 9", got)
	}
	p1 := parses.Load()
	for _, f := range split.Files {
		g := an.Analyze(f)
		w := Analyze(f)
		if analysisSummary(g) != analysisSummary(w) {
			t.Fatalf("%s differs:\n%s\nwant:\n%s", f.Path(), analysisSummary(g), analysisSummary(w))
		}
	}
	// Analyze(f) in the loop above added 9 parses; an.Analyze(f) added 0.
	if got := parses.Load() - p1; got != 9 {
		t.Fatalf("expected 0 parses from an.Analyze + 9 from oracle Analyze, got %d", got)
	}
	if kept, handed := an.Stats(); kept != 5 || handed != 5 {
		t.Fatalf("kept=%d handed=%d, want 5, 5", kept, handed)
	}
}

// TestHydParseOnceOneSideErrorsAndGenerated checks parse errors on one side
// only and generated headers parse each present side once and cache cleanly.
func TestHydParseOnceOneSideErrorsAndGenerated(t *testing.T) {
	valid := "package p\n\nfunc F() int { return 1 }\n"
	broken := "package p\n\nfunc F( {\n"
	genOld := "// Code generated by gen. DO NOT EDIT.\n\npackage p\n\nfunc G() int { return 1 }\n"
	genNew := "// Code generated by gen. DO NOT EDIT.\n\npackage p\n\nfunc G() int { return 2 }\n"

	cs := &changeset.ChangeSet{Files: []*changeset.FileChange{
		fileChange(t, "new_broken.go", valid, broken),
		fileChange(t, "old_broken.go", broken, valid),
		fileChange(t, "add_broken.go", "", broken),
		fileChange(t, "del_broken.go", broken, ""),
		fileChange(t, "gen.go", genOld, genNew),
	}}
	an := NewAnalyses()
	p0 := parses.Load()
	split := SplitWith(cs, an)
	// 2 + 2 + 1 + 1 + 2 = 8 parses.
	if got := parses.Load() - p0; got != 8 {
		t.Fatalf("SplitWith parsed %d sides, want 8", got)
	}
	p1 := parses.Load()
	for _, f := range split.Files {
		got := an.Analyze(f)
		if got == nil {
			t.Fatalf("%s: nil analysis", f.Path())
		}
	}
	if got := parses.Load() - p1; got != 0 {
		t.Fatalf("second user parsed %d sides, want 0", got)
	}
	if kept, handed := an.Stats(); kept != 5 || handed != 5 {
		t.Fatalf("kept=%d handed=%d, want 5, 5", kept, handed)
	}
}

// TestHydParseOnceInPlaceAndEdgeMutations checks that any mutation of inputs
// (including in-place byte edits, nil vs empty slice, status, mode, path)
// misses the cache and parses again.
func TestHydParseOnceInPlaceAndEdgeMutations(t *testing.T) {
	base := "package p\n\n// comment  \nfunc F() int {\n\treturn 1\n}\n"
	work := "package p\n\n// comment  \nfunc F() int {\n\treturn 2\n}\n"

	cases := []struct {
		name      string
		setup     func(t *testing.T) *changeset.FileChange
		mutate    func(f *changeset.FileChange) *changeset.FileChange
		wantParse bool
	}{
		{
			name:  "in-place new comment to directive",
			setup: func(t *testing.T) *changeset.FileChange { return fileChange(t, "a.go", base, work) },
			mutate: func(f *changeset.FileChange) *changeset.FileChange {
				idx := strings.Index(string(f.New.Data), "// comment  ")
				copy(f.New.Data[idx:], "//go:noinlin")
				return f
			},
			wantParse: true,
		},
		{
			name:  "in-place old byte change",
			setup: func(t *testing.T) *changeset.FileChange { return fileChange(t, "a.go", base, work) },
			mutate: func(f *changeset.FileChange) *changeset.FileChange {
				idx := strings.Index(string(f.Old.Data), "return 1")
				f.Old.Data[idx+len("return ")] = '9'
				return f
			},
			wantParse: true,
		},
		{
			name: "nil vs empty non-nil slice on binary",
			setup: func(t *testing.T) *changeset.FileChange {
				return &changeset.FileChange{
					Status:  changeset.Modified,
					OldPath: "bin.go", NewPath: "bin.go",
					Content: changeset.Binary,
					Old:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte{}},
					New:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte{0}},
				}
			},
			mutate: func(f *changeset.FileChange) *changeset.FileChange {
				g := *f
				g.Old.Data = nil
				return &g
			},
			wantParse: false, // nil + Binary returns Problem before parse()
		},
		{
			name: "regular mode to symlink",
			setup: func(t *testing.T) *changeset.FileChange {
				return fileChange(t, "a.go", base, work)
			},
			mutate: func(f *changeset.FileChange) *changeset.FileChange {
				g := *f
				g.New.Mode = changeset.ModeSymlink
				return &g
			},
			wantParse: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.setup(t)
			cs := &changeset.ChangeSet{Files: []*changeset.FileChange{f}}
			an := NewAnalyses()
			split := SplitWith(cs, an)
			mut := tc.mutate(split.Files[0])
			want := analysisSummary(Analyze(mut))
			p0 := parses.Load()
			got := an.Analyze(mut)
			dp := parses.Load() - p0
			if analysisSummary(got) != want {
				t.Fatalf("stale analysis:\n%s\nwant:\n%s", analysisSummary(got), want)
			}
			if _, handed := an.Stats(); handed != 0 {
				t.Fatalf("handed=%d on mutated input, want 0", handed)
			}
			if tc.wantParse && dp == 0 {
				t.Fatal("expected re-parse on mutated input, got 0 parses")
			}
		})
	}
}

// TestHydParseOnceConcurrentRace exercises concurrent SplitWith, Analyze,
// Stats, and Done across overlapping loads under -race.
func TestHydParseOnceConcurrentRace(t *testing.T) {
	var wg sync.WaitGroup
	for g := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			src := fmt.Sprintf("package p\n\nfunc F%d() int { return %d }\n", g, g)
			cs := &changeset.ChangeSet{Files: []*changeset.FileChange{
				fileChange(t, "a.go", "package p\n\nfunc F0() int { return 0 }\n", src),
				fileChange(t, "a_test.go", "package p\n\nfunc F0() int { return 0 }\n", src),
			}}
			an := NewAnalyses()
			split := SplitWith(cs, an)
			var inner sync.WaitGroup
			for i := range split.Files {
				inner.Add(1)
				go func() {
					defer inner.Done()
					a := an.Analyze(split.Files[i])
					if a == nil || a.New == nil || string(a.New.Src) != src {
						t.Errorf("load %d file %d got wrong src", g, i)
					}
					_, _ = an.Stats()
				}()
			}
			inner.Wait()
			an.Done()
			if an.m != nil || !an.done {
				t.Errorf("load %d cache not dropped after Done", g)
			}
			if a := an.Analyze(split.Files[0]); a == nil || string(a.New.Src) != src {
				t.Errorf("load %d post-Done Analyze wrong", g)
			}
		}()
	}
	wg.Wait()
}

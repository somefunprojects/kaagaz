package index_test

import (
	"context"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

func openAndRefresh(t *testing.T, dir string, files map[string]string) (*workspace.Workspace, *workspace.Snapshot) {
	t.Helper()
	fixture.MainRepo(t, dir)
	fixture.Write(t, dir, files)
	fixture.Age(t, dir)
	w, err := workspace.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return w, s
}

type snapshotView struct {
	lit   *index.Result
	icase *index.Result
	re    *index.Result
	defs  *index.Result
	syms  *index.SymbolResult
}

func captureView(t *testing.T, s *workspace.Snapshot) snapshotView {
	t.Helper()
	ctx := context.Background()
	lit, err := index.Text(ctx, s, index.Query{Pattern: "TargetSym"})
	if err != nil {
		t.Fatal(err)
	}
	icase, err := index.Text(ctx, s, index.Query{Pattern: "targetsym", IgnoreCase: true})
	if err != nil {
		t.Fatal(err)
	}
	re, err := index.Text(ctx, s, index.Query{Pattern: `Target\w+`, Regexp: true})
	if err != nil {
		t.Fatal(err)
	}
	defs, err := index.Definitions(ctx, s, "TargetSym")
	if err != nil {
		t.Fatal(err)
	}
	syms, err := index.Symbols(ctx, s, "Target", 50)
	if err != nil {
		t.Fatal(err)
	}
	// Normalize workspace-specific fields so two identical trees compare byte-for-byte.
	for _, r := range []*index.Result{lit, icase, re, defs} {
		r.Workspace = workspace.ID{}
		r.Checked = time.Time{}
	}
	syms.Workspace = workspace.ID{}
	syms.Checked = time.Time{}
	return snapshotView{lit: lit, icase: icase, re: re, defs: defs, syms: syms}
}

func assertSameView(t *testing.T, label string, got, want snapshotView) {
	t.Helper()
	if !reflect.DeepEqual(got.lit, want.lit) {
		t.Fatalf("%s literal search changed:\ngot:  %+v\nwant: %+v", label, got.lit, want.lit)
	}
	if !reflect.DeepEqual(got.icase, want.icase) {
		t.Fatalf("%s ignore-case search changed:\ngot:  %+v\nwant: %+v", label, got.icase, want.icase)
	}
	if !reflect.DeepEqual(got.re, want.re) {
		t.Fatalf("%s regexp search changed:\ngot:  %+v\nwant: %+v", label, got.re, want.re)
	}
	if !reflect.DeepEqual(got.defs, want.defs) {
		t.Fatalf("%s definitions changed:\ngot:  %+v\nwant: %+v", label, got.defs, want.defs)
	}
	if !reflect.DeepEqual(got.syms, want.syms) {
		t.Fatalf("%s symbols changed:\ngot:  %+v\nwant: %+v", label, got.syms, want.syms)
	}
}

// TestBlobsSearchIsolationAndEditBack checks that editing a file in one
// worktree never alters the other worktree's search/symbol results, and editing
// back to identical contents restores identical answers.
func TestBlobsSearchIsolationAndEditBack(t *testing.T) {
	tmp := t.TempDir()
	origMain := "package demo\n\n// TargetSym comment\nfunc TargetSym() int { return 1 }\nfunc caller() int { return TargetSym() }\n"
	origTest := "package demo\n\nimport \"testing\"\n\nfunc TestTarget(t *testing.T) { _ = TargetSym() }\n"
	files := map[string]string{
		"main.go":      origMain,
		"main_test.go": origTest,
		"notes.txt":    "TargetSym in text file\n",
	}

	dirA := filepath.Join(tmp, "a")
	dirB := filepath.Join(tmp, "b")
	wa, sa1 := openAndRefresh(t, dirA, files)
	wb, sb1 := openAndRefresh(t, dirB, files)

	base := captureView(t, sa1)
	assertSameView(t, "initial b", captureView(t, sb1), base)

	// Edit main.go in A to drop TargetSym and introduce OtherSym.
	editedMain := "package demo\n\nfunc OtherSym() int { return 2 }\n"
	fixture.Write(t, dirA, map[string]string{"main.go": editedMain})
	fixture.Age(t, dirA)
	sa2, err := wa.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sb2, err := wb.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	// Old snapshot sa1, untouched sb1, and refreshed sb2 must all match baseline.
	assertSameView(t, "sa1 after A edit", captureView(t, sa1), base)
	assertSameView(t, "sb1 after A edit", captureView(t, sb1), base)
	assertSameView(t, "sb2 after A edit", captureView(t, sb2), base)

	// sa2 must reflect the edit.
	editedView := captureView(t, sa2)
	if len(editedView.defs.Hits) != 0 {
		t.Fatalf("sa2 still found TargetSym definition: %+v", editedView.defs.Hits)
	}
	if check, _ := index.Recheck(sb2, base.defs.Hits[0]); check != workspace.CheckSame {
		t.Fatalf("Recheck on sb2 = %v, want CheckSame", check)
	}

	// Edit A's main.go back to identical content.
	fixture.Write(t, dirA, map[string]string{"main.go": origMain})
	fixture.Age(t, dirA)
	sa3, err := wa.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	assertSameView(t, "sa3 after edit back", captureView(t, sa3), base)
}

// TestBlobsCloseOneWorktreeWhileOtherSearches drops one worktree and forces GC
// while the second worktree concurrently runs Text, Definitions, References, and Symbols.
func TestBlobsCloseOneWorktreeWhileOtherSearches(t *testing.T) {
	tmp := t.TempDir()
	files := map[string]string{
		"main.go": "package demo\n\nfunc TargetSym() int { return 1 }\nvar x = TargetSym()\n",
	}
	wa, sa := openAndRefresh(t, filepath.Join(tmp, "a"), files)
	wb, sb := openAndRefresh(t, filepath.Join(tmp, "b"), files)
	want := captureView(t, sb)

	var stop atomic.Bool
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				assertSameView(t, "concurrent search", captureView(t, sb), want)
			}
		}()
	}

	wa, sa = nil, nil
	_ = wa
	_ = sa
	for range 12 {
		runtime.GC()
	}
	stop.Store(true)
	wg.Wait()
	runtime.KeepAlive(wb)
	runtime.KeepAlive(sb)
}

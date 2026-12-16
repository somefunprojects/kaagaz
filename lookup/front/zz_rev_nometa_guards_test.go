package front

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

// Probe Q1 on a large module (this repository itself, ~5,500 Go files):
// immediately ask Definition on lookup/front/footprint_other.go (//go:build !darwin),
// then check status, HoverReady, Doing, Hover, and References completeness.
func TestZZRevNoMetaRealQ1LargeRepo(t *testing.T) {
	bin := realGopls(t)
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	repoRoot, err = filepath.EvalSymlinks(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	excluded := filepath.Join(repoRoot, "lookup", "front", "footprint_other.go")
	if runtime.GOOS != "darwin" {
		excluded = filepath.Join(repoRoot, "lookup", "front", "footprint_darwin.go")
	}
	excludedLine := funcLine(t, excluded, "func footprint(")
	queryFile := filepath.Join(repoRoot, "lookup", "front", "query.go")
	noMetaLine := funcLine(t, queryFile, "func noMeta(")
	snap := snapOf(t, excluded)

	t.Run("immediate_excluded_file", func(t *testing.T) {
		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(repoRoot, ModeGopls, nil)
		t.Cleanup(h.Release)

		t0 := time.Now()
		_, err := h.Definition(context.Background(), lookup.Loc{Path: excluded, Line: excludedLine, Col: 6}, snap)
		dt := time.Since(t0)
		doing, _ := h.Doing()
		t.Logf("large repo Definition(footprint_other.go) took %v, err=%v, status=%q, HoverReady=%q, Doing=%q",
			dt, err, h.Status(), h.HoverReady(), doing)
		if err == nil {
			t.Fatal("premise: gopls answered footprint_other.go on darwin")
		}
		if h.Status() != StatusReady || h.HoverReady() != "" {
			t.Fatalf("status=%q HoverReady=%q, want ready, \"\"", h.Status(), h.HoverReady())
		}

		// Immediately check Hover on noMeta in query.go (its func line, col 6) and References on noMeta.
		hov, herr := h.Hover(context.Background(), lookup.Loc{Path: queryFile, Line: noMetaLine, Col: 6}, snap)
		t.Logf("immediate Hover(noMeta): text=%q err=%v", hov, herr)
		if herr != nil || !strings.Contains(hov, "func noMeta") {
			t.Fatalf("immediate Hover(noMeta) = %q, %v; want func noMeta", hov, herr)
		}

		refs1, rerr := h.References(context.Background(), lookup.Loc{Path: queryFile, Line: noMetaLine, Col: 6}, snap)
		if rerr != nil {
			t.Fatalf("immediate References(noMeta): %v", rerr)
		}
		refs2, rerr := h.References(context.Background(), lookup.Loc{Path: queryFile, Line: noMetaLine, Col: 6}, snap)
		if rerr != nil {
			t.Fatalf("second References(noMeta): %v", rerr)
		}
		t.Logf("References(noMeta): first=%d second=%d", len(refs1.Locs), len(refs2.Locs))
		if len(refs1.Locs) < 3 || len(refs1.Locs) != len(refs2.Locs) {
			t.Fatalf("References(noMeta) mismatch: first=%+v second=%+v", refs1.Locs, refs2.Locs)
		}
	})

	t.Run("after_cut_first_question", func(t *testing.T) {
		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(repoRoot, ModeGopls, nil)
		t.Cleanup(h.Release)

		// Cancel first question after 50ms while gopls starts/adds the large folder.
		ctx1, cancel1 := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel1()
		_, err1 := h.Definition(ctx1, lookup.Loc{Path: queryFile, Line: noMetaLine, Col: 6}, snap)
		t.Logf("Q1 (50ms timeout): err=%v, status=%q, HoverReady=%q", err1, h.Status(), h.HoverReady())

		t0 := time.Now()
		_, err2 := h.Definition(context.Background(), lookup.Loc{Path: excluded, Line: excludedLine, Col: 6}, snap)
		dt := time.Since(t0)
		doing, _ := h.Doing()
		t.Logf("Q2 Definition(footprint_other.go) after cut Q1 took %v, err=%v, status=%q, HoverReady=%q, Doing=%q",
			dt, err2, h.Status(), h.HoverReady(), doing)
		if err2 == nil {
			t.Fatal("premise: gopls answered footprint_other.go")
		}
		refs, rerr := h.References(context.Background(), lookup.Loc{Path: queryFile, Line: noMetaLine, Col: 6}, snap)
		t.Logf("References(noMeta) after Q2: n=%d err=%v", len(refs.Locs), rerr)
		if rerr != nil || len(refs.Locs) < 3 {
			t.Fatalf("References(noMeta) = %d, %v", len(refs.Locs), rerr)
		}
	})
}

// Probe Q1 for go.work changes, go.mod just written, broken go.mod, nested module, and excluded module in go.work.
// funcLine is the 1-based line of path that starts with prefix (a func
// declaration: its name is at col 6), so an edit above it moves nothing here.
func funcLine(t *testing.T, path, prefix string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, prefix) {
			return i + 1
		}
	}
	t.Fatalf("no line starting %q in %s", prefix, path)
	return 0
}

func TestZZRevNoMetaRealQ1GoWorkAndGoMod(t *testing.T) {
	bin := realGopls(t)

	t.Run("go_work_excludes_module", func(t *testing.T) {
		root := realTemp(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(root, "go.work"), "go 1.21\n\nuse ./a\n")
		write(t, filepath.Join(root, "a", "go.mod"), "module example.com/a\n\ngo 1.21\n")
		write(t, filepath.Join(root, "a", "a.go"), "package a\n\nfunc A() int { return 1 }\n\nvar X = A()\n")
		write(t, filepath.Join(root, "b", "go.mod"), "module example.com/b\n\ngo 1.21\n")
		write(t, filepath.Join(root, "b", "b.go"), "package b\n\nfunc B() int { return 2 }\n\nvar Y = B()\n")

		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		bPath := filepath.Join(root, "b", "b.go")
		aPath := filepath.Join(root, "a", "a.go")
		snap := snapOf(t, bPath)
		ans, err := h.Definition(context.Background(), lookup.Loc{Path: bPath, Line: 5, Col: 9}, snap)
		t.Logf("go.work excludes b: ans=%+v err=%v status=%q HoverReady=%q", ans.Locs, err, h.Status(), h.HoverReady())
		if err != nil || h.Status() != StatusReady || h.HoverReady() != "" {
			t.Fatalf("go.work excludes b: err=%v status=%q HoverReady=%q", err, h.Status(), h.HoverReady())
		}

		hov, herr := h.Hover(context.Background(), lookup.Loc{Path: aPath, Line: 5, Col: 9}, snap)
		t.Logf("subsequent Hover(a.go): text=%q err=%v", hov, herr)
		if herr != nil || !strings.Contains(hov, "func A()") {
			t.Fatalf("subsequent Hover(a.go) = %q, %v", hov, herr)
		}
	})

	t.Run("go_work_change_in_batch_while_loading", func(t *testing.T) {
		root := realTemp(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(root, "go.work"), "go 1.21\n\nuse ./a\n")
		write(t, filepath.Join(root, "a", "go.mod"), "module example.com/a\n\ngo 1.21\n")
		write(t, filepath.Join(root, "a", "a.go"), "package a\n\nfunc A() int { return 1 }\n\nvar X = A()\n")
		write(t, filepath.Join(root, "a", "x_plan9.go"), "package a\n\nfunc W() {}\n")
		write(t, filepath.Join(root, "b", "go.mod"), "module example.com/b\n\ngo 1.21\n")
		write(t, filepath.Join(root, "b", "b.go"), "package b\n\nfunc B() int { return 2 }\n\nvar Y = B()\n")
		for i := range 25 {
			p := filepath.Join(root, "b", fmt.Sprintf("p%02d", i), "p.go")
			write(t, p, fmt.Sprintf("package p%02d\n\nimport \"example.com/b\"\n\nvar V%d = b.B()\n", i, i))
		}

		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		aPath := filepath.Join(root, "a", "a.go")
		bPath := filepath.Join(root, "b", "b.go")
		wPath := filepath.Join(root, "a", "x_plan9.go")
		// Start gopls and add folder, cancel before answered (or let it load? Let's test both!)
		ctx1, cancel1 := context.WithTimeout(context.Background(), 1*time.Millisecond)
		defer cancel1()
		_, _ = h.Definition(ctx1, lookup.Loc{Path: aPath, Line: 5, Col: 9}, snapOf(t, aPath))
		t.Logf("after 1ms Q1: status=%q HoverReady=%q", h.Status(), h.HoverReady())

		// Now add ./b to go.work on disk, walk, and ask Definition on b.go (or x_plan9.go) in the batch!
		write(t, filepath.Join(root, "go.work"), "go 1.21\n\nuse (\n\t./a\n\t./b\n)\n")
		snap2 := snapOf(t, bPath)

		ansB, errB := h.Definition(context.Background(), lookup.Loc{Path: bPath, Line: 5, Col: 9}, snap2)
		t.Logf("after go.work add ./b, Definition(b.go): locs=%+v err=%v status=%q HoverReady=%q", ansB.Locs, errB, h.Status(), h.HoverReady())

		refsB, rerrB := h.References(context.Background(), lookup.Loc{Path: bPath, Line: 3, Col: 6}, snap2)
		t.Logf("immediate References(b.B): count=%d err=%v (want >= 27: decl + var Y + 25 subpkgs)", len(refsB.Locs), rerrB)

		// Also test x_plan9.go right after go.work change on a fresh Front where Q1 was answered or loading.
		fr2 := newHooked(t, Options{Binary: bin})
		h2 := fr2.Handle(root, ModeGopls, nil)
		t.Cleanup(h2.Release)
		write(t, filepath.Join(root, "go.work"), "go 1.21\n\nuse ./a\n")
		snapA := snapOf(t, aPath)
		if _, err := h2.Definition(context.Background(), lookup.Loc{Path: aPath, Line: 5, Col: 9}, snapA); err != nil {
			t.Fatalf("warm a: %v", err)
		}
		write(t, filepath.Join(root, "go.work"), "go 1.21\n\nuse (\n\t./a\n\t./b\n)\n")
		snapAB := snapOf(t, wPath)
		_, errW := h2.Definition(context.Background(), lookup.Loc{Path: wPath, Line: 3, Col: 6}, snapAB)
		refsB2, rerrB2 := h2.References(context.Background(), lookup.Loc{Path: bPath, Line: 3, Col: 6}, snapAB)
		t.Logf("warm -> go.work add ./b -> Definition(x_plan9.go) err=%v -> References(b.B) count=%d err=%v", errW, len(refsB2.Locs), rerrB2)
		if rerrB2 != nil || len(refsB2.Locs) < 27 {
			t.Errorf("References(b.B) after go.work change + x_plan9.go = %d, %v (want >=27)", len(refsB2.Locs), rerrB2)
		}
	})

	t.Run("broken_go_mod", func(t *testing.T) {
		root := realTemp(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(root, "go.mod"), "not a valid go.mod syntax !!!\n")
		aPath := filepath.Join(root, "a.go")
		write(t, aPath, "package a\n\nfunc A() int { return 1 }\n\nvar X = A()\n")

		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		snap1 := snapOf(t, aPath)
		ans1, err1 := h.Definition(context.Background(), lookup.Loc{Path: aPath, Line: 5, Col: 9}, snap1)
		t.Logf("broken go.mod Definition(a.go): locs=%+v err=%v status=%q HoverReady=%q", ans1.Locs, err1, h.Status(), h.HoverReady())
		if err1 == nil || !noMeta(err1) || h.Status() != StatusReady || h.HoverReady() != "" {
			t.Fatalf("broken go.mod: err=%v status=%q HoverReady=%q", err1, h.Status(), h.HoverReady())
		}

		// Fix go.mod and test HoverSend and Definition.
		write(t, filepath.Join(root, "go.mod"), "module example.com/a\n\ngo 1.21\n")
		snap2 := snapOf(t, aPath)
		hov, herr := h.HoverSend(context.Background(), lookup.Loc{Path: aPath, Line: 5, Col: 9}, snap2)
		t.Logf("after fixing go.mod, HoverSend(a.go): text=%q err=%v", hov, herr)
		if herr != nil || !strings.Contains(hov, "func A()") {
			t.Fatalf("HoverSend after fixing go.mod = %q, %v", hov, herr)
		}
	})

	t.Run("nested_mod_no_root_gomod", func(t *testing.T) {
		root := realTemp(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(root, "sub", "go.mod"), "module example.com/sub\n\ngo 1.21\n")
		aPath := filepath.Join(root, "sub", "a.go")
		wPath := filepath.Join(root, "sub", "x_plan9.go")
		write(t, aPath, "package sub\n\nfunc A() int { return 1 }\n\nvar X = A()\n")
		write(t, wPath, "package sub\n\nfunc W() {}\n")

		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		snap := snapOf(t, wPath)
		_, errW := h.Definition(context.Background(), lookup.Loc{Path: wPath, Line: 3, Col: 6}, snap)
		t.Logf("nested mod Definition(x_plan9.go): err=%v status=%q HoverReady=%q", errW, h.Status(), h.HoverReady())
		hov, herr := h.Hover(context.Background(), lookup.Loc{Path: aPath, Line: 5, Col: 9}, snap)
		t.Logf("nested mod subsequent Hover(sub/a.go): text=%q err=%v", hov, herr)
	})
}

// Probe Q1 for newly created files, files fed in batch, build tag change, and idle restart.
func TestZZRevNoMetaRealQ1NewFileAndIdleRestart(t *testing.T) {
	bin := realGopls(t)

	t.Run("new_file_in_batch", func(t *testing.T) {
		root := realTemp(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.21\n")
		aPath := filepath.Join(root, "a.go")
		write(t, aPath, "package p\n\nfunc A() int { return 1 }\n\nvar X = A()\n")

		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		// Warm folder.
		if _, err := h.Definition(context.Background(), lookup.Loc{Path: aPath, Line: 5, Col: 9}, snapOf(t, aPath)); err != nil {
			t.Fatal(err)
		}

		// Create new file in same package and in a new package, immediately query via batch.
		newSame := filepath.Join(root, "new_same.go")
		write(t, newSame, "package p\n\nfunc NewSame() int { return A() }\n")
		newPkg := filepath.Join(root, "sub", "new_pkg.go")
		write(t, newPkg, "package sub\n\nimport \"example.com/p\"\n\nvar Z = p.NewSame()\n")
		snap := snapOf(t, newPkg)

		ans1, err1 := h.Definition(context.Background(), lookup.Loc{Path: newSame, Line: 3, Col: 29}, snap)
		t.Logf("new_same.go Definition(A): locs=%+v err=%v", ans1.Locs, err1)
		if err1 != nil || len(ans1.Locs) != 1 || filepath.Base(ans1.Locs[0].Path) != "a.go" {
			t.Fatalf("new_same.go Definition(A) = %+v, %v", ans1.Locs, err1)
		}
		ans2, err2 := h.Definition(context.Background(), lookup.Loc{Path: newPkg, Line: 5, Col: 11}, snap)
		t.Logf("new_pkg.go Definition(NewSame): locs=%+v err=%v", ans2.Locs, err2)
		if err2 != nil || len(ans2.Locs) != 1 || filepath.Base(ans2.Locs[0].Path) != "new_same.go" {
			t.Fatalf("new_pkg.go Definition(NewSame) = %+v, %v", ans2.Locs, err2)
		}
	})

	t.Run("idle_restart_then_nometa", func(t *testing.T) {
		root := realTemp(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.21\n")
		aPath := filepath.Join(root, "a.go")
		wPath := filepath.Join(root, "x_plan9.go")
		write(t, aPath, "package p\n\nfunc A() int { return 1 }\n\nvar X = A()\n")
		write(t, wPath, "package p\n\nfunc W() {}\n")

		fr := newHooked(t, Options{Binary: bin, Idle: 80 * time.Millisecond})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		snap := snapOf(t, aPath)
		if _, err := h.Definition(context.Background(), lookup.Loc{Path: aPath, Line: 5, Col: 9}, snap); err != nil {
			t.Fatal(err)
		}
		wait(t, fr.stop, "idle")

		// Immediately ask x_plan9.go after idle restart.
		_, errW := h.Definition(context.Background(), lookup.Loc{Path: wPath, Line: 3, Col: 6}, snap)
		t.Logf("after idle restart Definition(x_plan9.go): err=%v status=%q HoverReady=%q", errW, h.Status(), h.HoverReady())
		if errW == nil || h.Status() != StatusReady || h.HoverReady() != "" {
			t.Fatalf("after idle restart: err=%v status=%q HoverReady=%q", errW, h.Status(), h.HoverReady())
		}
		hov, herr := h.Hover(context.Background(), lookup.Loc{Path: aPath, Line: 5, Col: 9}, snap)
		t.Logf("Hover(a.go) after idle restart + nometa: text=%q err=%v", hov, herr)
		if herr != nil || !strings.Contains(hov, "func A()") {
			t.Fatalf("Hover(a.go) = %q, %v", hov, herr)
		}
	})
}

// Probe every other case where gopls v0.24.0 might return "no package metadata for file"
// or "no identifier found" across Definition, References, Implementations, Rename, Hover.
func TestZZRevNoMetaRealOtherCases(t *testing.T) {
	bin := realGopls(t)

	cases := []struct {
		name      string
		file, src string
		line, col int
		kind      string // def, refs, impl, rename
	}{
		{"testdata", "testdata/t.go", "package t\n\nfunc T() {}\n", 3, 6, "def"},
		{"underscore_dir", "_ignored/i.go", "package i\n\nfunc I() {}\n", 3, 6, "def"},
		{"dot_dir", ".hidden/h.go", "package h\n\nfunc H() {}\n", 3, 6, "def"},
		{"build_ignore", "script.go", "//go:build ignore\n\npackage main\n\nfunc main() {}\n", 5, 6, "def"},
		{"non_go_txt", "notes.txt", "hello world\n", 1, 2, "def"},
		{"asm_in_pkg", "asm.s", "TEXT ·A(SB),0,$0\n\tRET\n", 1, 7, "refs"},
		{"refs_plan9", "x_plan9.go", "package p\n\nfunc W() {}\n", 3, 6, "refs"},
		{"impl_plan9", "x_plan9.go", "package p\n\nfunc W() {}\n", 3, 6, "impl"},
		{"refs_comment_noident", "a.go", "", 2, 4, "refs"},
		{"rename_comment_noident", "a.go", "", 2, 4, "rename"},
		{"impl_comment", "a.go", "", 2, 4, "impl"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := realTemp(t)
			write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
			write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.21\n")
			write(t, filepath.Join(root, "a.go"), "package p\n// a comment\nfunc A() int { return 1 }\n\nvar X = A()\n")
			target := filepath.Join(root, filepath.FromSlash(tc.file))
			if tc.src != "" {
				write(t, target, tc.src)
			}
			fr := newHooked(t, Options{Binary: bin})
			h := fr.Handle(root, ModeGopls, nil)
			t.Cleanup(h.Release)

			snap := snapOf(t, filepath.Join(root, "a.go"))
			at := lookup.Loc{Path: target, Line: tc.line, Col: tc.col}
			var err error
			switch tc.kind {
			case "def":
				_, err = h.Definition(context.Background(), at, snap)
			case "refs":
				_, err = h.References(context.Background(), at, snap)
			case "impl":
				_, err = h.Implementations(context.Background(), at, snap)
			case "rename":
				_, err = h.Rename(context.Background(), at, snap, "B")
			}
			t.Logf("%s (%s): err=%v noMeta=%v noIdent=%v status=%q HoverReady=%q",
				tc.name, tc.kind, err, noMeta(err), errors.Is(err, lookup.ErrNoIdent), h.Status(), h.HoverReady())
			switch tc.name {
			case "non_go_txt":
				if err == nil || h.Status() != StatusLoading || h.HoverReady() != "gopls loading" {
					t.Fatalf("non_go_txt: err=%v status=%q HoverReady=%q; want non-answer error staying loading", err, h.Status(), h.HoverReady())
				}
			case "refs_plan9", "impl_plan9":
				if !noMeta(err) || h.Status() != StatusReady || h.HoverReady() != "" {
					t.Fatalf("%s: err=%v status=%q HoverReady=%q; want noMeta + ready", tc.name, err, h.Status(), h.HoverReady())
				}
			case "refs_comment_noident", "rename_comment_noident", "impl_comment":
				if !errors.Is(err, lookup.ErrNoIdent) || h.Status() != StatusReady || h.HoverReady() != "" {
					t.Fatalf("%s: err=%v status=%q HoverReady=%q; want ErrNoIdent + ready", tc.name, err, h.Status(), h.HoverReady())
				}
			default:
				if err != nil || h.Status() != StatusReady || h.HoverReady() != "" {
					t.Fatalf("%s: err=%v status=%q HoverReady=%q; want answered + ready", tc.name, err, h.Status(), h.HoverReady())
				}
			}
		})
	}

	t.Run("unsaved_new_file_not_on_disk", func(t *testing.T) {
		root := realTemp(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.21\n")
		aPath := filepath.Join(root, "a.go")
		write(t, aPath, "package p\n\nfunc A() int { return 1 }\n\nvar X = A()\n")
		newPath := filepath.Join(root, "unsaved_new.go")

		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		if err := h.Open(newPath, 1, "package p\n\nfunc U() int { return A() }\n"); err != nil {
			t.Fatal(err)
		}
		snap := snapOf(t, aPath)
		ans, err := h.Definition(context.Background(), lookup.Loc{Path: newPath, Line: 3, Col: 23}, snap)
		t.Logf("unsaved new file Definition: locs=%+v err=%v status=%q HoverReady=%q", ans.Locs, err, h.Status(), h.HoverReady())
	})

	t.Run("outside_goroot_excluded_file", func(t *testing.T) {
		root := realTemp(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.21\n")
		aPath := filepath.Join(root, "a.go")
		write(t, aPath, "package p\n\nfunc A() int { return 1 }\n")
		goroot := goEnvIn(root, nil).goroot
		otherOS := "file_windows.go"
		if runtime.GOOS == "windows" {
			otherOS = "file_unix.go"
		}
		exclFile := filepath.Join(goroot, "src", "os", otherOS)
		if _, err := os.Stat(exclFile); err != nil {
			t.Fatalf("missing %s: %v", exclFile, err)
		}
		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		snap := snapOf(t, aPath)
		_, err := h.Definition(context.Background(), lookup.Loc{Path: exclFile, Line: 1, Col: 9, Outside: true}, snap)
		t.Logf("outside GOROOT excluded file: err=%v status=%q HoverReady=%q", err, h.Status(), h.HoverReady())
		if err == nil || !noMeta(err) {
			t.Fatalf("outside GOROOT excluded file: err=%v, want noMeta", err)
		}
		if st, hr := h.Status(), h.HoverReady(); st != StatusReady || hr != "" {
			t.Fatalf("outside GOROOT excluded file: status=%q HoverReady=%q, want ready, \"\"", st, hr)
		}
	})
}

// Probe Q2 with real gopls: batch re-hash after noMeta, overlay+batch+noMeta, and load-table sweep after noMeta.
func TestZZRevNoMetaRealQ2RehashAndLoadSweep(t *testing.T) {
	bin := realGopls(t)

	t.Run("batch_rehash_disk_change_then_nometa", func(t *testing.T) {
		root := realTemp(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.21\n")
		aPath := filepath.Join(root, "a.go")
		bPath := filepath.Join(root, "b.go")
		wPath := filepath.Join(root, "x_plan9.go")
		write(t, aPath, "package p\n\nvar X = B()\n")
		write(t, bPath, "package p\n\nfunc B() int { return 1 }\n")
		write(t, wPath, "package p\n\nfunc W() {}\n")

		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		ans0, err := h.Definition(context.Background(), lookup.Loc{Path: aPath, Line: 3, Col: 9}, snapOf(t, aPath))
		if err != nil || len(ans0.Locs) != 1 || ans0.Locs[0].Line != 3 {
			t.Fatalf("warm Definition = %+v, %v", ans0.Locs, err)
		}

		// Edit b.go on disk so B moves to line 6.
		write(t, bPath, "package p\n\n\n\n\nfunc B() int { return 2 }\n")
		snap1 := snapOf(t, aPath)

		// Ask x_plan9.go with snap1: sends batch [b.go], gets noMeta, re-hashes b.go (matches snap1).
		if _, err := h.Definition(context.Background(), lookup.Loc{Path: wPath, Line: 3, Col: 6}, snap1); err == nil {
			t.Fatal("premise: x_plan9.go answered")
		}

		// DefinitionAsIs sends NOTHING: real gopls must already hold line 6!
		ans1, err := h.DefinitionAsIs(context.Background(), lookup.Loc{Path: aPath, Line: 3, Col: 9}, snap1)
		if err != nil || len(ans1.Locs) != 1 || ans1.Locs[0].Line != 6 {
			t.Fatalf("DefinitionAsIs after batch+noMeta = %+v, %v; want b.go:6", ans1.Locs, err)
		}
	})

	t.Run("batch_with_unsaved_overlay_then_nometa_then_close", func(t *testing.T) {
		root := realTemp(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.21\n")
		aPath := filepath.Join(root, "a.go")
		bPath := filepath.Join(root, "b.go")
		wPath := filepath.Join(root, "x_plan9.go")
		write(t, aPath, "package p\n\nvar X = B()\n")
		write(t, bPath, "package p\n\nfunc B() int { return 1 }\n")
		write(t, wPath, "package p\n\nfunc W() {}\n")

		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		if _, err := h.Definition(context.Background(), lookup.Loc{Path: aPath, Line: 3, Col: 9}, snapOf(t, aPath)); err != nil {
			t.Fatal(err)
		}

		// Open overlay on b.go (line 8), then change disk b.go to line 6.
		if err := h.Open(bPath, 1, "package p\n\n\n\n\n\n\nfunc B() int { return 8 }\n"); err != nil {
			t.Fatal(err)
		}
		write(t, bPath, "package p\n\n\n\n\nfunc B() int { return 6 }\n")
		snap1 := snapOf(t, aPath)

		// Question on x_plan9.go sends batch [b.go], gets noMeta, re-hashes disk (matches snap1).
		if _, err := h.Definition(context.Background(), lookup.Loc{Path: wPath, Line: 3, Col: 6}, snap1); err == nil {
			t.Fatal("premise: x_plan9.go answered")
		}

		// Close overlay (simulating save/close): unsend must force re-send of b.go -> line 6.
		if err := h.Close(bPath); err != nil {
			t.Fatal(err)
		}
		ans, err := h.Definition(context.Background(), lookup.Loc{Path: aPath, Line: 3, Col: 9}, snap1)
		if err != nil || len(ans.Locs) != 1 || ans.Locs[0].Line != 6 {
			t.Fatalf("after Close(b.go) + Definition: %+v, %v; want b.go:6", ans.Locs, err)
		}
	})

	t.Run("load_sweep_first_answer_nometa", func(t *testing.T) {
		root := realTemp(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.21\n")
		aPath := filepath.Join(root, "a.go")
		bPath := filepath.Join(root, "b.go")
		wPath := filepath.Join(root, "x_plan9.go")
		origB := "package p\n\nfunc B() int { return 1 }\n"
		modB := "package p\n\n\n\n\nfunc B() int { return 6 }\n"
		write(t, aPath, "package p\n\nvar X = B()\n")
		write(t, bPath, origB)
		write(t, wPath, "package p\n\nfunc W() {}\n")

		// Walk before b.go changes.
		snap0 := snapOf(t, aPath)
		time.Sleep(25 * time.Millisecond)
		// Modify b.go before first load so gopls loads modB (line 6), mtime >= loadSince.
		write(t, bPath, modB)

		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		// First question is x_plan9.go -> noMeta -> load sweep must mark b.go!
		if _, err := h.Definition(context.Background(), lookup.Loc{Path: wPath, Line: 3, Col: 6}, snap0); err == nil {
			t.Fatal("premise: x_plan9.go answered")
		}

		// Revert b.go back to origB (line 3), matching snap0!
		write(t, bPath, origB)
		snapBack := snapOf(t, aPath)

		// DefinitionAsIs MUST refuse ("other") because load sweep marked b.go.
		if ans, err := h.DefinitionAsIs(context.Background(), lookup.Loc{Path: aPath, Line: 3, Col: 9}, snapBack); !notAsIs(err, "other") {
			t.Fatalf("DefinitionAsIs after load-sweep+revert = %+v, %v; want NotAsIs(other)", ans.Locs, err)
		}
		// Walk-first Definition MUST resend b.go and see line 3 (not stale line 6).
		ans, err := h.Definition(context.Background(), lookup.Loc{Path: aPath, Line: 3, Col: 9}, snapBack)
		if err != nil || len(ans.Locs) != 1 || ans.Locs[0].Line != 3 {
			t.Fatalf("Definition after load-sweep+revert = %+v, %v; want b.go:3", ans.Locs, err)
		}
	})
}

// Guard: all query kinds (Definition, References, Implementations) on noMeta and noIdent
// mark ready, clear f.load, make HoverReady "" and preserve exact error words;
// non-answer errors (other RPC error, crash, cancel) do NOT mark ready and resend batch whole.
func TestZZRevNoMetaGuardsKindsAndErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script string
		errMsg string
		ask    func(*Handle, context.Context, string) error
		check  func(*testing.T, error)
	}{
		{
			name:   "def_nometa",
			script: "def.json",
			errMsg: "ERR:no package metadata for file file:///x/a.go",
			ask: func(h *Handle, ctx context.Context, root string) error {
				_, err := h.Definition(ctx, atCall(root), snapOf(t, filepath.Join(root, "a.go")))
				return err
			},
			check: func(t *testing.T, err error) {
				var rpc *goplsclient.RPCError
				if !errors.As(err, &rpc) || !strings.Contains(rpc.Message, "no package metadata for file") {
					t.Fatalf("err = %v, want RPCError no package metadata", err)
				}
			},
		},
		{
			name:   "refs_nometa",
			script: "refs.json",
			errMsg: "ERR:no package metadata for file file:///x/a.go",
			ask: func(h *Handle, ctx context.Context, root string) error {
				_, err := h.References(ctx, atCall(root), snapOf(t, filepath.Join(root, "a.go")))
				return err
			},
			check: func(t *testing.T, err error) {
				var rpc *goplsclient.RPCError
				if !errors.As(err, &rpc) || !strings.Contains(rpc.Message, "no package metadata for file") {
					t.Fatalf("err = %v, want RPCError no package metadata", err)
				}
			},
		},
		{
			name:   "impl_nometa",
			script: "impl.json",
			errMsg: "ERR:no package metadata for file file:///x/a.go",
			ask: func(h *Handle, ctx context.Context, root string) error {
				_, err := h.Implementations(ctx, atCall(root), snapOf(t, filepath.Join(root, "a.go")))
				return err
			},
			check: func(t *testing.T, err error) {
				var rpc *goplsclient.RPCError
				if !errors.As(err, &rpc) || !strings.Contains(rpc.Message, "no package metadata for file") {
					t.Fatalf("err = %v, want RPCError no package metadata", err)
				}
			},
		},
		{
			name:   "def_noident",
			script: "def.json",
			errMsg: "ERR:no identifier found",
			ask: func(h *Handle, ctx context.Context, root string) error {
				_, err := h.Definition(ctx, atCall(root), snapOf(t, filepath.Join(root, "a.go")))
				return err
			},
			check: func(t *testing.T, err error) {
				if !errors.Is(err, lookup.ErrNoIdent) {
					t.Fatalf("err = %v, want ErrNoIdent", err)
				}
			},
		},
		{
			name:   "refs_noident",
			script: "refs.json",
			errMsg: "ERR:no identifier found",
			ask: func(h *Handle, ctx context.Context, root string) error {
				_, err := h.References(ctx, atCall(root), snapOf(t, filepath.Join(root, "a.go")))
				return err
			},
			check: func(t *testing.T, err error) {
				if !errors.Is(err, lookup.ErrNoIdent) {
					t.Fatalf("err = %v, want ErrNoIdent", err)
				}
			},
		},
		{
			name:   "impl_noident",
			script: "impl.json",
			errMsg: "ERR:no identifier found",
			ask: func(h *Handle, ctx context.Context, root string) error {
				_, err := h.Implementations(ctx, atCall(root), snapOf(t, filepath.Join(root, "a.go")))
				return err
			},
			check: func(t *testing.T, err error) {
				if !errors.Is(err, lookup.ErrNoIdent) {
					t.Fatalf("err = %v, want ErrNoIdent", err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fk := newFake(t)
			root := newRepo(t)
			fk.set(tc.script, tc.errMsg)
			fr := newHooked(t, fk.options())
			h := fr.Handle(root, ModeGopls, nil)
			t.Cleanup(h.Release)

			err := tc.ask(h, context.Background(), root)
			tc.check(t, err)
			if st, hr := h.Status(), h.HoverReady(); st != StatusReady || hr != "" {
				t.Fatalf("status=%q HoverReady=%q; want ready, \"\"", st, hr)
			}
			var f *folder
			withLock(&fr.mu, func() { f = fr.folders[root] })
			if f.load.Load() != nil {
				t.Fatal("f.load not cleared after answered error")
			}
		})
	}

	t.Run("other_rpc_error_stays_loading_and_resends_batch", func(t *testing.T) {
		fk := newFake(t)
		root := newRepo(t)
		fk.set("def.json", "ERR:internal server error")
		fr := newHooked(t, fk.options())
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go"))); err == nil {
			t.Fatal("want error")
		}
		if st, hr := h.Status(), h.HoverReady(); st != StatusLoading || hr != "gopls loading" {
			t.Fatalf("other RPC error: status=%q HoverReady=%q; want loading, gopls loading", st, hr)
		}
		var f *folder
		withLock(&fr.mu, func() { f = fr.folders[root] })
		if f.load.Load() == nil {
			t.Fatal("f.load cleared on non-answer RPC error")
		}
	})

	t.Run("crash_does_not_mark_ready", func(t *testing.T) {
		fk := newFake(t)
		root := newRepo(t)
		fk.set("crash", "")
		fr := newHooked(t, fk.options())
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		_, err := h.Definition(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go")))
		var re *lookup.RetryError
		if !errors.As(err, &re) || re.Reason != "crashed" {
			t.Fatalf("crash err = %v, want RetryError(crashed)", err)
		}
		if st := h.Status(); st == StatusReady {
			t.Fatalf("status=%q after crash, must not be ready", st)
		}
	})

	t.Run("stale_client_nometa_does_not_mark_ready", func(t *testing.T) {
		fk := newFake(t)
		root := newRepo(t)
		fk.set("def.json", "ERR:no package metadata for file file:///x/a.go")
		fk.set("hold", "")
		fr := newHooked(t, fk.options())
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		done := make(chan error, 1)
		go func() {
			_, err := h.Definition(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go")))
			done <- err
		}()
		waitFake(t, fk, "textDocument/definition", 1)
		h.StopNow()
		fk.unset("hold")
		<-done
		if st := h.Status(); st == StatusReady {
			t.Fatalf("status=%q after StopNow + late noMeta; must not be ready", st)
		}
	})

	t.Run("asis_nometa_does_not_bypass_unsaved_or_stop", func(t *testing.T) {
		fk, root, _, h := readyHover(t)
		snap := snapOf(t, filepath.Join(root, "a.go"))
		fk.set("def.json", "ERR:no package metadata for file file:///x/a.go")
		fk.set("hold", "")
		done := make(chan error, 1)
		go func() {
			_, err := h.DefinitionAsIs(context.Background(), atCall(root), snap)
			done <- err
		}()
		waitFake(t, fk, "textDocument/definition", 3) // 2 from readyHover + 1 from DefinitionAsIs
		if err := h.Open(filepath.Join(root, "a.go"), 1, srcA+"\n// unsaved\n"); err != nil {
			fk.unset("hold")
			<-done
			t.Fatal(err)
		}
		fk.unset("hold")
		<-done
		// Even though status is ready, nothing reads "ready" as "as is": HoverReady and asIs still refuse "unsaved buffer".
		if hr := h.HoverReady(); hr != "unsaved buffer" {
			t.Fatalf("HoverReady after asIs noMeta with overlay = %q, want unsaved buffer", hr)
		}
		if _, err := h.Hover(context.Background(), atCall(root), snap); !notAsIs(err, "unsaved buffer") {
			t.Fatalf("Hover after asIs noMeta with overlay = %v, want NotAsIs(unsaved buffer)", err)
		}
		if err := h.Close(filepath.Join(root, "a.go")); err != nil {
			t.Fatal(err)
		}
		// StopNow during Hover returning late noMeta must not mark status ready.
		fk.set("hover.json", "ERR:no package metadata for file file:///x/a.go")
		fk.unset("def.json")
		if _, err := h.Definition(context.Background(), atCall(root), snap); err != nil {
			t.Fatal(err)
		}
		fk.set("hold", "")
		hdone := make(chan error, 1)
		go func() {
			_, err := h.Hover(context.Background(), atCall(root), snap)
			hdone <- err
		}()
		waitFake(t, fk, "textDocument/hover", 1)
		h.StopNow()
		fk.unset("hold")
		<-hdone
		if st := h.Status(); st == StatusReady {
			t.Fatalf("status=%q after StopNow + late Hover noMeta; must not be ready", st)
		}
	})
}

// renameFakeGopls writes a tiny fake LSP script that supports scripted
// textDocument/rename responses, optional hold, and logs received methods.
func renameFakeGopls(t *testing.T) (script, dir string) {
	t.Helper()
	dir = t.TempDir()
	script = filepath.Join(dir, "rename-fake.sh")
	body := `#!/bin/sh
exec python3 -c '
import sys, json, time, os

d = sys.argv[1]
logp = os.path.join(d, "log")

def read_msg():
    n = 0
    while True:
        line = sys.stdin.buffer.readline()
        if not line:
            return None
        s = line.strip()
        if not s:
            break
        if s.lower().startswith(b"content-length:"):
            n = int(s.split(b":", 1)[1].strip())
    return json.loads(sys.stdin.buffer.read(n))

def send_msg(obj):
    raw = json.dumps(obj).encode()
    sys.stdout.buffer.write(f"Content-Length: {len(raw)}\r\n\r\n".encode() + raw)
    sys.stdout.buffer.flush()

while True:
    msg = read_msg()
    if msg is None:
        break
    m = msg.get("method", "")
    with open(logp, "a") as f:
        f.write(m + "\n")
        f.flush()
    mid = msg.get("id")
    if m == "initialize":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": {"capabilities": {}}})
    elif m == "textDocument/rename":
        while os.path.exists(os.path.join(d, "hold")):
            time.sleep(0.002)
        p = os.path.join(d, "rename.txt")
        if os.path.exists(p):
            s = open(p).read()
            if s.startswith("ERR:"):
                send_msg({"jsonrpc": "2.0", "id": mid, "error": {"code": 0, "message": s[4:]}})
            else:
                send_msg({"jsonrpc": "2.0", "id": mid, "result": json.loads(s)})
        else:
            send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
    elif m == "textDocument/definition":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": []})
    elif m == "shutdown":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
    elif m == "exit":
        break
    elif mid is not None:
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
' "` + dir + `"
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, dir
}

// Guard: Rename agrees with Definition/References/Implementations on noMeta, noIdent,
// other RPC errors, batch re-hash, load sweep, and stale client.
func TestZZRevNoMetaGuardsRenameFake(t *testing.T) {
	t.Run("rename_nometa_and_noident_ready", func(t *testing.T) {
		for _, tc := range []struct {
			name, resp string
			wantNoId   bool
		}{
			{"nometa", "ERR:no package metadata for file file:///x/a.go", false},
			{"noident", "ERR:no identifier found", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				script, dir := renameFakeGopls(t)
				write(t, filepath.Join(dir, "rename.txt"), tc.resp)
				root := newRepo(t)
				fr := newHooked(t, Options{Binary: script})
				h := fr.Handle(root, ModeGopls, nil)
				t.Cleanup(h.Release)

				_, err := h.Rename(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go")), "NewName")
				if tc.wantNoId {
					if !errors.Is(err, lookup.ErrNoIdent) {
						t.Fatalf("err = %v, want ErrNoIdent", err)
					}
				} else {
					var rpc *goplsclient.RPCError
					if !errors.As(err, &rpc) || !strings.Contains(rpc.Message, "no package metadata for file") {
						t.Fatalf("err = %v, want RPCError no package metadata", err)
					}
				}
				if st, hr := h.Status(), h.HoverReady(); st != StatusReady || hr != "" {
					t.Fatalf("status=%q HoverReady=%q; want ready, \"\"", st, hr)
				}
				var f *folder
				withLock(&fr.mu, func() { f = fr.folders[root] })
				if f.load.Load() != nil {
					t.Fatal("f.load not cleared after Rename answered error")
				}
			})
		}
	})

	t.Run("rename_other_rpc_error_stays_loading_and_resends_batch", func(t *testing.T) {
		script, dir := renameFakeGopls(t)
		write(t, filepath.Join(dir, "rename.txt"), "ERR:cannot rename builtin")
		root := newRepo(t)
		fr := newHooked(t, Options{Binary: script})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		if _, err := h.Rename(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go")), "NewName"); err == nil {
			t.Fatal("want error")
		}
		if st, hr := h.Status(), h.HoverReady(); st != StatusLoading || hr != "gopls loading" {
			t.Fatalf("status=%q HoverReady=%q; want loading, gopls loading", st, hr)
		}
		var f *folder
		withLock(&fr.mu, func() { f = fr.folders[root] })
		if f.load.Load() == nil {
			t.Fatal("f.load cleared on non-answer Rename RPC error")
		}
	})

	t.Run("rename_batch_rehash_and_load_sweep_on_nometa", func(t *testing.T) {
		script, dir := renameFakeGopls(t)
		logFile := filepath.Join(dir, "log")
		write(t, filepath.Join(dir, "rename.txt"), "ERR:no package metadata for file file:///x/a.go")
		root := newRepo(t)
		xPath := filepath.Join(root, "x.go")
		write(t, xPath, srcW)

		fr := newHooked(t, Options{Binary: script})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		// First question is Rename -> noMeta, while x.go changes during load then reverts.
		snap0 := snapOf(t, filepath.Join(root, "a.go"))
		write(t, filepath.Join(dir, "hold"), "")
		done := make(chan error, 1)
		go func() {
			_, err := h.Rename(context.Background(), atCall(root), snap0, "NewName")
			done <- err
		}()
		eventually(t, "rename reached fake", func() bool { return countLogMethod(t, logFile, "textDocument/rename") >= 1 })
		write(t, xPath, srcG)
		write(t, xPath, srcW)
		if err := os.Remove(filepath.Join(dir, "hold")); err != nil {
			t.Fatal(err)
		}
		<-done

		// Load sweep must have marked x.go; DefinitionAsIs must refuse "other".
		if _, err := h.DefinitionAsIs(context.Background(), atCall(root), snap0); !notAsIs(err, "other") {
			t.Fatalf("DefinitionAsIs after Rename load-sweep: %v, want NotAsIs(other)", err)
		}
		// Walk-first Definition sends x.go, then a quiet Rename+noMeta batch keeps it clean.
		if _, err := h.Definition(context.Background(), atCall(root), snap0); err != nil {
			t.Fatal(err)
		}
		write(t, xPath, srcG)
		snapG := snapOf(t, filepath.Join(root, "a.go"))
		if _, err := h.Rename(context.Background(), atCall(root), snapG, "NewName"); err == nil {
			t.Fatal("want noMeta")
		}
		batches := countLogMethod(t, logFile, "workspace/didChangeWatchedFiles")
		if _, err := h.DefinitionAsIs(context.Background(), atCall(root), snapG); err != nil {
			t.Fatalf("DefinitionAsIs after quiet Rename+noMeta batch: %v, want nil", err)
		}
		if _, err := h.Definition(context.Background(), atCall(root), snapG); err != nil {
			t.Fatal(err)
		}
		if got := countLogMethod(t, logFile, "workspace/didChangeWatchedFiles"); got != batches {
			t.Fatalf("quiet Rename+noMeta batch was resent: batches %d -> %d", batches, got)
		}
	})
}

// Guard: batch re-hash and load sweep on noMeta for Definition and HoverSend (fake gopls).
func TestZZRevNoMetaGuardsBatchAndHoverSendFake(t *testing.T) {
	t.Run("def_quiet_batch_nometa_not_resent_and_changed_batch_resent", func(t *testing.T) {
		r := newSentRig(t)
		write(t, r.x(), srcW)
		snap := r.snap()
		r.fk.set("def.json", "ERR:no package metadata for file file:///x/a.go")
		if _, err := r.h.Definition(context.Background(), atCall(r.root), snap); err == nil {
			t.Fatal("want noMeta")
		}
		r.fk.unset("def.json")
		n := r.batches()
		if got := r.asIs(snap); got != "" {
			t.Fatalf("asIs after quiet batch+noMeta: %q, want empty", got)
		}
		r.def(snap)
		if r.batches() != n {
			t.Fatalf("quiet batch+noMeta was resent: %q", r.lastBatch())
		}

		// Now change x.go during a noMeta call, then undo back to snapG.
		write(t, r.x(), srcG)
		snapG := r.snap()
		r.fk.set("def.json", "ERR:no package metadata for file file:///x/a.go")
		if err := r.held(context.Background(), snapG, func() { write(t, r.x(), srcW) }); err == nil {
			t.Fatal("want noMeta")
		}
		r.fk.unset("def.json")
		write(t, r.x(), srcG)
		r.wantAgain("x.go:2")
	})

	t.Run("def_other_rpc_error_resends_quiet_batch", func(t *testing.T) {
		r := newSentRig(t)
		write(t, r.x(), srcW)
		snap := r.snap()
		r.fk.set("def.json", "ERR:some unexpected rpc error")
		if _, err := r.h.Definition(context.Background(), atCall(r.root), snap); err == nil {
			t.Fatal("want error")
		}
		r.fk.unset("def.json")
		r.wantAgain("x.go:2")
	})

	t.Run("hover_send_quiet_batch_nometa_not_resent", func(t *testing.T) {
		r := newSentRig(t)
		write(t, r.x(), srcW)
		snap := r.snap()
		r.fk.set("hover.json", "ERR:no package metadata for file file:///x/a.go")
		if _, err := r.h.HoverSend(context.Background(), atCall(r.root), snap); err == nil {
			t.Fatal("want noMeta")
		}
		r.fk.unset("hover.json")
		n := r.batches()
		if got := r.asIs(snap); got != "" {
			t.Fatalf("asIs after quiet HoverSend+noMeta: %q, want empty", got)
		}
		r.def(snap)
		if r.batches() != n {
			t.Fatalf("quiet HoverSend+noMeta batch was resent: %q", r.lastBatch())
		}
	})
}

// Real-gopls hardcore probes for:
// 1. Q1: go.mod / go.work reinit while folder is StatusLoading (after a cut Q1 that actually reached StatusLoading)
// 2. Q1: concurrent heavy typecheck + noMeta on excluded file
// 3. Q2: unread file modified W->G->W right after first noMeta clears f.load (vs normal answer in another package)
// 4. Q1/other: deleted file on disk (no overlay vs overlay), broken import, build-tagged file in testdata
func TestZZRevNoMetaRealHardcoreQ1Q2(t *testing.T) {
	bin := realGopls(t)

	t.Run("q1_gomod_reinit_while_loading", func(t *testing.T) {
		root := realTemp(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(root, "go.mod"), "module example.com/m\n\ngo 1.21\n")
		aPath := filepath.Join(root, "a.go")
		wPath := filepath.Join(root, "x_plan9.go")
		write(t, aPath, "package m\n\nfunc A() int { return 1 }\n\nvar X = A()\n")
		write(t, wPath, "package m\n\nfunc W() {}\n")
		for i := range 40 {
			p := filepath.Join(root, fmt.Sprintf("p%02d", i), "p.go")
			write(t, p, fmt.Sprintf("package p%02d\n\nimport \"example.com/m\"\n\nvar V%d = m.A()\n", i, i))
		}

		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		snap1 := snapOf(t, aPath)
		ctx1, cancel1 := context.WithCancel(context.Background())
		done1 := make(chan error, 1)
		go func() {
			_, err := h.Definition(ctx1, lookup.Loc{Path: aPath, Line: 5, Col: 9}, snap1)
			done1 <- err
		}()
		// Wait until folder actually enters StatusLoading (AddFolders sent, f.load != nil), then cancel Q1.
		waitStatus(t, h, StatusLoading)
		cancel1()
		err1 := <-done1
		t.Logf("Q1 cancelled at StatusLoading: err=%v status=%q HoverReady=%q", err1, h.Status(), h.HoverReady())

		// Edit go.mod on disk (forces reinit = true -> result.initialized = false in gopls).
		write(t, filepath.Join(root, "go.mod"), "module example.com/m\n\ngo 1.21\n// reinit\n")
		snap2 := snapOf(t, wPath)

		t0 := time.Now()
		_, err2 := h.Definition(context.Background(), lookup.Loc{Path: wPath, Line: 3, Col: 6}, snap2)
		dt := time.Since(t0)
		doing, _ := h.Doing()
		t.Logf("Q2 after go.mod reinit: took=%v err=%v status=%q HoverReady=%q Doing=%q",
			dt, err2, h.Status(), h.HoverReady(), doing)

		// Immediately check References(A) and Hover(A) — must be complete (42 refs: decl + X + 40 subpkgs)!
		hov, herr := h.Hover(context.Background(), lookup.Loc{Path: aPath, Line: 5, Col: 9}, snap2)
		refs, rerr := h.References(context.Background(), lookup.Loc{Path: aPath, Line: 3, Col: 6}, snap2)
		t.Logf("immediate after go.mod reinit + noMeta: Hover=%q (%v), References(A)=%d (%v)", hov, herr, len(refs.Locs), rerr)
		if herr != nil || !strings.Contains(hov, "func A()") {
			t.Errorf("Hover after go.mod reinit + noMeta = %q, %v", hov, herr)
		}
		if rerr != nil || len(refs.Locs) != 42 {
			t.Errorf("References(A) after go.mod reinit + noMeta = %d, %v; want 42", len(refs.Locs), rerr)
		}
	})

	t.Run("q1_gowork_reinit_while_loading", func(t *testing.T) {
		root := realTemp(t)
		write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		write(t, filepath.Join(root, "go.work"), "go 1.21\n\nuse ./a\n")
		write(t, filepath.Join(root, "a", "go.mod"), "module example.com/a\n\ngo 1.21\n")
		aPath := filepath.Join(root, "a", "a.go")
		wPath := filepath.Join(root, "a", "x_plan9.go")
		write(t, aPath, "package a\n\nfunc A() int { return 1 }\n\nvar X = A()\n")
		write(t, wPath, "package a\n\nfunc W() {}\n")
		write(t, filepath.Join(root, "b", "go.mod"), "module example.com/b\n\ngo 1.21\n")
		bPath := filepath.Join(root, "b", "b.go")
		write(t, bPath, "package b\n\nfunc B() int { return 2 }\n\nvar Y = B()\n")
		for i := range 30 {
			p := filepath.Join(root, "b", fmt.Sprintf("p%02d", i), "p.go")
			write(t, p, fmt.Sprintf("package p%02d\n\nimport \"example.com/b\"\n\nvar V%d = b.B()\n", i, i))
		}

		fr := newHooked(t, Options{Binary: bin})
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		snap1 := snapOf(t, aPath)
		ctx1, cancel1 := context.WithCancel(context.Background())
		done1 := make(chan error, 1)
		go func() {
			_, err := h.Definition(ctx1, lookup.Loc{Path: aPath, Line: 5, Col: 9}, snap1)
			done1 <- err
		}()
		waitStatus(t, h, StatusLoading)
		cancel1()
		<-done1

		// Add ./b to go.work while folder is still StatusLoading.
		write(t, filepath.Join(root, "go.work"), "go 1.21\n\nuse (\n\t./a\n\t./b\n)\n")
		snap2 := snapOf(t, wPath)
		_, err2 := h.Definition(context.Background(), lookup.Loc{Path: wPath, Line: 3, Col: 6}, snap2)
		t.Logf("Q2 after go.work add ./b while loading: err=%v status=%q HoverReady=%q", err2, h.Status(), h.HoverReady())

		refs, rerr := h.References(context.Background(), lookup.Loc{Path: bPath, Line: 3, Col: 6}, snap2)
		t.Logf("immediate References(b.B): count=%d err=%v (want 32)", len(refs.Locs), rerr)
		if rerr != nil || len(refs.Locs) != 32 {
			t.Errorf("References(b.B) = %d, %v; want 32", len(refs.Locs), rerr)
		}
	})

	t.Run("q2_unread_file_w_g_w_after_nometa_vs_normal", func(t *testing.T) {
		runCase := func(t *testing.T, firstOnExcluded bool) (string, int) {
			root := realTemp(t)
			write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
			write(t, filepath.Join(root, "go.mod"), "module example.com/p\n\ngo 1.21\n")
			aPath := filepath.Join(root, "a.go")
			bPath := filepath.Join(root, "b.go")
			wPath := filepath.Join(root, "x_plan9.go")
			cPath := filepath.Join(root, "other", "c.go")
			docW := "package p\n\n// DocW original.\nfunc B() int { return 1 }\n"
			docG := "package p\n\n\n\n\n// DocG transient.\nfunc B() int { return 2 }\n"
			write(t, aPath, "package p\n\nvar X = B()\n")
			write(t, bPath, docW)
			write(t, wPath, "package p\n\nfunc W() {}\n")
			write(t, cPath, "package other\n\nfunc C() int { return 1 }\n\nvar Z = C()\n")

			// Backdate all files 10s so mtime < loadSince.
			old := time.Now().Add(-10 * time.Second)
			for _, p := range []string{aPath, bPath, wPath, cPath} {
				if err := os.Chtimes(p, old, old); err != nil {
					t.Fatal(err)
				}
			}

			snap0 := snapOf(t, aPath)
			fr := newHooked(t, Options{Binary: bin})
			h := fr.Handle(root, ModeGopls, nil)
			t.Cleanup(h.Release)

			if firstOnExcluded {
				_, _ = h.Definition(context.Background(), lookup.Loc{Path: wPath, Line: 3, Col: 6}, snap0)
			} else {
				if _, err := h.Definition(context.Background(), lookup.Loc{Path: cPath, Line: 5, Col: 9}, snap0); err != nil {
					t.Fatal(err)
				}
			}

			// Immediately flip b.go W -> G -> W (transient change while background diagnoseSnapshot may run).
			write(t, bPath, docG)
			time.Sleep(60 * time.Millisecond)
			write(t, bPath, docW)
			snapBack := snapOf(t, aPath)

			hov, herr := h.Hover(context.Background(), lookup.Loc{Path: aPath, Line: 3, Col: 9}, snapBack)
			def, derr := h.Definition(context.Background(), lookup.Loc{Path: aPath, Line: 3, Col: 9}, snapBack)
			line := 0
			if len(def.Locs) > 0 {
				line = def.Locs[0].Line
			}
			t.Logf("firstOnExcluded=%v: Hover=%q (%v) DefLine=%d (%v)", firstOnExcluded, hov, herr, line, derr)
			return hov, line
		}

		hovEx, lineEx := runCase(t, true)
		hovNorm, lineNorm := runCase(t, false)
		t.Logf("comparison: excluded=(%q, line %d) normal=(%q, line %d)", hovEx, lineEx, hovNorm, lineNorm)
	})
}

// Race stress: concurrent Definition/References/Rename returning noMeta/noIdent alongside HoverReady, DefinitionAsIs, and StopNow.
func TestZZRevNoMetaRaceStress(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fk.set("def.json", "ERR:no package metadata for file file:///x/a.go")
	fk.set("refs.json", "ERR:no identifier found")
	fr := newHooked(t, fk.options())
	h := fr.Handle(root, ModeGopls, nil)
	t.Cleanup(h.Release)
	snap := snapOf(t, filepath.Join(root, "a.go"))

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				_ = h.HoverReady()
				_ = h.Status()
				_, _ = h.DefinitionAsIs(context.Background(), atCall(root), snap)
			}
		}
	}()
	for range 5 {
		_, _ = h.Definition(context.Background(), atCall(root), snap)
		_, _ = h.References(context.Background(), atCall(root), snap)
		h.StopNow()
		eventually(t, "stopped", func() bool { return alive(fk) == 0 })
	}
	close(stop)
	<-done
}

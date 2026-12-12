package lookup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

type whyReviewLS struct {
	leg1 func(loc Loc, snap *workspace.Snapshot) (Answer, error)
	leg2 func(loc Loc, snap *workspace.Snapshot) (Answer, error)
}

func (g *whyReviewLS) Definition(_ context.Context, loc Loc, snap *workspace.Snapshot) (Answer, error) {
	return g.leg2(loc, snap)
}

func (g *whyReviewLS) DefinitionAsIs(_ context.Context, loc Loc, snap *workspace.Snapshot) (Answer, error) {
	return g.leg1(loc, snap)
}

func (*whyReviewLS) References(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{}, ErrOff
}

func whyReviewRepo(t *testing.T, files map[string]string) (string, *workspace.Workspace) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	return root, ws
}

func whyReviewLastNote(notes []string) string {
	if len(notes) == 0 {
		return ""
	}
	return notes[len(notes)-1]
}

// BIG: index/lookup/service.go:207-212 (packageName) clears h.Stale and checks
// allFresh(&c, true), which only rejects h.Fed == FedMoved (-1) and ignores
// h.Fed > 0 (unsaved target buffer in r.Dirty). A hit at '"' in an unsaved
// file is stale for being dirty as well, yet packageName reports "walked: package name".
func TestZZWhyReviewPackageNameRejectsDirtyHit(t *testing.T) {
	root, ws := whyReviewRepo(t, map[string]string{
		"a.go": "package p\n\nvar _ = X\n",
		"d.go": "package p\n\nimport \"fmt\"\n\nvar X = fmt.Sprint\n",
	})
	ans := Answer{Locs: []Loc{{Path: filepath.Join(root, "d.go"), Line: 3, Col: 8}}}
	ls := &whyReviewLS{
		leg1: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
		leg2: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
	}
	svc := New(ws, ls).(Fast)
	req := Request{
		Kind:   KindDef,
		Pos:    &Pos{Path: "a.go", Line: 3, Col: 9},
		Name:   "X",
		Dirty:  map[string]int64{"d.go": 1},
		Budget: time.Minute,
	}
	res, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil || conf != nil {
		t.Fatalf("LookupFast: conf=%v err=%v", conf != nil, err)
	}
	if got := whyReviewLastNote(res.Notes); got == NoteWalked+"package name" {
		t.Fatalf("packageName fired on a hit that was also stale from r.Dirty (Fed=1): notes=%q", res.Notes)
	}
}

// BIG: index/lookup/service.go:207-212 (packageName) does not check res.Stale
// or !h.External. A single unstale External hit with Lib == "" (e.g., a file
// directly inside GOMODCACHE, where goEnv.external accepts under(abs, modcache)
// while goEnv.where returns "" because filepath.Dir(abs) == modcache) whose
// column happens to sit on '"' is refused at service.go:166 for missing Lib,
// skipped by whyNotFast:197 because h.External is true, and mislabelled
// "walked: package name".
func TestZZWhyReviewPackageNameRejectsUnstaleExternalNoLib(t *testing.T) {
	_, ws := whyReviewRepo(t, map[string]string{
		"a.go": "package p\n\nvar _ = Msg\n",
	})
	modcache, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	extFile := filepath.Join(modcache, "x.go")
	if err := os.WriteFile(extFile, []byte("package x\n\nvar Msg = \"hello\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ans := Answer{
		Locs:     []Loc{{Path: extFile, Line: 3, Col: 11}},
		ModCache: modcache,
	}
	ls := &whyReviewLS{
		leg1: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
		leg2: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
	}
	svc := New(ws, ls).(Fast)
	req := Request{
		Kind:   KindDef,
		Pos:    &Pos{Path: "a.go", Line: 3, Col: 9},
		Name:   "Msg",
		Budget: time.Minute,
	}
	res, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil || conf != nil {
		t.Fatalf("LookupFast: conf=%v err=%v", conf != nil, err)
	}
	if got := whyReviewLastNote(res.Notes); got != NoteWalkedOther {
		t.Fatalf("unstale External hit with Lib==\"\" at '\"': last note = %q, want %q (notes=%q)", got, NoteWalkedOther, res.Notes)
	}
}

// BIG: index/lookup/service.go:207-212 (packageName) checks only h.Text[h.Col-1] == '"'.
// A stale hit pointing at '"' in an ordinary string literal (not an import) is
// mislabelled "walked: package name".
func TestZZWhyReviewPackageNameRejectsNonImportQuote(t *testing.T) {
	root, ws := whyReviewRepo(t, map[string]string{
		"a.go": "package p\n\nvar _ = Msg\n",
		"b.go": "package p\n\nvar Msg = \"hello\"\n",
	})
	ans := Answer{Locs: []Loc{{Path: filepath.Join(root, "b.go"), Line: 3, Col: 11}}}
	ls := &whyReviewLS{
		leg1: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
		leg2: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
	}
	svc := New(ws, ls).(Fast)
	req := Request{
		Kind:   KindDef,
		Pos:    &Pos{Path: "a.go", Line: 3, Col: 9},
		Name:   "Msg",
		Budget: time.Minute,
	}
	res, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil || conf != nil {
		t.Fatalf("LookupFast: conf=%v err=%v", conf != nil, err)
	}
	if got := whyReviewLastNote(res.Notes); got != NoteWalkedOther {
		t.Fatalf("stale hit at string literal '\"': last note = %q, want %q (notes=%q)", got, NoteWalkedOther, res.Notes)
	}
}

// BIG: index/lookup/service.go:197 (whyNotFast) guards "several places" with
// `allFresh(res, false) && !res.Hits[0].External` instead of `!allFresh(res, true)`.
// When gopls returns multiple fresh places and any hit is External (external paths
// start with '/' so sortHits places them at Hits[0]), whyNotFast reports
// "walked: other" instead of "walked: several places".
func TestZZWhyReviewSeveralPlacesWithExternalHit(t *testing.T) {
	_, ws := whyReviewRepo(t, map[string]string{
		"a.go": "package p\n\nvar _ = Open\n",
	})
	goroot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pkgDir := filepath.Join(goroot, "src", "os")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(pkgDir, "file_unix.go")
	f2 := filepath.Join(pkgDir, "file_plan9.go")
	for _, f := range []string{f1, f2} {
		if err := os.WriteFile(f, []byte("package os\n\nfunc Open() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ans := Answer{
		Locs: []Loc{
			{Path: f1, Line: 3, Col: 6},
			{Path: f2, Line: 3, Col: 6},
		},
		GoRoot:    goroot,
		GoVersion: "go1.26.0",
	}
	ls := &whyReviewLS{
		leg1: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
		leg2: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
	}
	svc := New(ws, ls).(Fast)
	req := Request{
		Kind:   KindDef,
		Pos:    &Pos{Path: "a.go", Line: 3, Col: 9},
		Name:   "Open",
		Budget: time.Minute,
	}
	res, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil || conf != nil {
		t.Fatalf("LookupFast: conf=%v err=%v", conf != nil, err)
	}
	if len(res.Hits) != 2 {
		t.Fatalf("setup: expected 2 external hits, got %+v", res.Hits)
	}
	if got := whyReviewLastNote(res.Notes); got != NoteWalked+"several places" {
		t.Fatalf("two fresh external hits: last note = %q, want %q (notes=%q)", got, NoteWalked+"several places", res.Notes)
	}
}

// BIG: index/lookup/service.go:154-155 labels every `!last.Unchanged(at.Path)`
// as "walked: file changed". Snapshot.Unchanged returns false whenever at.Path
// is absent from last.Files (such as a gitignored .go file), so every click in
// an unmodified gitignored file falsely reports "walked: file changed" forever.
func TestZZWhyReviewGitignoredFileNotFileChanged(t *testing.T) {
	root, ws := whyReviewRepo(t, map[string]string{
		".gitignore": "gen.go\n",
		"gen.go":     "package p\n\nvar _ = Helper\n",
		"b.go":       "package p\n\nvar Helper = 1\n",
	})
	ans := Answer{Locs: []Loc{{Path: filepath.Join(root, "b.go"), Line: 3, Col: 5}}}
	ls := &whyReviewLS{
		leg1: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
		leg2: func(Loc, *workspace.Snapshot) (Answer, error) { return ans, nil },
	}
	svc := New(ws, ls).(Fast)
	req := Request{
		Kind:   KindDef,
		Pos:    &Pos{Path: "gen.go", Line: 3, Col: 9},
		Name:   "Helper",
		Budget: time.Minute,
	}
	// Nothing on disk changes before or between clicks.
	for attempt := 1; attempt <= 2; attempt++ {
		res, conf, err := svc.LookupFast(context.Background(), req)
		if err != nil || conf != nil {
			t.Fatalf("attempt %d: conf=%v err=%v", attempt, conf != nil, err)
		}
		if got := whyReviewLastNote(res.Notes); got == NoteWalked+"file changed" {
			t.Fatalf("attempt %d: unmodified gitignored file reported %q (notes=%q)", attempt, got, res.Notes)
		}
	}
}

// SMALL: index/lookup/service.go:192-203 (whyNotFast) returns "walked: other"
// instead of "walked: file changed" when the target file changed on disk since
// Last (finish sets h.Fed = FedMoved on !onDisk(rel)).
func TestZZWhyReviewFedMovedTargetSaysFileChanged(t *testing.T) {
	root, ws := whyReviewRepo(t, map[string]string{
		"a.go": "package p\n\nvar _ = Alpha\n",
		"b.go": "package p\n\nvar Alpha = 1\n",
	})
	// Target b.go changes on disk after Last; a.go stays unchanged.
	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte("package p\n\n\nvar Alpha = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ls := &whyReviewLS{
		leg1: func(Loc, *workspace.Snapshot) (Answer, error) {
			return Answer{Locs: []Loc{{Path: filepath.Join(root, "b.go"), Line: 3, Col: 5}}}, nil
		},
		leg2: func(Loc, *workspace.Snapshot) (Answer, error) {
			return Answer{Locs: []Loc{{Path: filepath.Join(root, "b.go"), Line: 4, Col: 5}}}, nil
		},
	}
	svc := New(ws, ls).(Fast)
	req := Request{
		Kind:   KindDef,
		Pos:    &Pos{Path: "a.go", Line: 3, Col: 9},
		Name:   "Alpha",
		Budget: time.Minute,
	}
	res, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil || conf != nil {
		t.Fatalf("LookupFast: conf=%v err=%v", conf != nil, err)
	}
	if got := whyReviewLastNote(res.Notes); got != NoteWalkedOther { // round 3: "file changed" deleted
		t.Fatalf("target changed on disk (FedMoved): last note = %q, want %q (notes=%q)", got, NoteWalkedOther, res.Notes)
	}
}

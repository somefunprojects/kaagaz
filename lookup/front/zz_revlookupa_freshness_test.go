package front

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// rev-lookup-a, R49(3) (narrowed by R49b, b-cut): a stamp said "gopls has
// been sent every change up to batch N". gopls reads every .go file of the package, gitignored or
// not, and over workspace.MaxFile or not; the front's manifest skips both,
// so their changes are never forwarded and never bump Seq. An answer that
// gopls computed against the old text then carries a current stamp.
func TestZZRevLookupAUnlistedGoChangeNotForwarded(t *testing.T) {
	cases := []struct {
		name  string
		setup func(root string) string // returns the file to change later
	}{
		{"gitignored", func(root string) string {
			write(t, filepath.Join(root, ".gitignore"), "gen.go\n")
			p := filepath.Join(root, "gen.go")
			write(t, p, "package a\n")
			return p
		}},
		{"over MaxFile", func(root string) string {
			p := filepath.Join(root, "big.go")
			write(t, p, "package a\n\n/*"+strings.Repeat("x", workspace.MaxFile)+"*/\n")
			return p
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fk := newFake(t)
			root := newRepo(t)
			p := c.setup(root)
			h := newHooked(t, fk.options())
			// b-cut (R49b narrows R49(2,3)): such files are not fed to
			// gopls; the answer must say so (Unfed, the Service's note),
			// never stamp the old text fresh in silence.
			ans := h.answer(t, atCall(root))
			if ans.Unfed < 1 {
				t.Fatalf("%s is never fed to gopls, yet the answer does not say so (Unfed %d)", filepath.Base(p), ans.Unfed)
			}
		})
	}
}

// rev-lookup-a: the same class end to end with real gopls (skipped in
// -short and without gopls). b.go is gitignored; writing a method T.M there
// changes what t.M() in a.go resolves to, but gopls is never told, so it
// keeps answering E.M in a.go, and the service shows that hit fresh.
func TestZZRevLookupAIgnoredFileFreshWrongDef(t *testing.T) {
	bin := realGopls(t)
	root := realTemp(t)
	write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(root, ".gitignore"), "b.go\n")
	write(t, filepath.Join(root, "go.mod"), "module example.com/a\n\ngo 1.21\n")
	const a = "package a\n\ntype E struct{}\n\nfunc (E) M() {}\n\ntype T struct{ E }\n\nfunc use(t T) { t.M() }\n"
	write(t, filepath.Join(root, "a.go"), a)
	write(t, filepath.Join(root, "b.go"), "package a\n")

	h := newHooked(t, Options{Binary: bin})
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	svc := lookup.New(ws, h.Front)
	req := lookup.Request{Kind: lookup.KindDef, Pos: &lookup.Pos{Path: "a.go", Line: 9, Col: 19}, Budget: 20 * time.Second}
	h.answer(t, lookup.Loc{Path: filepath.Join(root, "a.go"), Line: 9, Col: 19})

	write(t, filepath.Join(root, "b.go"), "package a\n\nfunc (T) M() {}\n")
	res, err := svc.Lookup(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) == 0 {
		t.Fatalf("no answer: %+v", res)
	}
	// b-cut (R49b): a fresh-looking E.M is allowed only with the narrowed
	// promise said in the answer.
	said := strings.Contains(strings.Join(res.Notes, "\n"), lookup.NoteUnfed)
	for _, hh := range res.Hits {
		if hh.Path == "a.go" && hh.Line == 5 && !hh.Stale && !res.Stale && !said {
			t.Fatalf("Def of t.M() shows a.go:5 (E.M) fresh; b.go now declares T.M (gopls never told). notes %q", res.Notes)
		}
	}
}

// rev-lookup-a: the front takes an overlay for any path (Open/Change route
// with module=false, no file-type filter) and stamps every overlay of the
// folder into Answer.Overlays. The service compares those with the
// caller's dirty buffers filtered to Go/module files only, so a dirty
// README.md fed to the front (Request.Dirty: "every dirty buffer ... fed
// to the front") makes every gopls answer Stale, with the note "unsaved Go
// text in an open editor buffer".
func TestZZRevLookupANonGoOverlayMakesAllStale(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	write(t, filepath.Join(root, "README.md"), "# a\n")
	fk.set("def.json", defJSON(root, 2, 5))
	h := newHooked(t, fk.options())
	h.answer(t, atCall(root))
	if err := h.Open(filepath.Join(root, "README.md"), 2, "# a, edited\n"); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	svc := lookup.New(ws, h.Front)
	res, err := svc.Lookup(context.Background(), lookup.Request{Kind: lookup.KindDef,
		Pos: &lookup.Pos{Path: "a.go", Line: 5, Col: 9}, Dirty: map[string]int64{"README.md": 2}, Budget: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if res.Fallback != "" || len(res.Hits) != 1 {
		t.Fatalf("want one gopls hit: %+v", res)
	}
	if res.Stale {
		t.Fatalf("a dirty README.md, fed to the front exactly as told, makes the Go answer Stale: notes %q", res.Notes)
	}
}

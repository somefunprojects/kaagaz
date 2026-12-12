package lookup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func pkgWhyReviewRun(t *testing.T, src string, locs []Loc, asked string, limit int) *Result {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put := func(name, body string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("a.go", src)
	put("b.go", "package p\n\nfunc Helper() {}\n")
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
	g := whyLS{root: root, locs: locs}
	req := Request{
		Kind:   KindDef,
		Pos:    &Pos{Path: "a.go", Line: 3, Col: 1},
		Name:   asked,
		Limit:  limit,
		Budget: time.Minute,
	}
	res, conf, err := New(ws, g).(Fast).LookupFast(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if conf != nil {
		t.Fatalf("expected walk-first (conf == nil), got fast answer: notes=%q", res.Notes)
	}
	return res
}

func pkgWhyReviewWalked(notes []string) string {
	var w []string
	for _, n := range notes {
		if strings.HasPrefix(n, NoteWalked) {
			w = append(w, n)
		}
	}
	return strings.Join(w, " | ")
}

// BIG: whyNotFast (index/lookup/service.go:197-199) checks only that every hit
// in res.Hits has h.PkgName == true, without checking that all hits are at one
// location (Path, Line, Col). When gopls returns two different unproved import
// specs, the click walked both because the specs were unproved AND because
// there were several distinct places (even proved fresh, allFresh(res, true)
// would still walk). It must say "walked: other", not "walked: package name".
func TestZZPkgWhyReviewTwoDistinctImportSpecsNotPackageName(t *testing.T) {
	src := "package p\n\nimport (\n\t\"x/go-foo\"\n\t\"y/go-foo\"\n)\n"
	locs := []Loc{specAt(4, 2), specAt(5, 2)}
	res := pkgWhyReviewRun(t, src, locs, "foo", 0)
	if got := pkgWhyReviewWalked(res.Notes); got != NoteWalkedOther {
		t.Fatalf("two distinct unproved import specs: walked note = %q, want %q (notes=%q)", got, NoteWalkedOther, res.Notes)
	}
}

// BIG: whyNotFast (index/lookup/service.go:197-199) inspects only post-cut
// res.Hits and ignores res.Truncated. When gopls returns an unproved import
// spec in a.go alongside a non-import hit in b.go that sorts after it in
// GroupCode and is cut off by cut(hits, r.Limit, ...), whyNotFast sees only
// the kept PkgName hit and falsely reports "walked: package name" instead of
// "walked: other".
func TestZZPkgWhyReviewTruncatedNonPkgHitNotPackageName(t *testing.T) {
	src := "package p\n\nimport \"x/go-foo\"\n"
	bHit := Loc{Path: "b.go", Line: 3, Col: 6}

	t.Run("explicit Limit=1", func(t *testing.T) {
		res := pkgWhyReviewRun(t, src, []Loc{specAt(3, 8), bHit}, "foo", 1)
		if !res.Truncated {
			t.Fatalf("setup: expected res.Truncated=true, got false (hits=%+v)", res.Hits)
		}
		if got := pkgWhyReviewWalked(res.Notes); got != NoteWalkedOther {
			t.Fatalf("truncated non-PkgName hit (Limit=1): walked note = %q, want %q (notes=%q)", got, NoteWalkedOther, res.Notes)
		}
	})

	t.Run("default Limit=0 past DefaultLimit", func(t *testing.T) {
		locs := make([]Loc, 0, index.DefaultLimit+1)
		for range index.DefaultLimit {
			locs = append(locs, specAt(3, 8))
		}
		locs = append(locs, bHit)
		res := pkgWhyReviewRun(t, src, locs, "foo", 0)
		if !res.Truncated {
			t.Fatalf("setup: expected res.Truncated=true, got false (len(hits)=%d)", len(res.Hits))
		}
		if got := pkgWhyReviewWalked(res.Notes); got != NoteWalkedOther {
			t.Fatalf("truncated non-PkgName hit (Limit=0): walked note = %q, want %q (notes=%q)", got, NoteWalkedOther, res.Notes)
		}
	})
}

// BIG: importSpec (index/lookup/finish.go:271-272) returns
// `!fresh && (s.Name == nil || word == "." || word == "_" || !ascii || directive)`.
// For an explicit alias whose name differs from asked (e.g. `b "y/foo"` when
// asked is "a"), the spec is another alias's spec and would not be proved even
// in plain ASCII with no line directives (zz_pkgname_why_test.go's
// "another alias's spec" expects "walked: other"). Yet if the file contains a
// line directive (even in a string literal) or the spec has a non-ASCII prefix,
// `!ascii || directive` flips PkgName to true and LookupFast falsely reports
// "walked: package name".
func TestZZPkgWhyReviewAnotherAliasWithDirectiveOrNonASCII(t *testing.T) {
	cases := []struct {
		name string
		src  string
		loc  Loc
	}{
		{
			name: "line directive in file",
			src:  "package p\n\n//line x.go:1\nimport (\n\ta \"x/foo\"\n\tb \"y/foo\"\n)\n",
			loc:  specAt(6, 2),
		},
		{
			name: "directive text in string literal",
			src:  "package p\n\nimport (\n\ta \"x/foo\"\n\tb \"y/foo\"\n)\n\nvar s = \"//line x.go:1\"\n",
			loc:  specAt(5, 2),
		},
		{
			name: "non-ASCII prefix before other alias",
			src:  "package p\n\nimport (\n\ta \"x/foo\"\n\t/* é */ b \"y/foo\"\n)\n",
			loc:  specAt(5, 10),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := pkgWhyReviewRun(t, c.src, []Loc{c.loc}, "a", 0)
			if got := pkgWhyReviewWalked(res.Notes); got != NoteWalkedOther {
				t.Fatalf("%s: walked note = %q, want %q (notes=%q)", c.name, got, NoteWalkedOther, res.Notes)
			}
		})
	}
}

package serve

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/ui"
)

// TestZZPkgReviewDifferentialImportForms compares the walk-first answer
// (DefAt) against the fast path (AtFast) with real gopls across import forms,
// non-qualifier names matching an import, CRLF, BOM, and non-ASCII prefixes.
func TestZZPkgReviewDifferentialImportForms(t *testing.T) {
	aGo := strings.Join([]string{
		"package p",                           // 1
		"",                                    // 2
		"import (",                            // 3
		"\t\"fmt\"",                           // 4
		"\t\"example.com/p/x/types\"",         // 5
		"\tv1 \"example.com/p/api/v1\"",       // 6
		"\tmyt \"example.com/p/y/types\"",     // 7
		"\ta \"example.com/p/p1/foo\"",        // 8
		"\tb \"example.com/p/p2/foo\"",        // 9
		"\t`example.com/p/raw/rawpkg`",        // 10
		"\t/* é */ \"example.com/p/na1/na1\"", // 11
		"\t/* 😀 */ \"example.com/p/na2/na2\"", // 12
		"\t\"example.com/p/bar/v2\"",          // 13
		"\t\"example.com/p/ver/v2\"",          // 14
		"\t\"example.com/p/go-foo\"",          // 15
		"\t\"example.com/p/yaml.v3\"",         // 16
		"\t\"example.com/p/mismatch\"",        // 17
		"\t. \"example.com/p/dotpkg\"",        // 18
		")",                                   // 19
		"",                                    // 20
		"var (",                               // 21
		"\t_ = fmt.Sprint",                    // 22
		"\t_ types.UID",                       // 23
		"\t_ v1.Pod",                          // 24
		"\t_ myt.UID2",                        // 25
		"\t_ a.A",                             // 26
		"\t_ b.B",                             // 27
		"\t_ rawpkg.R",                        // 28
		"\t_ na1.N1",                          // 29
		"\t_ na2.N2",                          // 30
		"\t_ bar.BarT",                        // 31
		"\t_ v2.VerT",                         // 32
		"\t_ foo.GoFooT",                      // 33
		"\t_ yaml.YamlT",                      // 34
		"\t_ realname.MisT",                   // 35
		"\t_ DotSym",                          // 36
		")",                                   // 37
		"",                                    // 38
		"type S1 struct{ types int }",         // 39
		"type S2 struct{}",                    // 40
		"func (S2) types() {}",                // 41
		"func use(s1 S1, s2 S2) {",            // 42
		"\t_ = s1.types",                      // 43
		"\ts2.types()",                        // 44
		"\ttypes := 1",                        // 45
		"\t_ = types",                         // 46
		"}",                                   // 47
		"",
	}, "\n")

	crlfGo := strings.Join([]string{
		"package p",
		"",
		"import \"example.com/p/x/types\"",
		"",
		"var _ types.UID",
		"",
	}, "\r\n")

	bomLine3Go := "\xef\xbb\xbfpackage p\n\nimport \"example.com/p/x/types\"\n\nvar _ types.UID\n"
	bomLine1Go := "\xef\xbb\xbfpackage p; import \"example.com/p/x/types\"; var _ types.UID\n"

	r := newFastRepo(t, map[string]string{
		"go.mod":          afMod,
		"a.go":            aGo,
		"crlf.go":         crlfGo,
		"bom3.go":         bomLine3Go,
		"bom1.go":         bomLine1Go,
		"x/types/t.go":    "package types\ntype UID string\n",
		"api/v1/t.go":     "package v1\ntype Pod struct{}\n",
		"y/types/t.go":    "package types\ntype UID2 string\n",
		"p1/foo/t.go":     "package foo\ntype A int\n",
		"p2/foo/t.go":     "package foo\ntype B int\n",
		"raw/rawpkg/t.go": "package rawpkg\ntype R int\n",
		"na1/na1/t.go":    "package na1\ntype N1 int\n",
		"na2/na2/t.go":    "package na2\ntype N2 int\n",
		"bar/v2/t.go":     "package bar\ntype BarT int\n",
		"ver/v2/t.go":     "package v2\ntype VerT int\n",
		"go-foo/t.go":     "package foo\ntype GoFooT int\n",
		"yaml.v3/t.go":    "package yaml\ntype YamlT int\n",
		"mismatch/t.go":   "package realname\ntype MisT int\n",
		"dotpkg/t.go":     "package dotpkg\ntype DotSym int\n",
	})
	r.warm("a.go", 23, 10, "UID", "x/types/t.go:2")

	cases := []struct {
		label      string
		file       string
		line, col  int
		name       string
		wantFast   bool
		wantStale  bool
		wantTarget string // path:line prefix
	}{
		{"unaliased stdlib fmt", "a.go", 22, 6, "fmt", true, false, "a.go:4:"},
		{"unaliased local types", "a.go", 23, 4, "types", true, false, "a.go:5:"},
		{"alias == pkg name v1", "a.go", 24, 4, "v1", true, false, "a.go:6:"},
		{"alias != pkg name myt", "a.go", 25, 4, "myt", true, false, "a.go:7:"},
		{"two imports same last elem a", "a.go", 26, 4, "a", true, false, "a.go:8:"},
		{"two imports same last elem b", "a.go", 27, 4, "b", true, false, "a.go:9:"},
		{"raw string import", "a.go", 28, 4, "rawpkg", true, false, "a.go:10:"},
		{"non-ASCII 2-byte prefix walks", "a.go", 29, 4, "na1", false, true, "a.go:11:"},
		{"non-ASCII 4-byte prefix walks", "a.go", 30, 4, "na2", false, true, "a.go:12:"},
		{"/v2 pkg bar walks", "a.go", 31, 4, "bar", false, true, "a.go:13:"},
		{"/v2 pkg v2 walks", "a.go", 32, 4, "v2", false, true, "a.go:14:"},
		{"go-foo walks", "a.go", 33, 4, "foo", false, true, "a.go:15:"},
		{"yaml.v3 walks", "a.go", 34, 4, "yaml", false, true, "a.go:16:"},
		{"mismatched pkg name walks", "a.go", 35, 4, "realname", false, true, "a.go:17:"},
		{"dot import symbol", "a.go", 36, 4, "DotSym", true, false, "dotpkg/t.go:2:"},
		{"field named types", "a.go", 43, 9, "types", true, false, "a.go:39:"},
		{"method named types", "a.go", 44, 5, "types", true, false, "a.go:41:"},
		{"local named types", "a.go", 46, 6, "types", true, false, "a.go:45:"},
		{"CRLF unaliased", "crlf.go", 5, 7, "types", true, false, "crlf.go:3:"},
		{"BOM on line 1 import on line 3", "bom3.go", 5, 7, "types", true, false, "bom3.go:3:"},
		{"BOM on line 1 import on line 1 walks", "bom1.go", 1, 56, "types", false, true, "bom1.go:1:"},
	}

	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			fastRes, conf := r.fast(c.file, c.line, c.col, c.name)
			if conf != nil {
				if _, same, err := conf(context.Background()); err != nil || !same {
					t.Fatalf("confirm failed: same=%v err=%v", same, err)
				}
			}
			walkRes := r.today(c.file, c.line, c.col, c.name)

			fastHits := hitList(fastRes)
			walkHits := hitList(walkRes)
			if fastHits != walkHits {
				t.Fatalf("differential mismatch: fast=%q walk=%q (fast notes=%q, walk notes=%q)",
					fastHits, walkHits, fastRes.Notes, walkRes.Notes)
			}
			if !strings.HasPrefix(fastHits, c.wantTarget) {
				t.Fatalf("target mismatch: got %q, want prefix %q (notes=%q)", fastHits, c.wantTarget, fastRes.Notes)
			}
			if (conf != nil) != c.wantFast {
				t.Fatalf("fast=%v, want %v (hits=%q notes=%q)", conf != nil, c.wantFast, fastHits, fastRes.Notes)
			}
			if fastRes.Stale != c.wantStale {
				t.Fatalf("Stale=%v, want %v (hits=%q notes=%q)", fastRes.Stale, c.wantStale, fastHits, fastRes.Notes)
			}
			if !c.wantStale {
				for _, n := range fastRes.Notes {
					if strings.Contains(n, "not proved fresh") {
						t.Fatalf("unexpected stale note on fresh answer: %q", fastRes.Notes)
					}
				}
			}
		})
	}
}

// TestZZPkgReviewRealGoplsEmbeddedFiles checks that //go:embed positions
// (local non-External unconverted hits) still walk and stay Stale with real gopls.
func TestZZPkgReviewRealGoplsEmbeddedFiles(t *testing.T) {
	aGo := strings.Join([]string{
		"package p",
		"",
		"import _ \"embed\"",
		"",
		"//go:embed data.txt",
		"var data string",
		"",
		"//go:embed sub.go",
		"var sub string",
		"",
		"//go:embed a.go",
		"var self string",
		"",
		"func helper() {}",
		"var _ = helper",
		"",
	}, "\n")
	r := newFastRepo(t, map[string]string{
		"go.mod":   afMod,
		"a.go":     aGo,
		"data.txt": "hello\n",
		"sub.go":   "package p\n",
	})
	r.warm("a.go", 15, 9, "helper", "a.go:14")

	for _, c := range []struct {
		label string
		line  int
		col   int
		name  string
		want  string
	}{
		{"embed data.txt", 5, 12, "data", "data.txt:1:1 stale unconverted"},
		{"embed sub.go", 8, 12, "sub", "sub.go:1:1 stale unconverted"},
		{"embed self a.go", 11, 12, "a", "a.go:1:1 stale unconverted"},
	} {
		t.Run(c.label, func(t *testing.T) {
			v, conf := r.fast("a.go", c.line, c.col, c.name)
			got := hitList(v)
			if conf != nil {
				t.Fatalf("embedded file took fast path: hits=%q notes=%q", got, v.Notes)
			}
			if !v.Stale || got != c.want {
				t.Fatalf("got %q (Stale=%v notes=%q), want %q Stale=true", got, v.Stale, v.Notes, c.want)
			}
		})
	}
}

// TestZZPkgReviewRealGoplsLineDirectiveFalseFreshV2 reproduces the //line bug
// end-to-end with real gopls: a valid compiling file where //line a.go:5:1
// shifts "example.com/p/real/types" (package realtypes) to adjusted line 5,
// colliding with physical line 5 ("example.com/p/other/v2", package types).
// Clicking types in types.B resolves to physical line 5:2 (the /v2 import),
// which MUST walk and stay Stale, yet importOf falsely proves it fresh and
// LookupFast takes the fast path.
func TestZZPkgReviewRealGoplsLineDirectiveFalseFreshV2(t *testing.T) {
	aGo := strings.Join([]string{
		"package p",                      // 1
		"import (",                       // 2
		"//line a.go:5:1",                // 3
		"\t\"example.com/p/real/types\"", // 4 (adjusted line 5, col 2!)
		"\t\"example.com/p/other/v2\"",   // 5 (physical line 5, col 2!)
		")",                              // 6
		"var _ realtypes.A",              // 7
		"var _ types.B",                  // 8
		"",
	}, "\n")
	r := newFastRepo(t, map[string]string{
		"go.mod":          afMod,
		"a.go":            aGo,
		"real/types/t.go": "package realtypes\ntype A int\n",
		"other/v2/t.go":   "package types\ntype B int\n",
	})
	r.warm("a.go", 7, 17, "A", "real/types/t.go:2")

	v, conf := r.fast("a.go", 8, 7, "types")
	got := hitList(v)
	if conf != nil || !v.Stale {
		t.Fatalf("/v2 import falsely proved fresh via //line with real gopls: fast=%v Stale=%v hits=%q notes=%q",
			conf != nil, v.Stale, got, v.Notes)
	}
}

// TestZZPkgReviewRealGoplsLineDirectiveSelfEmbed reproduces the //line bug
// end-to-end with real gopls on a //go:embed a.go self-embed: gopls returns
// a.go:1:1 unconverted, and //line a.go:1:1 before "example.com/p/x/a" at
// column 1 makes importOf falsely prove a.go:1:1 fresh and take the fast path.
func TestZZPkgReviewRealGoplsLineDirectiveSelfEmbed(t *testing.T) {
	aGo := strings.Join([]string{
		"package p",             // 1
		"import (",              // 2
		"_ \"embed\"",           // 3
		"//line a.go:1:1",       // 4
		"\"example.com/p/x/a\"", // 5 (adjusted line 1, col 1!)
		")",                     // 6
		"var _ a.T",             // 7
		"//go:embed a.go",       // 8
		"var self string",       // 9
		"",
	}, "\n")
	r := newFastRepo(t, map[string]string{
		"go.mod":   afMod,
		"a.go":     aGo,
		"x/a/t.go": "package a\ntype T int\n",
	})
	r.warm("a.go", 7, 9, "T", "x/a/t.go:2")

	v, conf := r.fast("a.go", 8, 12, "a")
	got := hitList(v)
	if conf != nil || !v.Stale {
		t.Fatalf("//go:embed a.go at a.go:1:1 falsely proved fresh via //line with real gopls: fast=%v Stale=%v hits=%q notes=%q",
			conf != nil, v.Stale, got, v.Notes)
	}
}

// TestZZPkgReviewRealGoplsLineDirectivePanic reproduces the runtime panic in
// importOf end-to-end with real gopls on a valid compiling Go file.
func TestZZPkgReviewRealGoplsLineDirectivePanic(t *testing.T) {
	pad := "/*" + strings.Repeat(" ", 195) + "*/" // 199 bytes -> next char at col 200
	aGo := strings.Join([]string{
		"package p", // 1
		"import (",  // 2
		"/*line :5:200*/\"example.com/p/real/types\"", // 3 (offset 34, adjusted line 5, col 200!)
		"//line :4:1",                      // 4
		pad + "\"example.com/p/other/v2\"", // 5 (physical line 5, col 200!)
		")",                                // 6
		"var _ realtypes.A",                // 7
		"var _ types.B",                    // 8
		"",
	}, "\n")
	r := newFastRepo(t, map[string]string{
		"go.mod":          afMod,
		"a.go":            aGo,
		"real/types/t.go": "package realtypes\ntype A int\n",
		"other/v2/t.go":   "package types\ntype B int\n",
	})
	r.warm("a.go", 7, 17, "A", "real/types/t.go:2")

	v, conf, err := r.f.AtFast(context.Background(), "a.go", 8, 7, "types")
	if err != nil {
		t.Fatalf("AtFast failed (likely panic in importOf): %v", err)
	}
	if conf != nil || !v.Stale {
		t.Fatalf("want walk-first Stale on /v2 import; got fast=%v Stale=%v hits=%q", conf != nil, v.Stale, hitList(v))
	}
}

// TestZZPkgReviewRealGoplsDirtyAndDiskChange checks that an unsaved buffer
// (either the asked file or a sibling Go file) and a disk change between walk
// and click all force the walk path for package qualifiers.
func TestZZPkgReviewRealGoplsDirtyAndDiskChange(t *testing.T) {
	r := newPkgRepo(t)
	r.put("b.go", "package p\n\nvar B = 1\n")
	var unsaved []ui.Unsaved
	f := &feed{bufs: func() []ui.Unsaved { return unsaved }, ov: r.h, mode: r.h.ModeNow, root: r.root}
	r.l = lookupwire.NewFedTracked(offGate{lookup.New(r.ws, r.h), r.h}, &lookupwire.FedTracker{}, f.update)
	r.f = r.l.(lookupwire.Fast)
	r.warm("a.go", 9, 13, "UID", "x/types/uid.go:3")

	// 1. Sibling file b.go unsaved: must walk (asIs refuses with overlay open).
	unsaved = []ui.Unsaved{{Path: "b.go", Text: snap("package p\n\nvar B = 2\n")}}
	if v, conf := r.fast("a.go", 9, 7, "types"); conf != nil {
		t.Fatalf("dirty sibling b.go took fast path: hits=%q notes=%q", hitList(v), v.Notes)
	}

	// 2. Asked file a.go unsaved: must walk and stay Stale.
	unsaved = []ui.Unsaved{{Path: "a.go", Text: snap(pkgA + "// edit\n")}}
	if v, conf := r.fast("a.go", 9, 7, "types"); conf != nil || !v.Stale {
		t.Fatalf("dirty asked a.go took fast path or cleared Stale: fast=%v Stale=%v hits=%q notes=%q",
			conf != nil, v.Stale, hitList(v), v.Notes)
	}

	// Clear overlays and re-warm so a.go is fast again.
	unsaved = nil
	r.warm("a.go", 9, 13, "UID", "x/types/uid.go:3")
	if v, conf := r.fast("a.go", 9, 7, "types"); conf == nil {
		t.Fatalf("clean a.go did not take fast path after re-warm: hits=%q notes=%q", hitList(v), v.Notes)
	} else if _, same, err := conf(context.Background()); err != nil || !same {
		t.Fatalf("confirm failed: same=%v err=%v", same, err)
	}

	// 3. Disk change to a.go between walk and click: must walk first and land on the new line.
	r.put("a.go", "\n"+pkgA)
	v, conf := r.fast("a.go", 10, 7, "types")
	if conf != nil {
		t.Fatalf("disk-modified a.go took fast path: hits=%q notes=%q", hitList(v), v.Notes)
	}
	if got := hitList(v); got != "a.go:6:2 unconverted" {
		t.Fatalf("disk-modified a.go landed at %q, want a.go:6:2 unconverted", got)
	}
}

// TestZZPkgReviewRealGoplsClickOnImportAndRefs verifies clicking directly on
// an import path or alias (differential fast vs walk) and verifies Refs on a
// package qualifier keeps the import spec hit Stale as before.
func TestZZPkgReviewRealGoplsClickOnImportAndRefs(t *testing.T) {
	r := newPkgRepo(t)
	r.warm("a.go", 9, 13, "UID", "x/types/uid.go:3")

	// Clicking directly on the import path string or alias: fast and walk must match.
	for _, q := range []struct {
		label     string
		line, col int
		name      string
	}{
		{"click on import path string types", 5, 21, "types"},
		{"click on import alias v1", 6, 2, "v1"},
	} {
		t.Run(q.label, func(t *testing.T) {
			fastRes, conf := r.fast("a.go", q.line, q.col, q.name)
			if conf != nil {
				if _, same, err := conf(context.Background()); err != nil || !same {
					t.Fatalf("confirm failed: same=%v err=%v", same, err)
				}
			}
			walkRes := r.today("a.go", q.line, q.col, q.name)
			if hitList(fastRes) != hitList(walkRes) || fastRes.Fallback != walkRes.Fallback {
				t.Fatalf("mismatch: fast=(%q, fallback=%q) walk=(%q, fallback=%q)",
					hitList(fastRes), fastRes.Fallback, hitList(walkRes), walkRes.Fallback)
			}
			t.Logf("%s -> fast=%v hits=%q fallback=%q notes=%q", q.label, conf != nil, hitList(fastRes), fastRes.Fallback, fastRes.Notes)
		})
	}

	// Refs on package qualifier types: must NOT clear Stale on unconverted import spec.
	refs, err := r.l.At(context.Background(), lookup.KindRefs, "a.go", 9, 7, "types")
	if err != nil {
		t.Fatal(err)
	}
	sawImport := false
	for _, g := range refs.Groups {
		for _, h := range g.Hits {
			if h.Path == "a.go" && h.Line == 5 {
				sawImport = true
				if h.ColsUnconverted && !h.Stale {
					t.Fatalf("KindRefs cleared Stale on unconverted import hit: %+v", h)
				}
			}
		}
	}
	if !sawImport {
		t.Logf("KindRefs hits on types: %q (notes=%q)", hitList(refs), refs.Notes)
	}
}

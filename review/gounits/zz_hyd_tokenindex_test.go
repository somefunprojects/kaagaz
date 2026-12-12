package gounits

import (
	"bytes"
	"fmt"
	"go/token"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// Verbatim oracle functions from commit 2c597739 (before the per-side index).

func hydOracleToolComments(s *Side, keys []string) []toolComment {
	type tok struct {
		off, end int
		t        token.Token
		lit      string
	}
	var all []tok
	eachToken(s.Src, true, func(off int, t token.Token, lit string) {
		if t == token.SEMICOLON && lit == "\n" {
			return
		}
		end := off + len(lit)
		if lit == "" {
			end = off + len(t.String())
		}
		all = append(all, tok{off, min(end, len(s.Src)), t, lit})
	})
	breaks := func(from, to int) int {
		if from > to {
			return 0
		}
		return min(2, bytes.Count(s.Src[from:to], []byte("\n")))
	}
	next := func(i int) int {
		for i++; i < len(all) && all[i].t == token.COMMENT; i++ {
		}
		return i
	}
	isC := func(i int) bool { return i < len(all) && all[i].t == token.STRING && all[i].lit == `"C"` }
	var out []toolComment
	for i, c := range all {
		if c.t != token.COMMENT {
			continue
		}
		if d := s.lineDecl[lineOf(s.Text, c.off)]; !slices.Contains(keys, s.Decls[d].Key) {
			continue
		}
		j := next(i)
		preamble := j < len(all) && (all[j].t == token.IMPORT && isC(j+1) || isC(j))
		if !preamble && !IsToolComment(c.lit) {
			continue
		}
		prevEnd, nextOff := 0, len(s.Src)
		if i > 0 {
			prevEnd = all[i-1].end
		}
		if i+1 < len(all) {
			nextOff = all[i+1].off
		}
		out = append(out, toolComment{strings.TrimSuffix(c.lit, "\r"), breaks(prevEnd, c.off), breaks(c.end, nextOff)})
	}
	return out
}

func hydOracleToolCommentChange(a *Analysis, keys []string) string {
	var o, n []toolComment
	if a.Old != nil {
		o = hydOracleToolComments(a.Old, keys)
	}
	if a.New != nil {
		n = hydOracleToolComments(a.New, keys)
	}
	if slices.Equal(o, n) {
		return ""
	}
	for i := 0; i < max(len(o), len(n)); i++ {
		switch {
		case i >= len(o):
			return "added " + firstLine(n[i].text)
		case i >= len(n):
			return "removed " + firstLine(o[i].text)
		case o[i].text != n[i].text:
			return firstLine(o[i].text) + " → " + firstLine(n[i].text)
		case o[i] != n[i]:
			return fmt.Sprintf("%s moved (line breaks around it %d,%d → %d,%d)", firstLine(o[i].text), o[i].before, o[i].after, n[i].before, n[i].after)
		}
	}
	return ""
}

func hydOracleByKey(s *Side, k string) *Decl {
	if s == nil {
		return nil
	}
	for i := range s.Decls {
		if s.Decls[i].Key == k {
			return &s.Decls[i]
		}
	}
	return nil
}

func hydOraclePairRepeated(old, new *Side) {
	base := func(k string) string { b, _, _ := strings.Cut(k, "#"); return b }
	type group struct{ o, n []int }
	groups := map[string]*group{}
	var order []string
	for i, d := range old.Decls {
		b := base(d.Key)
		if groups[b] == nil {
			groups[b] = &group{}
			order = append(order, b)
		}
		groups[b].o = append(groups[b].o, i)
	}
	for i, d := range new.Decls {
		b := base(d.Key)
		if groups[b] == nil {
			groups[b] = &group{}
			order = append(order, b)
		}
		groups[b].n = append(groups[b].n, i)
	}
	text := func(s *Side, i int, comments bool) string {
		r := s.Decls[i].Region
		return tokens(s.Src[s.Text.LineStart(r.Start):s.Text.LineStart(r.End)], comments)
	}
	for _, b := range order {
		g := groups[b]
		if len(g.o) < 2 && len(g.n) < 2 {
			continue
		}
		pairOf := make(map[int]int)
		used := map[int]bool{}
		for _, comments := range []bool{true, false} {
			for _, oi := range g.o {
				if used[oi] {
					continue
				}
				ot := text(old, oi, comments)
				for _, ni := range g.n {
					if _, done := pairOf[ni]; !done && text(new, ni, comments) == ot {
						pairOf[ni], used[oi] = oi, true
						break
					}
				}
			}
		}
		var lo, ln []int
		for _, oi := range g.o {
			if !used[oi] {
				lo = append(lo, oi)
			}
		}
		for _, ni := range g.n {
			if _, done := pairOf[ni]; !done {
				ln = append(ln, ni)
			}
		}
		for k := 0; k < len(lo) && k < len(ln); k++ {
			pairOf[ln[k]] = lo[k]
		}
		extra := 0
		for _, ni := range g.n {
			if oi, ok := pairOf[ni]; ok {
				new.Decls[ni].Key = old.Decls[oi].Key
			} else {
				extra++
				new.Decls[ni].Key = fmt.Sprintf("%s#new%d", b, extra)
			}
		}
	}
}

func hydVerifyPair(t *testing.T, name, path, oldSrc, newSrc string, r *rand.Rand) {
	t.Helper()
	fc := fileChange(t, path, oldSrc, newSrc)
	nf := splitFile(fc)
	a := Analyze(nf)
	if a == nil || a.Problem != "" {
		if a != nil {
			for _, c := range nf.Changes {
				if u := a.Unit(c.Hunks, false); !reflect.DeepEqual(u, Unit{}) {
					t.Errorf("%s: unparseable/problem analysis returned non-empty Unit %+v", name, u)
				}
			}
		}
		return
	}

	// Check pairRepeated matches oracle.
	if a.Old != nil && a.New != nil {
		o, err1 := parse(nf.Old.Data)
		n, err2 := parse(nf.New.Data)
		if err1 != nil || err2 != nil {
			t.Fatalf("%s: reparse failed: %v / %v", name, err1, err2)
		}
		hydOraclePairRepeated(o, n)
		if got, want := declKeys(a.New), declKeys(n); !slices.Equal(got, want) {
			t.Errorf("%s: pairRepeated mismatch\n got: %q\nwant: %q", name, got, want)
		}
	}

	// Check every unit's signals and tool comments against oracle.
	test := strings.HasSuffix(path, "_test.go")
	for _, idxs := range nf.Units {
		var hunks []diffcore.Hunk
		for _, idx := range idxs {
			if nf.Changes[idx].Kind == changeset.KindHunk {
				hunks = append(hunks, nf.Changes[idx].Hunks...)
			}
		}
		u := a.Unit(hunks, test)
		wantTool := hydOracleToolCommentChange(a, u.Decls)
		gotTool := ""
		for _, sig := range u.Signals {
			if sig.Signal == SigToolComment {
				gotTool = sig.Evidence
			}
		}
		if gotTool != wantTool {
			t.Errorf("%s: unit %q tool comment = %q, oracle = %q", name, u.Decls, gotTool, wantTool)
		}
		// Verify byKey matches oracle for every key in unit.
		for _, k := range u.Decls {
			if a.Old != nil {
				if got, want := a.Old.index().keyDecls[k], []int(nil); len(got) > 0 {
					_ = want
				}
				var gotDecl *Decl
				if ds := a.Old.index().keyDecls[k]; len(ds) > 0 {
					gotDecl = &a.Old.Decls[ds[0]]
				}
				if wantDecl := hydOracleByKey(a.Old, k); !reflect.DeepEqual(gotDecl, wantDecl) {
					t.Errorf("%s: Old byKey(%q) = %+v, oracle = %+v", name, k, gotDecl, wantDecl)
				}
			}
			if a.New != nil {
				var gotDecl *Decl
				if ds := a.New.index().keyDecls[k]; len(ds) > 0 {
					gotDecl = &a.New.Decls[ds[0]]
				}
				if wantDecl := hydOracleByKey(a.New, k); !reflect.DeepEqual(gotDecl, wantDecl) {
					t.Errorf("%s: New byKey(%q) = %+v, oracle = %+v", name, k, gotDecl, wantDecl)
				}
			}
		}
	}

	// Check toolComments and toolCommentChange for individual, reversed, duplicated, and random key sets.
	allKeys := append(declKeys(a.Old), declKeys(a.New)...)
	allKeys = append(allKeys, "missing key")
	revKeys := slices.Clone(allKeys)
	slices.Reverse(revKeys)
	keySets := [][]string{nil, {}, allKeys, revKeys}
	for _, k := range allKeys {
		keySets = append(keySets, []string{k}, []string{k, k})
	}
	for range 15 {
		var ks []string
		for _, k := range allKeys {
			if r.IntN(2) == 0 {
				ks = append(ks, k)
			}
		}
		r.Shuffle(len(ks), func(i, j int) { ks[i], ks[j] = ks[j], ks[i] })
		keySets = append(keySets, ks)
	}
	for _, ks := range keySets {
		for _, s := range []*Side{a.Old, a.New} {
			if s == nil {
				continue
			}
			if got, want := s.toolComments(ks), hydOracleToolComments(s, ks); !slices.Equal(got, want) {
				t.Errorf("%s: toolComments(%q) mismatch\n got: %+v\nwant: %+v", name, ks, got, want)
			}
		}
		if got, want := a.toolCommentChange(ks), hydOracleToolCommentChange(a, ks); got != want {
			t.Errorf("%s: toolCommentChange(%q) = %q, oracle = %q", name, ks, got, want)
		}
	}
}

func TestHydEdgeCasesMatchesOracle(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 22))
	cases := []struct {
		name     string
		old, new string
	}{
		// Comment at very start of file (with and without blank line, block comment).
		{
			"start_comment_no_nl_between",
			"//go:build linux\npackage p\nfunc A() {}\n",
			"//go:build darwin\npackage p\nfunc A() {}\n",
		},
		{
			"start_block_line_directive",
			"/*line a.go:1*/package p\nfunc A() {}\n",
			"/*line b.go:1*/package p\nfunc A() {}\n",
		},
		// Comment at very end of file, with and without trailing newline.
		{
			"end_comment_no_final_nl",
			"package p\nfunc A() {}\n//go:generate foo",
			"package p\nfunc A() {}\n//go:generate bar",
		},
		{
			"end_comment_crlf_no_final_nl",
			"package p\r\nfunc A() {}\r\n//nolint\r",
			"package p\r\nfunc A() {}\r\n//nolint",
		},
		{
			"end_block_comment_no_nl",
			"package p\nfunc A() {}\n/*line x.go:9*/",
			"package p\nfunc A() {}\n/*line y.go:9*/",
		},
		// Comments between declarations (with blank line vs without).
		{
			"between_decls_blank_line",
			"package p\n\nfunc A() {}\n\n//go:generate x\n\nfunc B() {}\n",
			"package p\n\nfunc A() {}\n\n//go:generate x\nfunc B() {}\n",
		},
		{
			"multiline_block_comment_spanning_decls",
			"package p\n\nfunc A() {}\n\n/*line a.go:1\n*/\nfunc B() {}\n",
			"package p\n\nfunc A() {}\n\n/*line b.go:1\n*/\nfunc B() {}\n",
		},
		// Hunk starting or ending in the middle of a comment run.
		{
			"hunk_mid_comment_run_before_func",
			"package p\n\n// line 1\n//go:generate a\n// line 3\n//nolint\n// line 5\nfunc A() {\n\tx := 1\n\t_ = x\n}\n",
			"package p\n\n// line 1\n//go:generate b\n// line 3\n//nolint\n// line 5\nfunc A() {\n\tx := 1\n\t_ = x\n}\n",
		},
		{
			"hunk_mid_cgo_preamble_run",
			"package p\n\n// #define A 1\n// #define B 2\n// #define C 3\nimport \"C\"\n\nfunc F() {}\n",
			"package p\n\n// #define A 1\n// #define B 99\n// #define C 3\nimport \"C\"\n\nfunc F() {}\n",
		},
		// Repeated keys: func init, var _, import blocks.
		{
			"repeated_init_and_blank_var",
			"package p\n\nimport \"fmt\"\nimport \"os\"\n\nvar _ = fmt.Sprint\nvar _ = os.Getenv //nolint\n\nfunc init() {}\nfunc init() { _ = 1 } //go:noinline\n",
			"package p\n\nimport \"os\"\nimport \"fmt\"\n\nvar _ = os.Getenv\nvar _ = fmt.Sprint //nolint\n\nfunc init() { _ = 1 } //go:noinline\nfunc init() { _ = 2 }\n",
		},
		// Mixed CRLF / LF and missing final newline.
		{
			"mixed_crlf_lf_missing_nl",
			"package p\r\n\n//go:build linux\r\n\r\nfunc A() int { return 1 }\r\n//nolint",
			"package p\n\r\n//go:build linux\n\nfunc A() int { return 2 }\n//nolint\r\n",
		},
		// Empty file and whitespace-only.
		{
			"empty_to_valid",
			"",
			"//go:build linux\npackage p\n",
		},
		{
			"valid_to_empty",
			"//go:build linux\npackage p\n",
			"",
		},
		{
			"whitespace_only",
			"   \r\n\t\n",
			"",
		},
		// Parse errors (syntax error, unclosed block comment, illegal bytes).
		{
			"parse_error_unclosed_brace",
			"package p\nfunc A() {}\n",
			"package p\nfunc A() {\n//go:generate x\n",
		},
		{
			"parse_error_unclosed_comment",
			"package p\nfunc A() {}\n",
			"package p\n/* unclosed //go:generate x\n",
		},
		{
			"parse_error_illegal_utf8",
			"package p\nfunc A() {}\n",
			"package p\n\xff\xfe//go:generate x\n",
		},
		// Non-ASCII identifiers and comments.
		{
			"non_ascii_idents_and_comments",
			"package p\n\n//go:generate echo café\nfunc Café() string { return \"naïve\" }\n\n//nolint:revive // résumé\nfunc Résumé() {}\n",
			"package p\n\n//go:generate echo thé\nfunc Café() string { return \"naïve\" }\n\n//nolint:revive // résumé\nfunc Résumé() {}\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hydVerifyPair(t, tc.name, "p/x.go", tc.old, tc.new, r)
			hydVerifyPair(t, tc.name+"_test", "p/x_test.go", tc.old, tc.new, r)
		})
	}
}

func TestHydRandomProgramsMatchesOracle(t *testing.T) {
	r := rand.New(rand.NewPCG(42, 99))
	snippets := []string{
		"//go:build linux\n",
		"// +build !windows\n",
		"//go:generate stringer -type=T\n",
		"//nolint:errcheck\n",
		"// #nosec G101\n",
		"//lint:ignore U1000 keep\n",
		"//export Exported\n",
		"//line gen.go:10\n",
		"/*line gen.go:20*/\n",
		"// Code generated by tool. DO NOT EDIT.\n",
		"// regular comment\n",
		"// café non-ascii comment\n",
		"\n",
	}
	decls := []string{
		"func init() {}\n",
		"func init() { _ = 1 }\n",
		"var _ = 1\n",
		"var _ = 2\n",
		"func A() int { return 1 }\n",
		"func B() int { return 2 }\n",
		"func Ünï() {}\n",
		"type T int\n",
		"import \"C\"\n",
	}
	gen := func() string {
		var b strings.Builder
		if r.IntN(4) == 0 {
			b.WriteString(snippets[r.IntN(len(snippets))])
		}
		b.WriteString("package p\n")
		n := 2 + r.IntN(8)
		for range n {
			if r.IntN(2) == 0 {
				b.WriteString(snippets[r.IntN(len(snippets))])
			}
			b.WriteString(decls[r.IntN(len(decls))])
		}
		if r.IntN(3) == 0 {
			b.WriteString(snippets[r.IntN(len(snippets))])
		}
		s := b.String()
		if r.IntN(3) == 0 {
			s = strings.ReplaceAll(s, "\n", "\r\n")
		}
		if r.IntN(3) == 0 {
			s = strings.TrimRight(s, "\r\n")
		}
		return s
	}
	for i := range 200 {
		o, n := gen(), gen()
		if o == n {
			continue
		}
		hydVerifyPair(t, fmt.Sprintf("rand_%d", i), "p/x.go", o, n, r)
	}
}

func TestHydConcurrencyAndLifetime(t *testing.T) {
	oldSrc := "package p\n\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 2\n}\n"
	newSrc := "package p\n\n//go:generate gen\nfunc A() int {\n\treturn 10\n}\n\n//nolint\nfunc B() int {\n\treturn 20\n}\n"
	fc := splitFile(fileChange(t, "p/x.go", oldSrc, newSrc))
	a := Analyze(fc)
	if a.Old.idx != nil || a.New.idx != nil {
		t.Fatal("index built before Unit was called")
	}

	var unitHunks [][]diffcore.Hunk
	for _, idxs := range fc.Units {
		var hs []diffcore.Hunk
		for _, i := range idxs {
			hs = append(hs, fc.Changes[i].Hunks...)
		}
		unitHunks = append(unitHunks, hs)
	}

	const workers = 16
	var wg sync.WaitGroup
	results := make([][]Unit, workers)
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out []Unit
			for _, hs := range unitHunks {
				out = append(out, a.Unit(hs, false))
			}
			results[w] = out
		}()
	}
	wg.Wait()

	for w := 1; w < workers; w++ {
		if !reflect.DeepEqual(results[w], results[0]) {
			t.Fatalf("worker %d differed from worker 0: %+v vs %+v", w, results[w], results[0])
		}
	}

	// Verify a new Analysis on changed bytes does not share or leak index state.
	fc2 := splitFile(fileChange(t, "p/x.go", oldSrc, oldSrc[:len(oldSrc)-1]+"\n"))
	a2 := Analyze(fc2)
	if a2.New.idx == a.New.idx && a2.New.idx != nil {
		t.Fatal("index shared across Analysis instances")
	}
	for _, idxs := range fc2.Units {
		var hs []diffcore.Hunk
		for _, i := range idxs {
			hs = append(hs, fc2.Changes[i].Hunks...)
		}
		if u := a2.Unit(hs, false); hasSig(u, SigToolComment) {
			t.Fatalf("unexpected SigToolComment in clean Analysis: %+v", u)
		}
	}
}

package ui

// Cross-family review tests for t3/refs-show-resolve-memo (5cd45e653).
// Differential comparison of the memoised defAsk against the pre-memo loop,
// plus edge-case, remote-store, lifecycle, lookup-kind and concurrency checks.

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// defAskUnmemoised reproduces defAsk immediately before 5cd45e653 (without the
// names and got maps) so differential tests can compare old and new outputs.
func defAskUnmemoised(w *Workspace, ctx context.Context, fn DefFunc, r DefRequest, q askedText, known bool) (d defAnswer) {
	file := w.storePath(r.Path)
	var before filestore.Identity
	if !q.unsaved {
		before, _ = w.cfg.Store.Stat(ctx, file)
	}
	v, err := fn(ctx, r)
	if err != nil {
		return defAnswer{err: err}
	}
	switch {
	case v.Changed:
		d.why = notShownChanged
	case v.Layer == wire.LayerGopls && strings.HasSuffix(r.Path, ".go"):
		d.why = w.askedIn(ctx, file, before, v.AskedFed, q, known)
	}
	d.layer, d.exts = v.Layer, v.Outside
	said := slices.DeleteFunc(append([]string{v.Fallback}, v.Notes...), func(n string) bool { return n == "" })
	if len(said) > 0 {
		d.said = said[0]
	}
	if len(said) > 1 {
		d.said += fmt.Sprintf(" (+%d notes)", len(said)-1)
	}
	switch {
	case r.Kind != LookImpl || d.why != "":
	case v.Layer != wire.LayerGopls:
		d.why = "Find implementations needs gopls; " + cmp.Or(v.Fallback, "it gave no answer")
	case v.Fallback != "":
		d.why = "Find implementations: " + strings.TrimPrefix(v.Fallback, "gopls error: ")
	}
	if r.Kind != LookDef {
		d.more = max(0, v.Dropped-v.Outside)
		for _, g := range v.Groups {
			d.more += max(0, g.Count-len(g.Hits))
		}
	}
	seen := map[string]bool{}
	for _, g := range v.Groups {
		for _, hit := range g.Hits {
			lib := hit.External && w.addLib(hit.Path, hit.Lib)
			if !hit.External {
				if n, err := w.rel(hit.Path); err == nil {
					hit.Path = n
				}
			}
			k := fmt.Sprintf("%s:%d:%d", hit.Path, hit.Line, hit.Col)
			switch {
			case seen[k]:
			case hit.External && !lib:
				d.ext = cmp.Or(d.ext, fmt.Sprintf("%s:%d", hit.Path, hit.Line))
				d.exts++
			default:
				d.hits = append(d.hits, hit)
			}
			seen[k] = true
		}
	}
	if len(d.hits) > 1 {
		c := &Control{w: w}
		d.files = make([]wire.Resolved, len(d.hits))
		for i, hit := range d.hits {
			if err := ctx.Err(); err != nil {
				return defAnswer{err: err}
			}
			if w.isLib(hit.Path) {
				d.files[i] = resolveLocal(filepath.Dir(hit.Path), w.rel, wire.Ref{Path: hit.Path})
			} else {
				d.files[i] = c.resolve(ctx, wire.Ref{Path: hit.Path})
			}
			if err := ctx.Err(); err != nil {
				return defAnswer{err: err}
			}
		}
	}
	return d
}

// newLocalDefWorkspace creates a real local-store Workspace (so w.libOK() is true)
// with the given files written under a temp root, opening "a.go".
func newLocalDefWorkspace(t *testing.T, files map[string]string) (string, *Workspace, *surface) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	w, err := New(Config{
		Root:   root,
		Store:  filestore.Local{},
		Font:   testFont(),
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "t1", Active: true, State: agentport.StateIdle}),
		Strict: true,
	}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	s := newSurface(t, w)
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.frame()
	return root, w, s
}

func assertAnswersEqual(t *testing.T, label string, got, want defAnswer) {
	t.Helper()
	if !reflect.DeepEqual(got.hits, want.hits) {
		t.Errorf("%s: hits differ\ngot:  %#v\nwant: %#v", label, got.hits, want.hits)
	}
	if !reflect.DeepEqual(got.files, want.files) {
		t.Errorf("%s: files differ\ngot:  %#v\nwant: %#v", label, got.files, want.files)
	}
	if got.ext != want.ext || got.exts != want.exts || got.said != want.said ||
		got.layer != want.layer || got.why != want.why || got.more != want.more {
		t.Errorf("%s: metadata differs\ngot:  ext=%q exts=%d said=%q layer=%q why=%q more=%d\nwant: ext=%q exts=%d said=%q layer=%q why=%q more=%d",
			label, got.ext, got.exts, got.said, got.layer, got.why, got.more,
			want.ext, want.exts, want.said, want.layer, want.why, want.more)
	}
	if (got.err == nil) != (want.err == nil) || (got.err != nil && got.err.Error() != want.err.Error()) {
		t.Errorf("%s: err differs: got=%v want=%v", label, got.err, want.err)
	}
}

func TestZZMemoReviewDifferentialMixedHits(t *testing.T) {
	bSrc := "package a\n\nfunc Helper() {\n\tHelper()\n\tHelper(); Helper()\n\tHelper()\n}\n"
	dirtyDisk := "package a\n\nfunc D() {\n\tHelper()\n}\n"
	cSrc := "package a\n\nfunc C() {\n\tHelper()\n}\n"
	files := map[string]string{
		"a.go":     defSrc,
		"b.go":     bSrc,
		"c.go":     cSrc,
		"dirty.go": dirtyDisk,
	}

	root, w, s := newLocalDefWorkspace(t, files)
	if !w.libOK() {
		t.Fatal("premise: expected w.libOK() == true for local workspace")
	}

	// Symlink inside workspace -> b.go
	if err := os.Symlink(filepath.Join(root, "b.go"), filepath.Join(root, "link_b.go")); err != nil {
		t.Fatal(err)
	}
	// Directory named dir.go
	if err := os.Mkdir(filepath.Join(root, "dir.go"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Sparse file strictly larger than maxResolveBytes
	hugePath := filepath.Join(root, "huge.go")
	if err := os.WriteFile(hugePath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(hugePath, maxResolveBytes+1); err != nil {
		t.Fatal(err)
	}
	// Unreadable file (chmod 0000)
	nopermPath := filepath.Join(root, "noperm.go")
	if err := os.WriteFile(nopermPath, []byte("package a\nfunc Helper() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(nopermPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(nopermPath, 0o644) })
	if f, err := os.Open(nopermPath); err == nil {
		f.Close()
		t.Fatal("premise: expected noperm.go to be unreadable")
	}

	// External files outside workspace: plain outside, lib file (valid), lib file (missing), symlink target
	extDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	extSecret := filepath.Join(extDir, "secret.go")
	if err := os.WriteFile(extSecret, []byte("package ext\nfunc Helper() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(extSecret, filepath.Join(root, "extlink.go")); err != nil {
		t.Fatal(err)
	}
	libClient := filepath.Join(extDir, "client.go")
	libBody := "package http\n\nfunc Helper() {\n\tHelper()\n\tHelper()\n}\n"
	if err := os.WriteFile(libClient, []byte(libBody), 0o644); err != nil {
		t.Fatal(err)
	}
	libGone := filepath.Join(extDir, "gone_lib.go")
	plainExt := filepath.Join(extDir, "plain_ext.go")
	if err := os.WriteFile(plainExt, []byte("package other\nfunc Helper() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Open dirty.go in a tab and edit it to have extra lines past disk EOF.
	if err := w.Open(s.h, "dirty.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	dt := w.tabs["dirty.go"]
	if dt == nil {
		t.Fatal("premise: dirty.go tab not open")
	}
	extra := "\n// 6\n// 7\n// 8\n// 9\nfunc Extra() {\n\tHelper()\n}\n"
	dt.ed.ReplaceText(dt.ed.Len(), dt.ed.Len(), extra)
	dirtyRev := int64(dt.doc.Buf.Snapshot().Rev())
	s.frame()

	// Switch back to a.go as the focused file.
	w.show(w.tabs["a.go"])
	s.frame()

	bHash := sha256.Sum256([]byte(bSrc))
	aHash := sha256.Sum256([]byte(defSrc))
	libHash := sha256.Sum256([]byte(libBody))

	// Mixed result spanning multiple groups, path spellings, line states,
	// open/dirty/closed files, missing/huge/unreadable/dir/symlink-outside/lib/external.
	res := wire.LookupResult{
		Layer:   wire.LayerGopls,
		Outside: 2,
		Dropped: 5,
		Notes:   []string{"note one", "note two"},
		Groups: []wire.HitGroup{
			{
				Count: 30,
				Hits: []wire.LookupHit{
					// Asked file a.go: in-range and past-EOF
					{Path: "a.go", Line: 4, Col: 2, Disk: aHash},
					{Path: "a.go", Line: 99, Col: 1, Disk: aHash},
					// Closed file b.go: multiple spellings + in-range + same line diff col + duplicate + out-of-range
					{Path: "b.go", Line: 3, Col: 6, Disk: bHash},
					{Path: "./b.go", Line: 4, Col: 2, Disk: bHash},
					{Path: "B.go", Line: 5, Col: 2, Disk: bHash},
					{Path: "link_b.go", Line: 5, Col: 12, Disk: bHash},
					{Path: filepath.Join(root, "b.go"), Line: 6, Col: 2, Disk: bHash},
					{Path: "b.go", Line: 3, Col: 6, Disk: bHash},   // exact duplicate
					{Path: "./b.go", Line: 3, Col: 6, Disk: bHash}, // duplicate after rel
					{Path: "b.go", Line: 0, Col: 1, Disk: bHash},   // line < 1
					{Path: "b.go", Line: 999, Col: 1, Disk: bHash}, // past EOF
					// Dirty open tab: within disk EOF, past disk EOF (within buffer), past buffer EOF
					{Path: "dirty.go", Line: 4, Col: 2, Fed: dirtyRev},
					{Path: "dirty.go", Line: 12, Col: 2, Fed: dirtyRev},
					{Path: "dirty.go", Line: 200, Col: 2, Fed: dirtyRev},
				},
			},
			{
				Count: 25,
				Hits: []wire.LookupHit{
					// Missing file (2 hits)
					{Path: "gone.go", Line: 3, Col: 1},
					{Path: "gone.go", Line: 7, Col: 1},
					// Over size cap (2 hits)
					{Path: "huge.go", Line: 1, Col: 1},
					{Path: "huge.go", Line: 2, Col: 1},
					// Unreadable file (2 hits)
					{Path: "noperm.go", Line: 1, Col: 1},
					{Path: "noperm.go", Line: 2, Col: 1},
					// Directory (2 hits)
					{Path: "dir.go", Line: 1, Col: 1},
					{Path: "dir.go", Line: 2, Col: 1},
					// Symlink pointing outside workspace (2 hits)
					{Path: "extlink.go", Line: 1, Col: 1},
					{Path: "extlink.go", Line: 2, Col: 1},
					// Non-external paths that fail w.rel (2 hits each)
					{Path: "../escape.go", Line: 1, Col: 1},
					{Path: "../escape.go", Line: 2, Col: 1},
					{Path: "", Line: 1, Col: 1},
					{Path: "", Line: 2, Col: 1},
					// External non-lib hits (2 hits on same file, different lines, plus 1 dup)
					{Path: plainExt, Line: 2, Col: 6, External: true},
					{Path: plainExt, Line: 2, Col: 6, External: true},
					{Path: plainExt, Line: 3, Col: 1, External: true},
					// External lib file (valid: 2 in-range + 1 past EOF)
					{Path: libClient, Line: 3, Col: 6, External: true, Lib: "net/http · go1.25", Disk: libHash},
					{Path: libClient, Line: 4, Col: 2, External: true, Lib: "net/http · go1.25", Disk: libHash},
					{Path: libClient, Line: 99, Col: 2, External: true, Lib: "net/http · go1.25", Disk: libHash},
					// External lib file (missing: 2 hits)
					{Path: libGone, Line: 1, Col: 1, External: true, Lib: "net/http · go1.25"},
					{Path: libGone, Line: 2, Col: 1, External: true, Lib: "net/http · go1.25"},
					// Same file across groups: b.go again
					{Path: "b.go", Line: 1, Col: 1, Disk: bHash},
				},
			},
		},
	}

	asked := w.askedNow()
	q := asked["a.go"]
	fn := func(_ context.Context, _ DefRequest) (wire.LookupResult, error) { return res, nil }

	for _, kind := range []LookKind{LookDef, LookRefs, LookImpl} {
		req := DefRequest{Path: "a.go", Line: 4, Col: 2, Name: "Helper", Kind: kind}
		// Run off the UI goroutine, matching production defAsk callers.
		var got, want defAnswer
		done := make(chan struct{})
		go func() {
			defer close(done)
			got = w.defAsk(context.Background(), fn, req, q, true)
			want = defAskUnmemoised(w, context.Background(), fn, req, q, true)
		}()
		<-done
		assertAnswersEqual(t, fmt.Sprintf("kind=%d", kind), got, want)

		// Also check mayShow verdicts and defLanded outputs match between got and want
		// (using the same Workspace state).
		got.asked, got.kind, got.self = asked, kind, "a.go"
		want.asked, want.kind, want.self = asked, kind, "a.go"
		gShown, gOut, gWhy, gOne := w.mayShow("Helper", &got)
		wShown, wOut, wWhy, wOne := w.mayShow("Helper", &want)
		if !reflect.DeepEqual(gShown, wShown) || gOut != wOut || gWhy != wWhy || gOne != wOne {
			t.Errorf("kind=%d mayShow differs:\ngot:  shown=%v out=%d why=%q oneLine=%v\nwant: shown=%v out=%d why=%q oneLine=%v",
				kind, gShown, gOut, gWhy, gOne, wShown, wOut, wWhy, wOne)
		}
	}

	// Verify dirty.go line 11 (past disk EOF 5, within buffer EOF 12) IS shown,
	// while dirty.go line 200 (past buffer EOF) IS rejected, and b.go line 999
	// (past disk EOF) IS rejected while b.go line 3 IS shown.
	req := DefRequest{Path: "a.go", Line: 4, Col: 2, Name: "Helper", Kind: LookRefs}
	var ans defAnswer
	done := make(chan struct{})
	go func() {
		defer close(done)
		ans = w.defAsk(context.Background(), fn, req, q, true)
	}()
	<-done
	ans.asked, ans.kind, ans.self = asked, LookRefs, "a.go"
	shown, _, _, _ := w.mayShow("Helper", &ans)
	shownSet := map[string]bool{}
	for _, i := range shown {
		h := ans.hits[i]
		shownSet[fmt.Sprintf("%s:%d:%d", h.Path, h.Line, h.Col)] = true
	}
	for _, mustShow := range []string{
		"a.go:4:2",
		"b.go:3:6",
		"b.go:4:2",
		"b.go:5:2",
		"b.go:5:12",
		"b.go:6:2",
		"dirty.go:4:2",
		"dirty.go:12:2",
		fmt.Sprintf("%s:3:6", libClient),
		fmt.Sprintf("%s:4:2", libClient),
	} {
		if !shownSet[mustShow] {
			t.Errorf("expected hit %s to be shown; shownSet=%v", mustShow, shownSet)
		}
	}
	for _, mustReject := range []string{
		"a.go:99:1",
		"b.go:0:1",
		"b.go:999:1",
		"dirty.go:200:2",
		"gone.go:3:1",
		"huge.go:1:1",
		"noperm.go:1:1",
		"dir.go:1:1",
		"extlink.go:1:1",
		"../escape.go:1:1",
		":1:1",
		fmt.Sprintf("%s:99:2", libClient),
		fmt.Sprintf("%s:1:1", libGone),
	} {
		if shownSet[mustReject] {
			t.Errorf("expected hit %s to be rejected, but it was shown", mustReject)
		}
	}
}

func TestZZMemoReviewEndToEndAllKinds(t *testing.T) {
	bBody := "package a\n\nfunc Helper() {\n\tHelper()\n\tHelper()\n}\n"
	cBody := "package a\n\nfunc Helper2() {\n\tHelper()\n\tHelper()\n}\n"
	files := map[string]string{"a.go": defSrc, "b.go": bBody, "c.go": cBody}

	t.Run("CmdImplementations", func(t *testing.T) {
		r := newRefsRig(t, files)
		a := r.run(CmdImplementations, "Helper")
		a.answer <- goplsHits(
			hit("b.go", 3, 6),
			hit("b.go", 4, 2),
			hit("b.go", 99, 1), // past EOF
			hit("gone.go", 1, 1),
			hit("gone.go", 2, 1),
		)
		r.settle()
		if got := r.w.Message(); !strings.Contains(got, "2 implementations of Helper") || !strings.Contains(got, "3 not shown: changed") {
			t.Fatalf("unexpected implementations message: %q", got)
		}
		if rows := listRows(r); !strings.Contains(rows, "item 0 b.go:3 true") || !strings.Contains(rows, "item 0 b.go:4 true") {
			t.Fatalf("unexpected implementations rows:\n%s", rows)
		}
	})

	t.Run("CmdDefinitionSeveralValid", func(t *testing.T) {
		r := newRefsRig(t, files)
		a := r.run(CmdDefinition, "Helper")
		a.answer <- goplsHits(
			hit("b.go", 3, 6),
			hit("b.go", 4, 2),
			hit("c.go", 4, 2),
			hit("c.go", 5, 2),
		)
		r.settle()
		if got := r.w.Message(); got != "4 definitions of Helper" {
			t.Fatalf("message = %q, want %q", got, "4 definitions of Helper")
		}
		rows := listRows(r)
		for _, want := range []string{"item 0 b.go:3 true", "item 0 b.go:4 true", "item 0 c.go:4 true", "item 0 c.go:5 true"} {
			if !strings.Contains(rows, want) {
				t.Fatalf("missing %q in rows:\n%s", want, rows)
			}
		}
	})

	t.Run("CmdDefinitionSeveralMissingRefusesAll", func(t *testing.T) {
		r := newRefsRig(t, files)
		a := r.run(CmdDefinition, "Helper")
		a.answer <- goplsHits(
			hit("b.go", 3, 6),
			hit("gone.go", 3, 1),
			hit("gone.go", 5, 1),
		)
		r.settle()
		if got := r.w.Message(); !strings.Contains(got, "Failed to show the definitions of Helper: 2 of 3 references cannot be shown") {
			t.Fatalf("message = %q", got)
		}
		if r.w.Multibuffer() != nil {
			t.Fatalf("expected no multibuffer on refused multi-def")
		}
	})

	t.Run("CmdDefinitionOnSelfReasksRefs", func(t *testing.T) {
		r := newRefsRig(t, map[string]string{
			"a.go": "package a\n\nfunc Helper() {\n\tHelper()\n}\n",
			"b.go": bBody,
		})
		a := r.run(CmdDefinition, "Helper")
		// Definition is at a.go:3:6 (the very symbol asked about) -> triggers d.refsAt() -> LookRefs
		a.answer <- goplsHits(hit("a.go", 3, 6))
		a2 := r.askNext()
		if q := r.last(); q.Kind != LookRefs {
			t.Fatalf("expected re-asked LookRefs, got %+v", q)
		}
		a2.answer <- goplsHits(
			hit("a.go", 3, 6),
			hit("b.go", 3, 6),
			hit("b.go", 4, 2),
			hit("b.go", 5, 2),
		)
		r.settle()
		if got := r.w.Message(); got != "4 references to Helper" {
			t.Fatalf("message = %q, want %q", got, "4 references to Helper")
		}
	})

	t.Run("CmdDefinitionConfirmSeveral", func(t *testing.T) {
		r := newRefsRig(t, files)
		confCh := make(chan wire.LookupResult, 1)
		r.w.SetDefFast(func(_ context.Context, _ DefRequest) (wire.LookupResult, Confirm, error) {
			return goplsHits(hit("b.go", 3, 6)), func(ctx context.Context) (wire.LookupResult, bool, error) {
				select {
				case v := <-confCh:
					return v, false, nil
				case <-ctx.Done():
					return wire.LookupResult{}, false, ctx.Err()
				}
			}, nil
		})
		r.caret("Helper")
		if !r.w.Run(r.h, CmdDefinition) {
			t.Fatal("CmdDefinition did not run")
		}
		confCh <- goplsHits(hit("b.go", 3, 6), hit("b.go", 4, 2), hit("c.go", 4, 2))
		r.settle()
		if got := r.w.Message(); got != "Stale · Helper · now 3 definitions" {
			t.Fatalf("message = %q, want %q", got, "Stale · Helper · now 3 definitions")
		}
	})
}

func TestZZMemoReviewLibFileResolvedOnce(t *testing.T) {
	const per = 30
	libBody := "package http\n\nfunc Helper() {\n" + strings.Repeat("\tHelper()\n", per) + "}\n"
	_, w, _ := newLocalDefWorkspace(t, map[string]string{"a.go": defSrc})
	extDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	libPath := filepath.Join(extDir, "client.go")
	if err := os.WriteFile(libPath, []byte(libBody), 0o644); err != nil {
		t.Fatal(err)
	}
	libHash := sha256.Sum256([]byte(libBody))
	var hits []wire.LookupHit
	for i := 0; i < per; i++ {
		hits = append(hits, wire.LookupHit{
			Path:     libPath,
			Line:     4 + i,
			Col:      2,
			External: true,
			Lib:      "net/http · go1.25",
			Disk:     libHash,
		})
	}
	asked := w.askedNow()
	q := asked["a.go"]
	req := DefRequest{Path: "a.go", Line: 4, Col: 2, Name: "Helper", Kind: LookRefs}
	fn := func(_ context.Context, _ DefRequest) (wire.LookupResult, error) {
		return goplsHits(hits...), nil
	}

	var mu sync.Mutex
	opens, evals := 0, 0
	stop := diskguard.Observe(func(op, path string) {
		if path != libPath {
			return
		}
		mu.Lock()
		switch op {
		case "open":
			opens++
		case "evalsymlinks":
			evals++
		}
		mu.Unlock()
	})
	defer stop()

	var got defAnswer
	done := make(chan struct{})
	go func() {
		defer close(done)
		got = w.defAsk(context.Background(), fn, req, q, true)
	}()
	<-done
	stop()

	mu.Lock()
	gotOpens, gotEvals := opens, evals
	mu.Unlock()
	if gotOpens != 1 || gotEvals != 1 { // 1 resolveLocal for 30 hits, vs 30 without memo
		t.Errorf("lib file: opens=%d evalsymlinks=%d for %d hits; want 1, 1", gotOpens, gotEvals, per)
	}
	want := defAskUnmemoised(w, context.Background(), fn, req, q, true)
	assertAnswersEqual(t, "lib-30-hits", got, want)
}

func TestZZMemoReviewNoStateOutlivesCall(t *testing.T) {
	bShort := "package a\n\nfunc Helper() {\n}\n"
	cBody := "package a\n\nfunc C() {\n\tHelper()\n}\n"
	dBody := "package a\n\nfunc D() {\n\tHelper()\n}\n"
	root, w, s := newLocalDefWorkspace(t, map[string]string{
		"a.go": defSrc,
		"b.go": bShort,
		"c.go": cBody,
		"d.go": dBody,
	})
	linkPath := filepath.Join(root, "link.go")
	if err := os.Symlink(filepath.Join(root, "b.go"), linkPath); err != nil {
		t.Fatal(err)
	}

	asked := w.askedNow()
	q := asked["a.go"]
	req := DefRequest{Path: "a.go", Line: 4, Col: 2, Name: "Helper", Kind: LookRefs}
	fn := func(_ context.Context, _ DefRequest) (wire.LookupResult, error) {
		return goplsHits(
			hit("b.go", 3, 6),
			hit("b.go", 8, 2),
			hit("c.go", 4, 2),
			hit("link.go", 3, 6),
		), nil
	}

	// Call 1: b.go has 5 lines (including trailing newline), c.go exists, link.go -> b.go.
	var d1 defAnswer
	done := make(chan struct{})
	go func() {
		defer close(done)
		d1 = w.defAsk(context.Background(), fn, req, q, true)
	}()
	<-done
	if len(d1.files) != 3 { // b.go:3:6 and link.go:3:6 dedup to b.go:3:6!
		t.Fatalf("call 1: expected 3 hits after link dedup, got %d (%+v)", len(d1.hits), d1.hits)
	}
	if d1.files[0].Total != 5 || d1.files[2].State != wire.Found {
		t.Fatalf("call 1 unexpected files: %+v", d1.files)
	}

	// Mutate disk between calls: grow b.go to 10 lines, remove c.go, retarget link.go -> d.go.
	bLong := "package a\n\nfunc Helper() {\n\t// 4\n\t// 5\n\t// 6\n\t// 7\n\tHelper()\n}\n"
	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte(bLong), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "c.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(linkPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "d.go"), linkPath); err != nil {
		t.Fatal(err)
	}
	s.frame()

	// Call 2 must observe all three disk changes (no memo persisted across calls).
	var d2 defAnswer
	done = make(chan struct{})
	go func() {
		defer close(done)
		d2 = w.defAsk(context.Background(), fn, req, q, true)
	}()
	<-done
	if len(d2.hits) != 4 {
		t.Fatalf("call 2: expected 4 hits (link.go now d.go, no dedup with b.go), got %d (%+v)", len(d2.hits), d2.hits)
	}
	if d2.files[0].Total != 10 || d2.files[1].Total != 10 {
		t.Errorf("call 2: b.go Total = %d,%d, want 10 (stale memo?)", d2.files[0].Total, d2.files[1].Total)
	}
	if d2.files[2].State != wire.Missing {
		t.Errorf("call 2: c.go State = %q, want missing (stale memo?)", d2.files[2].State)
	}
	if d2.hits[3].Path != "d.go" || d2.files[3].Path != "d.go" {
		t.Errorf("call 2: link.go resolved to %q / %q, want d.go (stale names memo?)", d2.hits[3].Path, d2.files[3].Path)
	}
}

// countingStore wraps a filestore.Store and counts Stat/Read calls per path.
type countingStore struct {
	filestore.Store
	mu    sync.Mutex
	stats map[string]int
	reads map[string]int
}

func (c *countingStore) Stat(ctx context.Context, path string) (filestore.Identity, error) {
	c.mu.Lock()
	c.stats[path]++
	c.mu.Unlock()
	return c.Store.Stat(ctx, path)
}

func (c *countingStore) Read(ctx context.Context, path string) ([]byte, filestore.Identity, error) {
	c.mu.Lock()
	c.reads[path]++
	c.mu.Unlock()
	return c.Store.Read(ctx, path)
}

func TestZZMemoReviewRemoteWorkspace(t *testing.T) {
	const per = 20
	bBody := "package a\n\nfunc B() {\n" + strings.Repeat("\tHelper()\n", per) + "}\n"
	root := "/remote/ws"
	m := newMemStore(map[string]string{
		root + "/a.go": defSrc,
		root + "/b.go": bBody,
	})
	cs := &countingStore{Store: m, stats: map[string]int{}, reads: map[string]int{}}

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	w, err := New(Config{
		Root:   root,
		Remote: true,
		Store:  cs,
		Font:   testFont(),
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "t1", Active: true, State: agentport.StateIdle}),
		Strict: true,
	}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if w.ids != nil {
		t.Fatal("premise: expected w.ids == nil in remote mode")
	}

	var hits []wire.LookupHit
	for i := 0; i < per; i++ {
		hits = append(hits, hit("b.go", 4+i, 2))
	}
	for i := 0; i < 10; i++ {
		hits = append(hits, hit("gone.go", 1+i, 1))
	}
	hits = append(hits, hit("../escape.go", 1, 1), hit("../escape.go", 2, 1))

	asked := w.askedNow()
	q := asked["a.go"]
	req := DefRequest{Path: "a.go", Line: 4, Col: 2, Name: "Helper", Kind: LookRefs}
	fn := func(_ context.Context, _ DefRequest) (wire.LookupResult, error) {
		return goplsHits(hits...), nil
	}

	// Reset counters after workspace open.
	cs.mu.Lock()
	cs.stats = map[string]int{}
	cs.reads = map[string]int{}
	cs.mu.Unlock()

	got := w.defAsk(context.Background(), fn, req, q, true)
	cs.mu.Lock()
	bStats, bReads := cs.stats[root+"/b.go"], cs.reads[root+"/b.go"]
	gStats, gReads := cs.stats[root+"/gone.go"], cs.reads[root+"/gone.go"]
	cs.mu.Unlock()

	if bStats != 1 || bReads != 1 {
		t.Errorf("remote b.go: stats=%d reads=%d, want 1, 1 for %d hits", bStats, bReads, per)
	}
	if gStats != 1 || gReads != 0 {
		t.Errorf("remote gone.go: stats=%d reads=%d, want 1, 0 for 10 hits", gStats, gReads)
	}

	want := defAskUnmemoised(w, context.Background(), fn, req, q, true)
	assertAnswersEqual(t, "remote", got, want)
}

func TestZZMemoReviewConcurrentAndCancel(t *testing.T) {
	bBody := "package a\n\nfunc Helper() {\n\tHelper()\n\tHelper()\n}\n"
	_, w, _ := newLocalDefWorkspace(t, map[string]string{"a.go": defSrc, "b.go": bBody})
	asked := w.askedNow()
	q := asked["a.go"]
	req := DefRequest{Path: "a.go", Line: 4, Col: 2, Name: "Helper", Kind: LookRefs}
	fn := func(_ context.Context, _ DefRequest) (wire.LookupResult, error) {
		return goplsHits(
			hit("b.go", 3, 6),
			hit("b.go", 4, 2),
			hit("b.go", 5, 2),
			hit("gone.go", 1, 1),
			hit("gone.go", 2, 1),
		), nil
	}

	// Concurrent defAsk calls must not race and must agree with unmemoised output.
	want := defAskUnmemoised(w, context.Background(), fn, req, q, true)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				got := w.defAsk(context.Background(), fn, req, q, true)
				assertAnswersEqual(t, "concurrent", got, want)
			}
		}()
	}
	wg.Wait()

	// Pre-canceled context returns context.Canceled immediately in the resolve loop.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	got := w.defAsk(cctx, fn, req, q, true)
	if got.err != context.Canceled {
		t.Errorf("canceled ctx: got err=%v, want context.Canceled", got.err)
	}
}

func TestZZMemoReviewRelAndResolveOpsBounded(t *testing.T) {
	const per = 30
	bBody := "package a\n\nfunc B() {\n" + strings.Repeat("\tHelper()\n", per) + "}\n"
	root, w, _ := newLocalDefWorkspace(t, map[string]string{"a.go": defSrc, "b.go": bBody})
	asked := w.askedNow()
	q := asked["a.go"]
	req := DefRequest{Path: "a.go", Line: 4, Col: 2, Name: "Helper", Kind: LookRefs}

	// 30 hits via "b.go" + 30 hits via "./b.go" (2 distinct gopls paths, 1 canonical file).
	var hits []wire.LookupHit
	for i := 0; i < per; i++ {
		hits = append(hits, hit("b.go", 4+i, 2), hit("./b.go", 4+i, 2))
	}
	fn := func(_ context.Context, _ DefRequest) (wire.LookupResult, error) {
		return goplsHits(hits...), nil
	}

	var mu sync.Mutex
	evals, opens := 0, 0
	stop := diskguard.Observe(func(op, path string) {
		if !strings.HasPrefix(path, root) {
			return
		}
		mu.Lock()
		switch op {
		case "evalsymlinks":
			evals++
		case "open":
			if filepath.Base(path) == "b.go" {
				opens++
			}
		}
		mu.Unlock()
	})
	defer stop()

	var d defAnswer
	done := make(chan struct{})
	go func() {
		defer close(done)
		d = w.defAsk(context.Background(), fn, req, q, true)
	}()
	<-done
	stop()

	mu.Lock()
	gotEvals, gotOpens := evals, opens
	mu.Unlock()

	if len(d.hits) != per {
		t.Fatalf("got %d hits, want %d after dedup of b.go and ./b.go", len(d.hits), per)
	}
	// 2 w.rel calls ("b.go", "./b.go") + 1 resolveLocal (EvalSymlinks + w.rel + Open):
	// on Darwin fileid opens once per w.rel via truePath, so ~5 evals / ~4 opens, vs >= 60/120 without memo.
	if gotEvals > 8 || gotOpens > 6 {
		t.Errorf("for %d*2 hits across 2 spellings of b.go: evalsymlinks=%d opens=%d (want <=8, <=6)", per, gotEvals, gotOpens)
	}
}

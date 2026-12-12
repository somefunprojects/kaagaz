package serve

// R75, the builder's own attacks.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// The question's file is not the answer's, so nothing about the answer's
// can stand in for the proof of the question's.
func TestR75TheQuestionsOwnFile(t *testing.T) {
	const use = "package p\n\nvar u = A{}.Helper\n"
	const mark = "\xef\xbb\xbf"
	for _, c := range []struct {
		name, src, disk string
		taken           bool // and taken back before the answer lands
		before          bool // there before the question, unseen
		why             string
	}{
		{"clean", use, "", false, false, ""},
		{"a mark", mark + use, "", false, false, ""},
		{"a bad byte before", "package p\n\n/*\xe9*/ var u = A{}.Helper\n", "", false, false, "not shown: not UTF-8"},
		{"the mark only on the disk", use, mark + use, false, false, "not shown: changed"},
		{"lines only on the disk", use, "// agent\n" + use, false, false, "not shown: changed"},
		{"there before the question", use, "// agent\n" + use, false, true, "not shown: changed"},
		{"there while gopls answered, taken back", use, "// agent\n" + use, true, false, "not shown: changed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := revmapWindow(t, "a.go", map[string]string{"go.mod": "module example.com/p\n\ngo 1.21\n", "a.go": c.src, "b.go": revcalibTwins})
			g := &r75Gopls{answer: func(g *r75Gopls, at lookup.Loc) lookup.Answer {
				if c.disk != "" && !c.before {
					r.disk("a.go", c.disk)
					if c.taken {
						r.disk("a.go", c.src)
					}
				}
				return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.root, "b.go"), Line: 3, Col: 10}}}
			}}
			r75Lookups(t, r, g)
			if c.before {
				r.disk("a.go", c.disk)
			}
			r.ask("}.Helper")
			msg := ""
			r.until("the answer", func() bool {
				msg = r.l.W.Message()
				return strings.HasPrefix(msg, "not shown") || strings.HasPrefix(msg, "definition of")
			})
			file := r.l.W.Summary().File
			if c.why == "" && file != "b.go" || c.why != "" && (msg != c.why || file != "a.go") {
				t.Fatalf("%q in %s, want %q", msg, file, c.why)
			}
		})
	}
}

// Two tabs' questions at once: the first is not given the second's text,
// the second is its own.
func TestR75TwoTabsQuestions(t *testing.T) {
	r := revmapWindow(t, "b.go", map[string]string{"go.mod": "module example.com/p\n\ngo 1.21\n", "a.go": "package p\n\nvar u = A{}.Helper\n", "b.go": revcalibTwins})
	g := &r75Gopls{entered: make(chan struct{}, 1), release: make(chan struct{})}
	g.answer = func(g *r75Gopls, at lookup.Loc) lookup.Answer {
		text := g.text("b.go")
		i := strings.Index(text, "(A) Helper")
		return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.root, "b.go"), Line: strings.Count(text[:i], "\n") + 1, Col: len("func (A) ") + 1}}}
	}
	b := r.l.W.Document()
	lk := r75Lookups(t, r, g)
	first := make(chan wire.LookupResult, 1)
	go func() {
		v, err := lk.DefAt(context.Background(), "a.go", 3, 13, "Helper")
		if err != nil {
			t.Error(err)
		}
		first <- v
	}()
	<-g.entered
	r.put(b.Buf, "package p\n", "package p\n// agent\n")
	v, err := lk.DefAt(context.Background(), "b.go", 5, 10, "Helper")
	if err != nil || v.Changed || v.AskedFed == nil || *v.AskedFed != int64(b.Buf.Snapshot().Rev()) || v.Groups[0].Count != 1 {
		t.Fatalf("the second is not its own: %+v %v", v, err)
	}
	close(g.release)
	if v := <-first; !v.Changed || v.Layer != "" || v.AskedFed != nil || v.Groups[0].Count != 0 {
		t.Fatalf("the first is given the second's text: %+v", v)
	}
}

// Dropped by the service as outside the worktree, so never a hit: still
// named beside the one inside, and in an editor rooted below the top.
func TestR75OutsideDroppedByTheService(t *testing.T) {
	other := filepath.Join(t.TempDir(), "other.go")
	if err := os.WriteFile(other, []byte("package o\n\nfunc Helper() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		inside bool
		want   string
	}{{true, "1 not shown: outside the workspace"}, {false, "1 not shown: outside the workspace"}} {
		r := revmapWindow(t, "a.go", map[string]string{"go.mod": "module example.com/p\n\ngo 1.21\n", "a.go": "package p\n\nvar u = A{}.Helper\n", "b.go": revcalibTwins})
		g := &r75Gopls{answer: func(g *r75Gopls, at lookup.Loc) lookup.Answer {
			locs := []lookup.Loc{{Path: other, Line: 3, Col: 6}}
			if c.inside {
				locs = append(locs, lookup.Loc{Path: filepath.Join(g.root, "b.go"), Line: 3, Col: 10})
			}
			return lookup.Answer{Locs: locs}
		}}
		r75Lookups(t, r, g)
		r.ask("}.Helper")
		msg := ""
		r.until("the sentence", func() bool { msg = r.l.W.Message(); return strings.HasPrefix(msg, c.want) })
		file := map[bool]string{true: "b.go", false: "a.go"}[c.inside]
		if got := r.l.W.Summary().File; got != file {
			t.Fatalf("shows %s, want %s (%q)", got, file, msg)
		}
	}
}

// An editor rooted below the top keeps what the question's check needs.
func TestR75RootedKeepsTheQuestion(t *testing.T) {
	r := revmapWindow(t, "go.mod", map[string]string{"go.mod": "module example.com/p\n\ngo 1.21\n", "sub/a.go": "package p\n\nfunc F() {}\n"})
	ws, err := workspace.Open(context.Background(), r.top)
	if err != nil {
		t.Fatal(err)
	}
	g := &r75Gopls{root: r.top, overlay: map[string]string{}, answer: func(g *r75Gopls, at lookup.Loc) lookup.Answer {
		return lookup.Answer{Locs: []lookup.Loc{{Path: at.Path, Line: 3, Col: 6}}}
	}}
	s := snap("package p\n\nfunc F() {}\n// typed\n")
	f := &feed{bufs: func() []ui.Unsaved { return []ui.Unsaved{{Path: "a.go", Text: s}} }, ov: g, root: r.top, sub: "sub/"}
	lk := rooted{lookupwire.NewFed(lookup.New(ws, g), f.update), r.top, "sub/"}
	v, err := lk.DefAt(context.Background(), "a.go", 3, 6, "F")
	if err != nil || v.AskedFed == nil || *v.AskedFed != int64(s.Rev()) {
		t.Fatalf("%+v %v", v, err)
	}
}

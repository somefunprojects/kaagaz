package serve

// R75 a and b, attacked through the real service and feed, with a gopls
// that answers by the rule of the real one: in the overlay it holds when
// it answers, else in the file's bytes on the disk.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

type r75Gopls struct {
	root    string
	mu      sync.Mutex
	overlay map[string]string
	// entered, release: the first query waits (nil: none does)
	entered, release chan struct{}
	asks             int
	answer           func(g *r75Gopls, at lookup.Loc) lookup.Answer
	in               map[string]string // the texts the first query was answered in
}

func (g *r75Gopls) Open(path string, _ int64, text string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.overlay[path] = text
	return nil
}

func (g *r75Gopls) Close(path string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.overlay, path)
	return nil
}

func (g *r75Gopls) text(name string) string {
	p := filepath.Join(g.root, name)
	g.mu.Lock()
	t, ok := g.overlay[p]
	g.mu.Unlock()
	if ok {
		return t
	}
	b, _ := os.ReadFile(p)
	return string(b)
}

func (g *r75Gopls) query(ctx context.Context, at lookup.Loc) (lookup.Answer, error) {
	g.mu.Lock()
	g.asks++
	first := g.asks == 1
	g.mu.Unlock()
	if first && g.release != nil {
		g.entered <- struct{}{}
		select {
		case <-g.release:
		case <-ctx.Done():
			return lookup.Answer{}, ctx.Err()
		}
	}
	if first {
		g.in = map[string]string{"b.go": g.text("b.go"), "c.go": g.text("c.go")}
	}
	return g.answer(g, at), nil
}

func (g *r75Gopls) Definition(ctx context.Context, at lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	return g.query(ctx, at)
}

func (g *r75Gopls) References(ctx context.Context, at lookup.Loc, _ *workspace.Snapshot) (lookup.Answer, error) {
	return g.query(ctx, at)
}

func r75Lookups(t *testing.T, r *revmapWin, g *r75Gopls) lookupwire.Lookups {
	t.Helper()
	ws, err := workspace.Open(context.Background(), r.top)
	if err != nil {
		t.Fatal(err)
	}
	g.root, g.overlay = r.top, map[string]string{}
	f := &feed{bufs: ui.NewControl(r.l.W, wire.NewHub(nil)).Unsaved, ov: g, root: r.top}
	lk := lookupwire.NewFed(lookup.New(ws, g), f.update) // as serve.Lookups builds it
	r.l.W.SetDef(func(ctx context.Context, q ui.DefRequest) (wire.LookupResult, error) {
		return lk.DefAt(ctx, q.Path, q.Line, q.Col, q.Name)
	})
	return lk
}

func (r *revmapWin) put(b *buffer.Buffer, old, new string) {
	r.t.Helper()
	s := b.Snapshot()
	at := strings.Index(s.Text().String(), old)
	if old == "" {
		at = s.Text().Len()
	}
	cs, err := change.New(s.Text().Len(), change.Replace{Start: at, End: at + len(old), Text: new})
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
		r.t.Fatal(err)
	}
	r.frame()
}

func (r *revmapWin) seen(d *view.Document, text string) {
	r.t.Helper()
	d.CheckDisk()
	r.until("the disk's bytes seen", func() bool {
		h, ok := d.SeenHash()
		return ok && h == sha256.Sum256([]byte(text)) && !d.Busy()
	})
}

// Promise 1. N is the var; the neighbour three or two bytes off is the
// field, another definition: an answer for it can be told from the right one.
func TestR75TheQuestionsColumn(t *testing.T) {
	const bom = "\ufeff"
	const tail = "var N = 1; type S struct{ N int }; var u = S{N: N}\n"
	one := "package p; " + tail
	three := "package p\n\n" + tail
	answer := func(g *r75Gopls, at lookup.Loc) lookup.Answer {
		text := g.text("a.go")
		if !strings.Contains(text, "N = 1") { // no file: gopls has no identifier there
			return lookup.Answer{Locs: []lookup.Loc{{Path: at.Path, Line: 1, Col: 1}}}
		}
		lines := strings.SplitAfter(text, "\n")
		off := 0
		for i := 0; i < at.Line-1 && i < len(lines); i++ {
			off += len(lines[i])
		}
		off += at.Col - 1
		def := strings.Index(text, "S struct{ N int }") + len("S struct{ ") // asked about anything but the value
		if off == strings.LastIndex(text, "N}") {
			def = strings.Index(text, "N = 1")
		}
		ls := strings.LastIndex(text[:def], "\n") + 1
		return lookup.Answer{Locs: []lookup.Loc{{Path: at.Path, Line: strings.Count(text[:def], "\n") + 1, Col: def - ls + 1}}}
	}
	const changed, bytes = "not shown: changed", "not shown: not UTF-8"
	for _, c := range []struct {
		name, src string
		do        func(r *revmapWin, d *view.Document)
		why       string
	}{
		{"plain", one, nil, ""},
		{"tabs", "package p;\t\t" + tail, nil, ""},
		{"crlf", strings.ReplaceAll(three, "\n", "\r\n"), nil, ""},
		{"a lone CR", strings.Replace(three, "var N", "/*\r*/ var N", 1), nil, ""},
		{"non-ASCII", "package p; /*é—🙂*/ " + tail, nil, ""},
		{"a real replacement character", "package p; /*\ufffd*/ " + tail, nil, ""},
		{"a mark", bom + one, nil, ""},
		{"a mark, tabs and non-ASCII", bom + "package p;\t/*é🙂*/ " + tail, nil, ""},
		{"a mark, the question on line 3", bom + three, nil, ""},
		{"a mark, crlf", bom + strings.ReplaceAll(one, "\n", "\r\n"), nil, ""},
		{"a bad byte before", "package p; /*\xe9*/ " + tail, nil, bytes},
		{"a mark and a bad byte before", bom + "package p; /*\xe9*/ " + tail, nil, bytes},
		{"a bad byte after", one + "// caf\xe9\n", nil, ""},
		{"a mark, unsaved: gopls is fed the buffer", bom + one, func(r *revmapWin, d *view.Document) {
			r.put(d.Buf, "", "// typed\n")
		}, ""},
		{"the mark added, merged", one, func(r *revmapWin, d *view.Document) {
			r.disk("a.go", bom+one+"// agent\n")
			r.seen(d, bom+one+"// agent\n")
		}, ""},
		{"the mark dropped, merged", bom + one, func(r *revmapWin, d *view.Document) {
			r.disk("a.go", one+"// agent\n")
			r.seen(d, one+"// agent\n")
		}, ""},
		{"the mark added, reloaded", one, func(r *revmapWin, d *view.Document) {
			r.disk("a.go", bom+one+"// agent\n")
			d.Reload()
			r.until("the reload", func() bool {
				h, _ := d.SeenHash()
				return h == sha256.Sum256([]byte(bom+one+"// agent\n")) && !d.Busy()
			})
		}, ""},
		{"the mark only on the disk", one, func(r *revmapWin, _ *view.Document) { r.disk("a.go", bom+one) }, changed},
		{"the mark only in what was seen", bom + one, func(r *revmapWin, _ *view.Document) { r.disk("a.go", one) }, changed},
		{"lines only on the disk", three, func(r *revmapWin, _ *view.Document) { r.disk("a.go", "// agent\n"+three) }, changed},
		{"deleted", one, func(r *revmapWin, _ *view.Document) { os.Remove(filepath.Join(r.top, "a.go")) }, "*"},
	} {
		for _, during := range []bool{false, true} {
			name := c.name
			if during {
				if c.why != changed {
					continue
				}
				name += ", while gopls answers, and taken back"
			}
			for _, entry := range []string{"key", "key before a frame"} {
				t.Run(name+"/"+entry, func(t *testing.T) {
					r := revmapWindow(t, "a.go", map[string]string{"go.mod": "module example.com/p\n\ngo 1.21\n", "a.go": c.src})
					g := &r75Gopls{answer: answer}
					if during {
						g.entered, g.release = make(chan struct{}, 1), make(chan struct{})
					}
					r75Lookups(t, r, g)
					d := r.l.W.Document()
					if c.do != nil && !during {
						c.do(r, d)
					}
					text := r.text()
					at := strings.LastIndex(text, "N}")
					r.l.W.FileEditor().SelectRange(r.sf, at, at)
					if entry == "key" {
						r.frame()
					}
					r.key("F12")
					if during {
						<-g.entered
						c.do(r, d)
						time.Sleep(5 * time.Millisecond) // answered in those bytes, then they are as they were
						g.answer = func(g *r75Gopls, at lookup.Loc) lookup.Answer {
							a := answer(g, at)
							r.disk("a.go", c.src)
							return a
						}
						close(g.release)
					}
					var msg string
					r.until("the answer", func() bool { // past the review's own note of the same change
						msg = r.l.W.Message()
						if c.why == "*" && strings.Contains(msg, "ctrl-alt-L reloads") {
							return !r.l.W.Loading() // the strip keeps the last thing said: the answer is in
						}
						return !strings.HasPrefix(msg, "finding ") && !strings.HasPrefix(msg, "opening ") && !strings.Contains(msg, "ctrl-alt-L reloads") && msg != ""
					})
					got := r.l.W.FileEditor().Selections().Main().From()
					switch {
					case c.why == "*":
						if strings.HasPrefix(msg, "definition of") || strings.Contains(msg, "INTERNAL") || got != at {
							t.Fatalf("landed from a file that is gone: %q", msg)
						}
					case c.why != "":
						if msg != c.why || got != at {
							t.Fatalf("said %q, selection at %d: want %q and the caret left at %d", msg, got, c.why, at)
						}
					case got != strings.Index(text, "N = 1"):
						t.Fatalf("selection at byte %d, said %q: want var N at %d", got, msg, strings.Index(text, "N = 1"))
					}
				})
			}
		}
	}
}

const r75C = "package p\n\nfunc other() {}\n"

// Promise 2. One request held in gopls, a second and what happens to the
// buffers meanwhile: it lands only if it was answered in what it was fed.
func TestR75AnotherRequestsFeed(t *testing.T) {
	type world struct {
		r    *revmapWin
		lk   lookupwire.Lookups
		b, c *view.Document
	}
	seconds := []struct {
		name string
		do   func(w *world)
	}{
		{"none", func(*world) {}},
		{"dt search", func(w *world) {
			if _, err := w.lk.Search(context.Background(), wire.SearchRequest{Pattern: "struct"}); err != nil {
				w.r.t.Fatal(err)
			}
		}},
		{"dt refs", func(w *world) {
			if _, err := w.lk.Refs(context.Background(), wire.SymbolRequest{Name: "other"}); err != nil {
				w.r.t.Fatal(err)
			}
		}},
		{"dt def, then search", func(w *world) {
			if _, err := w.lk.Def(context.Background(), wire.SymbolRequest{Name: "other"}); err != nil {
				w.r.t.Fatal(err)
			}
			if _, err := w.lk.Search(context.Background(), wire.SearchRequest{Pattern: "func"}); err != nil {
				w.r.t.Fatal(err)
			}
		}},
	}
	none := func(*world) {}
	save := func(w *world) {
		w.b.Save(false)
		w.r.until("the save", func() bool { return !w.b.Busy() && !w.b.Modified() })
	}
	meanwhile := []struct {
		name     string
		do, then func(w *world) // before and after the second request
	}{
		{"nothing", none, none},
		{"an agent's edit", func(w *world) { w.r.put(w.b.Buf, "package p\n", "package p\n// agent\n") }, none},
		{"an agent's edit, reverted", func(w *world) { w.r.put(w.b.Buf, "package p\n", "package p\n// agent\n") },
			func(w *world) { w.r.put(w.b.Buf, "// agent\n", "") }},
		{"an edit in another file, reverted", func(w *world) { w.r.put(w.c.Buf, "", "// agent\n") },
			func(w *world) { w.r.put(w.c.Buf, "// agent\n", "") }},
		{"a file gopls is not fed", func(w *world) {
			w.r.put(w.r.l.W.DocumentOf("n.txt").Buf, "", "typed\n")
		}, none},
		{"save", save, none},
		{"save, edited again", save, func(w *world) { w.r.put(w.b.Buf, "package p\n", "package p\n// again\n") }},
		{"close", func(w *world) {
			if w.b.Modified() {
				save(w)
			}
			if err := w.r.l.W.CloseFile(w.r.sf, "b.go"); err != nil {
				w.r.t.Fatal(err)
			}
		}, none},
		{"reload", func(w *world) {
			text := strings.Replace(revcalibTwins, "package p\n", "package p\n// disk\n", 1)
			w.r.disk("b.go", text)
			w.r.seen(w.b, text)
		}, none},
		{"focus loss", func(w *world) { w.r.sf.Send(port.FocusEvent{}) }, none},
		{"pointer and scroll", func(w *world) {
			p := w.r.sf.CellCenter(5, 8)
			w.r.sf.Send(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1}, port.PointerEvent{Kind: port.PointerRelease, Pos: p},
				port.ScrollEvent{Pos: p, Delta: port.Point{Y: 40}})
		}, none},
	}
	for _, unsaved := range []bool{false, true} {
		for _, m := range meanwhile {
			for _, second := range seconds {
				state := map[bool]string{false: "saved", true: "unsaved"}[unsaved]
				t.Run(state+"/"+m.name+"/"+second.name, func(t *testing.T) {
					r := revmapWindow(t, "a.go", map[string]string{
						"go.mod": "module example.com/p\n\ngo 1.21\n", "n.txt": "notes\n",
						"a.go": "package p\n\nvar u = A{}.Helper\n", "b.go": revcalibTwins, "c.go": r75C,
					})
					g := &r75Gopls{entered: make(chan struct{}, 1), release: make(chan struct{})}
					g.answer = func(g *r75Gopls, at lookup.Loc) lookup.Answer {
						text := g.text("b.go")
						i := strings.Index(text, "(A) Helper")
						return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.root, "b.go"), Line: strings.Count(text[:i], "\n") + 1, Col: len("func (A) ") + 1}}}
					}
					w := &world{r: r}
					r.open("n.txt")
					r.open("c.go")
					w.c = r.l.W.Document()
					r.open("b.go")
					w.b = r.l.W.Document()
					if unsaved {
						r.put(w.b.Buf, "", "// typed\n")
					}
					fed := map[string]string{"b.go": w.b.Buf.Snapshot().Text().String(), "c.go": r75C}
					wasB := fed["b.go"]
					r.open("a.go")
					w.lk = r75Lookups(t, r, g)
					r.ask("}.Helper")
					select {
					case <-g.entered:
					case <-time.After(15 * time.Second):
						t.Fatal("gopls never asked")
					}
					m.do(w)
					second.do(w)
					m.then(w)
					close(g.release)
					msg := r.land()
					landed := strings.HasPrefix(msg, "definition of Helper")
					mine := g.in["b.go"] == fed["b.go"] && g.in["c.go"] == fed["c.go"]
					if landed && !mine {
						t.Fatalf("answered in another request's text and shown: %q", msg)
					}
					if landed {
						r.landed(msg, "b.go", "func (A) Helper")
						return
					}
					if !strings.HasPrefix(msg, "not shown: ") {
						t.Fatalf("not shown, and not said so: %q", msg)
					}
					same := w.b.Buf.Snapshot().Text().String() == wasB // else calib 2 may refuse
					if m.name == "close" {
						same = false
					}
					if mine && same && (m.name == "nothing" || m.name == "focus loss" || m.name == "pointer and scroll" || m.name == "a file gopls is not fed") {
						t.Fatalf("nothing changed, yet refused: %q", msg)
					}
				})
			}
		}
	}
}

// The undo is the person's document's own, not a key while pending.
func TestR75AnotherRequestsFeedUndone(t *testing.T) {
	r := revmapWindow(t, "a.go", map[string]string{"a.go": "package p\n\nvar u = A{}.Helper\n", "b.go": revcalibTwins})
	g := &r75Gopls{entered: make(chan struct{}, 1), release: make(chan struct{})}
	g.answer = func(g *r75Gopls, at lookup.Loc) lookup.Answer {
		text := g.text("b.go")
		i := strings.Index(text, "(A) Helper")
		return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.root, "b.go"), Line: strings.Count(text[:i], "\n") + 1, Col: len("func (A) ") + 1}}}
	}
	r.open("b.go")
	b, ed := r.l.W.Document(), r.l.W.FileEditor()
	r.open("a.go")
	lk := r75Lookups(t, r, g)
	r.ask("}.Helper")
	<-g.entered
	ed.SelectRange(r.sf, 0, 0)
	ed.ReplaceText(0, 0, "// typed\n")
	r.frame()
	if !b.Modified() {
		t.Fatal("setup: no edit")
	}
	if _, err := lk.Search(context.Background(), wire.SearchRequest{Pattern: "struct"}); err != nil {
		t.Fatal(err)
	}
	for range 3 { // setup: the history's undo (manager ruling, fix-undo)
		if b.Modified() {
			if _, err := b.Hist.Undo(view.Human); err != nil {
				t.Fatal(err)
			}
		}
	}
	if b.Modified() {
		t.Fatal("setup: not undone")
	}
	close(g.release)
	if msg := r.land(); !strings.HasPrefix(msg, "not shown: ") {
		t.Fatalf("answered in the undone text and shown: %q", msg)
	}
}

// dt's answers: dropped as changed in the wire's own words, never shown as
// this one's; unchanged when no other request changed the feed.
func TestR75DtAnswersAndTheFeed(t *testing.T) {
	for _, refs := range []bool{false, true} {
		for _, edit := range []bool{false, true} {
			r := revmapWindow(t, "b.go", map[string]string{"go.mod": "module example.com/p\n\ngo 1.21\n", "b.go": revcalibTwins, "c.go": r75C})
			g := &r75Gopls{entered: make(chan struct{}, 1), release: make(chan struct{})}
			g.answer = func(g *r75Gopls, at lookup.Loc) lookup.Answer {
				return lookup.Answer{Locs: []lookup.Loc{{Path: filepath.Join(g.root, "c.go"), Line: 3, Col: 6}}}
			}
			b := r.l.W.Document()
			lk := r75Lookups(t, r, g)
			done := make(chan wire.LookupResult, 1)
			go func() {
				ask := lk.Def
				if refs {
					ask = lk.Refs
				}
				v, err := ask(context.Background(), wire.SymbolRequest{Name: "other"})
				if err != nil {
					t.Error(err)
				}
				done <- v
			}()
			<-g.entered
			if edit {
				r.put(b.Buf, "", "// agent\n")
			}
			if _, err := lk.Search(context.Background(), wire.SearchRequest{Pattern: "func"}); err != nil {
				t.Fatal(err)
			}
			close(g.release)
			v := <-done
			n, count := 0, 0
			for _, g := range v.Groups {
				n += len(g.Hits)
				count += g.Count
			}
			if edit && (!v.Changed || n+count != 0 || len(v.Groups) != 3 || !strings.Contains(strings.Join(v.Notes, "\n"), "ask again")) {
				t.Fatalf("refs %v: shown as its own: %+v", refs, v)
			}
			if !edit && (v.Changed || n != 1 || v.Layer != wire.LayerGopls) {
				t.Fatalf("refs %v: lost, though the feed was the same: %+v", refs, v)
			}
			j, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			var m map[string]any
			if err := json.Unmarshal(j, &m); err != nil || len(m) != 13 {
				t.Fatalf("the wire's fields changed: %s", j)
			}
		}
	}
}

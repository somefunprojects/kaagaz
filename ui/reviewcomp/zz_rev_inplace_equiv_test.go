package reviewcomp

// Fresh review of R103 Stage 0 part 3 (7d29c99e): promise 2, a patched
// pane equals a full rebuild after any sequence, attacked where the
// builder's own walk does not go: reloads with live code across MaxFiles
// (65, 66, 130 files), reloads on 500 files, and a full build in slices
// (cmd-R, a theme) with marks, reloads, read landings and folds arriving
// between its slices, its end brought to the newest document as the pane
// does (stepCode's refreshCode).

import (
	"fmt"
	"math/rand"
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

func TestZZRevInplaceEquivReloadsAcrossCap(t *testing.T) {
	for _, c := range []struct{ n, steps, every int }{{65, 120, 1}, {66, 120, 1}, {130, 100, 1}, {500, 40, 1}} {
		t.Run(fmt.Sprint(c.n), func(t *testing.T) {
			for seed := int64(11); seed <= 13; seed++ {
				equivRun(t, c.n, 2, c.steps, c.every, seed, 2)
			}
		})
	}
}

// revPane is the pane's handling of the composite, as ui/codeview.go has it:
// a document that comes is patched (Patch, or PatchReload with the last
// load's plan); refused, it is built whole, unless a build is under way,
// which goes on and whose end is patched to the newest.
type revPane struct {
	t    *testing.T
	src  *Source
	o    Options
	doc  *reviewdoc.Doc // the newest (w.rv.shown)
	plan *Reload        // the last load's
	full int
	// whole: a source built whole from every document the pane shows,
	// when it shows it (the oracle: the banner's words depend on the
	// documents shown in turn; one that came and went during a build was
	// never shown, here as on editor before the patch)
	whole    *Source
	wholeDoc *reviewdoc.Doc
}

// follow builds the oracle whole from the document the pane shows, if it
// shows another.
func (p *revPane) follow() {
	if d := p.src.Current().Doc; d != p.wholeDoc {
		if os.Getenv("REV_TRACE") != "" {
			p.t.Logf("follow: whole to gen %v (pane shows %q)", d.Gen(), revBanner(p.src.Current()))
		}
		p.whole.Update(d, p.o)
		p.wholeDoc = d
	}
}

func (p *revPane) show(doc *reviewdoc.Doc, plan *Reload) {
	p.doc = doc
	if plan != nil {
		p.plan = plan
	}
	p.bring()
}

// bring is beginCode's patch-or-build.
func (p *revPane) bring() {
	defer p.follow()
	cur := p.src.Current()
	if cur.Doc == p.doc {
		return
	}
	if cur.Doc != nil && p.patch(cur) {
		return
	}
	if p.src.Building() {
		return // never dropped: its end brings the newest (step)
	}
	p.full++
	if os.Getenv("REV_TRACE") != "" {
		p.t.Logf("  bring: build whole gen %v from gen %v (%q)", p.doc.Gen(), cur.Doc.Gen(), p.src.Refusal())
	}
	p.src.Begin(p.doc, p.o)
}

func (p *revPane) patch(cur *Snapshot) bool {
	if p.doc.Gen() == cur.Doc.Gen() {
		return false
	}
	rows, tail, ok := p.doc.Since(cur.Doc.Gen())
	if !ok {
		if p.plan == nil || p.plan.To() != p.doc {
			return false
		}
		_, ok := p.src.PatchReload(p.o, p.plan)
		return ok
	}
	return p.src.Patch(p.doc, p.o, Change{Rows: rows, Tail: tail})
}

// step is a frame's slice of a build under way; at its end the newest
// document is brought (stepCode's refreshCode).
func (p *revPane) step(budget int) {
	if !p.src.Building() {
		return
	}
	done := p.src.Step(budget, 0)
	if os.Getenv("REV_TRACE") != "" {
		p.t.Logf("  step: done %v building %v current gen %v newest gen %v", done, p.src.Building(), p.src.Current().Doc.Gen(), p.doc.Gen())
	}
	p.follow() // the build's own document, if it ended: the banner's next words are since it (as on editor)
	if done || !p.src.Building() {
		p.bring()
	}
}

func (p *revPane) settle() {
	for i := 0; p.src.Building() || p.src.Current().Doc != p.doc; i++ {
		if i > 100000 {
			p.t.Fatal("the pane never settled")
		}
		if !p.src.Building() {
			p.bring()
			continue
		}
		p.step(256)
	}
}

func TestZZRevInplaceEquivSlicedBuildInterleaved(t *testing.T) {
	for _, n := range []int{1, 10, 65, 140} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			for seed := int64(1); seed <= 4; seed++ {
				revInterleave(t, n, seed, 120)
			}
		})
	}
}

func revInterleave(t *testing.T, n int, seed int64, steps int) {
	fx := newFixture(t, n, 2)
	whole := New(fx.bufs)
	pane := &revPane{t: t, src: New(fx.bufs), whole: whole}
	t.Cleanup(pane.src.Close)
	t.Cleanup(whole.Close)
	pane.o = Options{Fold: map[reviewdoc.ContentID]bool{}, FoldSig: map[reviewdoc.ContentID][32]byte{}, FoldNotes: map[reviewdoc.ContentID]string{}}
	pane.doc = fx.sess.Doc()
	pane.src.Update(pane.doc, pane.o)
	whole.Update(pane.doc, pane.o)
	pane.wholeDoc = pane.doc
	r := rand.New(rand.NewSource(seed))
	var log []string
	cmp := func(step int) {
		pane.settle()
		pane.follow()
		whole.Update(pane.doc, pane.o) // the folds as they are now
		got, want := dumpShown(pane.src.Current()), dumpShown(whole.Current())
		if got == want {
			return
		}
		gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
		for i := range min(len(gl), len(wl)) {
			if gl[i] != wl[i] {
				e := min(i+3, len(gl), len(wl))
				t.Fatalf("n=%d seed %d step %d: line %d differs after %v:\npatched %s\nwhole   %s", n, seed, step, i,
					log[max(0, len(log)-8):], strings.Join(gl[i:e], "\n        "), strings.Join(wl[i:e], "\n        "))
			}
		}
		t.Fatalf("n=%d seed %d step %d: %d lines patched, %d whole after %v", n, seed, step, len(gl), len(wl), log[max(0, len(log)-8):])
	}
	for step := 1; step <= steps; step++ {
		items := pane.doc.Items
		if len(items) == 0 {
			fx.edit(r, 0)
			pane.show(fx.sess.Doc(), nil)
			continue
		}
		it := items[r.Intn(len(items))]
		var err error
		switch k := r.Intn(14); {
		case k < 3:
			log = append(log, "mark")
			err = fx.sess.Mark(it.Content)
			pane.show(fx.sess.Doc(), nil)
		case k < 4:
			log = append(log, "unread")
			err = fx.sess.Mark(it.Content)
			pane.show(fx.sess.Doc(), nil)
		case k < 5:
			log = append(log, "unmark")
			err = fx.sess.Unmark(it.Content)
			pane.show(fx.sess.Doc(), nil)
		case k < 6:
			var bulk []reviewdoc.ContentID
			for _, x := range items {
				if x.NewPath == it.NewPath && x.OldPath == it.OldPath {
					bulk = append(bulk, x.Content)
				}
			}
			log = append(log, "bulk")
			_, err = fx.sess.MarkAll(bulk)
			pane.show(fx.sess.Doc(), nil)
		case k < 8:
			files := []int{r.Intn(n)}
			if r.Intn(3) == 0 {
				files = append(files, r.Intn(n))
			}
			log = append(log, fmt.Sprintf("agent edit %v", files))
			plan := fx.edit(r, files...)
			pane.show(plan.To(), plan)
		case k < 9:
			log = append(log, "read landing")
			if cur := pane.src.Current(); cur.Doc == pane.doc && !pane.src.Building() {
				if !pane.src.Patch(cur.Doc, pane.o, Change{Tail: -1, Names: []string{fx.name(r.Intn(n))}}) {
					t.Fatalf("step %d: read landing refused: %q", step, pane.src.Refusal())
				}
			}
		case k < 10:
			// a fold of one item, or fold-all (every item): to the shown
			// composite and the build under way (refoldItems)
			var cs []reviewdoc.ContentID
			if r.Intn(3) == 0 {
				log = append(log, "fold-all")
				for _, x := range items {
					if !pane.o.Fold[x.Content] {
						cs = append(cs, x.Content)
					}
				}
			} else {
				log = append(log, "fold")
				cs = []reviewdoc.ContentID{it.Content}
			}
			for _, c := range cs {
				if pane.o.Fold[c] {
					delete(pane.o.Fold, c)
				} else {
					pane.o.Fold[c], pane.o.FoldSig[c] = true, pane.src.Current().LiveSig(c)
				}
			}
			pane.src.RefoldItems(pane.o, cs)
		case k < 11:
			// cmd-R: laid out whole, now (a build under way is dropped)
			log = append(log, "cmd-R")
			pane.full++
			pane.src.Begin(pane.doc, pane.o)
		case k < 12:
			// a theme: the same document built again in slices
			log = append(log, "theme")
			if !pane.src.Building() {
				pane.full++
				pane.src.Begin(pane.doc, pane.o)
			}
		default:
			log = append(log, "frame")
			for i := 0; i < 1+r.Intn(3); i++ {
				pane.step(64 + r.Intn(512))
			}
		}
		if err != nil {
			t.Fatalf("step %d: %v", step, err)
		}
		if r.Intn(4) == 0 {
			pane.step(64 + r.Intn(512))
		}
		if os.Getenv("REV_TRACE") != "" {
			ban := revBanner
			t.Logf("step %d %s: building %v shown-is-newest %v | pane %q | whole %q", step, log[len(log)-1], pane.src.Building(), pane.src.Current().Doc == pane.doc, ban(pane.src.Current()), ban(whole.Current()))
		}
		if step%10 == 0 {
			cmp(step)
		}
	}
	cmp(steps + 1)
	t.Logf("n=%d seed %d: %d full builds", n, seed, pane.full)
}

func revBanner(x *Snapshot) string {
	if x.Len() > 0 && x.Item(0).Head != nil && x.Item(0).Head.Kind == view.HeadBanner {
		return x.Item(0).Head.Cells[0].Text
	}
	return "-"
}

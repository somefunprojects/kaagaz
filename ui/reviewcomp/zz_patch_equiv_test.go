package reviewcomp

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Promise (R103 Stage 0 part 3, 2): after any sequence of per-file
// updates, everything the pane shows equals what a full build shows. A
// patched source and a source built whole at every step, over random
// marks, unmarks, marks unread, bulk marks of a file and folds, compared
// by what each snapshot shows (dumpShown: every item as Item gives it, the
// counts and lists the frame reads, every lookup of every item), with the
// item IDs numbered in order of first sight (two sources name their rows
// apart).

// fixture is a review of n files, each with hunks changed regions (one
// item each: a Go file of one declaration per region), Go files and test
// files and docs (three lanes), the live documents of their texts, and a
// session over a store in memory. ver is each file's hunks' versions (an
// agent's edit bumps one: edit).
type fixture struct {
	t       *testing.T
	n       int
	hunks   int
	root    string
	base    string
	ver     [][]int
	extra   []bool
	sess    *reviewdoc.Session
	bufs    *lazyMemBuffers
	reloads int
	lagging []int
}

func (f *fixture) name(i int) string {
	switch i % 5 {
	case 3:
		return fmt.Sprintf("d%02d/f%05d_test.go", i/100, i)
	case 4:
		return fmt.Sprintf("d%02d/n%05d.md", i/100, i)
	}
	return fmt.Sprintf("d%02d/f%05d.go", i/100, i)
}

func (f *fixture) text(i int, changed bool) string {
	var b strings.Builder
	b.WriteString("package p\n\n")
	for h := 0; h < f.hunks; h++ {
		fmt.Fprintf(&b, "func F%d_%d() int {\n", i, h)
		for l := 0; l < 12; l++ {
			v := 0
			if changed {
				v = f.ver[i][h]
			}
			if v > 0 && l == 5 {
				fmt.Fprintf(&b, "\treturn %d // changed in file %d, version %d\n", l*h+i, i, v)
			} else {
				fmt.Fprintf(&b, "\t_ = %d\n", l)
			}
		}
		b.WriteString("\treturn 0\n}\n\n")
	}
	if changed && f.extra[i] {
		b.WriteString("func Extra() {}\n") // an item of its own
	}
	return b.String()
}

func newFixture(t *testing.T, n, hunks int) *fixture {
	t.Helper()
	f := &fixture{t: t, n: n, hunks: hunks, root: t.TempDir(), ver: make([][]int, n), extra: make([]bool, n)}
	for i := 0; i < n; i++ {
		f.ver[i] = make([]int, hunks)
		for h := range f.ver[i] {
			if (h+i)%3 != 2 {
				f.ver[i][h] = 1
			}
		}
		f.extra[i] = i%7 == 6
		p := filepath.Join(f.root, f.name(i))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f.text(i, false)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.base = gitCommitBase(t, f.root)
	texts := map[string]string{}
	for i := 0; i < n; i++ {
		texts[f.name(i)] = f.write(i)
	}
	f.bufs = &lazyMemBuffers{t: t, texts: texts, docs: map[string]*view.Document{}}
	t.Cleanup(func() {
		for _, vd := range f.bufs.docs {
			vd.Close()
		}
	})
	var err error
	if f.sess, err = reviewdoc.Open(reviewdoc.NewMemStore(), f.ledger(), reviewdoc.Options{}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) write(i int) string {
	s := f.text(i, true)
	if err := os.WriteFile(filepath.Join(f.root, f.name(i)), []byte(s), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fixture) ledger() *ledger.Ledger {
	cs, err := changeset.Load(context.Background(), f.root, f.base, "", changeset.Options{Git: diskGit})
	if err != nil {
		f.t.Fatal(err)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		f.t.Fatal(err)
	}
	return l
}

// edit is an agent's edit of file i (a hunk changed again, back to the
// base, or the extra declaration put in or taken out), its document read
// anew as the file's, and the review reloaded: the plan of the reload.
func (f *fixture) edit(r *rand.Rand, files ...int) *Reload { return f.editLag(r, false, files...) }

// editLag is edit; with lag, the files' documents stay as they were (an
// open buffer that has not brought the disk's change in yet: merge does).
func (f *fixture) editLag(r *rand.Rand, lag bool, files ...int) *Reload {
	for _, i := range files {
		if k := r.Intn(f.hunks + 1); k == f.hunks {
			f.extra[i] = !f.extra[i]
		} else if r.Intn(4) == 0 {
			f.ver[i][k] = 0
		} else {
			f.ver[i][k]++
		}
		s := f.write(i)
		f.bufs.texts[f.name(i)] = s
		if lag {
			f.lagging = append(f.lagging, i)
			continue
		}
		if vd := f.bufs.docs[f.name(i)]; vd != nil {
			vd.Close() // the file's document now: one with its text (a host's reopened tab)
			f.bufs.docs[f.name(i)] = view.NewDocument(s, buffer.Options{})
		}
	}
	from := f.sess.Doc()
	if err := f.sess.ReloadWith(f.ledger(), nil); err != nil {
		f.t.Fatal(err)
	}
	f.reloads++
	return PlanReload(from, f.sess.Doc())
}

// merge brings the lagging documents up to their files (editLag) and
// reloads the review, whose rows do not change.
func (f *fixture) merge() *Reload {
	for _, i := range f.lagging {
		if vd := f.bufs.docs[f.name(i)]; vd != nil {
			vd.Close() // the file's document now: one with its text
			f.bufs.docs[f.name(i)] = view.NewDocument(f.bufs.texts[f.name(i)], buffer.Options{})
		}
	}
	f.lagging = nil
	from := f.sess.Doc()
	if err := f.sess.ReloadWith(f.ledger(), nil); err != nil {
		f.t.Fatal(err)
	}
	f.reloads++
	return PlanReload(from, f.sess.Doc())
}

// patchFixture is newFixture's session and buffers.
func patchFixture(t *testing.T, n, hunks int) (*reviewdoc.Session, *lazyMemBuffers) {
	f := newFixture(t, n, hunks)
	return f.sess, f.bufs
}

// dumpShown is what snapshot s shows and answers, in words, its IDs
// numbered by first sight.
func dumpShown(s *Snapshot) string {
	var b strings.Builder
	num := map[view.ItemID]int{}
	id := func(x view.ItemID) int {
		if x == 0 {
			return 0
		}
		if _, ok := num[x]; !ok {
			num[x] = len(num) + 1
		}
		return num[x]
	}
	fmt.Fprintf(&b, "len %d folded %d heads %d drifted %d\n", s.Len(), s.Folded(), len(s.ItemHeads()), s.ReviewedDrifted())
	for i := 0; i < s.Len(); i++ {
		it := s.Item(i)
		sh := s.Shape(i)
		fmt.Fprintf(&b, "%d: id %d kind %d card %d folded %v/%v est %d", i, id(it.ID), it.Kind, id(it.Card), it.Folded, sh.Folded, it.EstLines)
		if j, ok := s.Index(it.ID); !ok || j != i {
			fmt.Fprintf(&b, " INDEX %d %v", j, ok)
		}
		if h := it.Head; h != nil {
			fmt.Fprintf(&b, " head %d wrap %v folded %v reviewed %v %d/%d lapsed %d", h.Kind, h.Wrap, h.Folded, h.Reviewed, h.Done, h.Total, h.Lapsed)
			for _, c := range h.Cells {
				fmt.Fprintf(&b, " [%d %q %d %q]", c.Role, c.Text, c.Mark, c.Action)
			}
		}
		if x := it.Text; x != nil {
			doc := x.Doc
			if doc == nil && x.EnsureDoc != nil {
				doc = x.EnsureDoc()
			}
			fmt.Fprintf(&b, " text path %q locked %q", x.Path, x.Locked)
			if doc != nil {
				snap := doc.Buf.Snapshot()
				if x.Window != nil {
					w, ok := x.Window(snap)
					fmt.Fprintf(&b, " window %v %+v", ok, w)
				} else {
					fmt.Fprintf(&b, " whole %q", snap.Text().String())
				}
				if x.Decor != nil {
					fmt.Fprintf(&b, " decor %+v", x.Decor(snap, 0, snap.Text().Len()))
				}
			}
		}
		if c := s.ItemOf(it.ID); c != nil {
			fmt.Fprintf(&b, " of %x state %d", c.Content[:4], c.State)
			if hd, ok := s.Head(c.Content); ok {
				fmt.Fprintf(&b, " headrow %d", id(hd))
			}
			for _, x := range s.Texts(c.Content) {
				fmt.Fprintf(&b, " text %d", id(x))
			}
			fmt.Fprintf(&b, " drift %v", s.Drifted(c.Content)) // R115: unseen counts are gone
		}
		if p := s.PathOf(it.ID); p != "" {
			fmt.Fprintf(&b, " live %q", p)
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "lanes %v\n", s.LaneHeads())
	live := slices.Clone(s.LiveItems())
	slices.SortFunc(live, func(a, c reviewdoc.ContentID) int { return strings.Compare(string(a[:]), string(c[:])) })
	fmt.Fprintf(&b, "live items %d %x\n", len(live), live)
	var files []string
	for _, x := range s.lives.All() {
		files = append(files, x.Doc.Buf.Snapshot().Text().String()[:20])
	}
	sort.Strings(files)
	fmt.Fprintf(&b, "lives %d\n", len(files))
	return b.String()
}

// equivSeq runs a random sequence of steps on a review of n files: a
// source patched at each step against one built whole.
func equivSeq(t *testing.T, n, hunks, steps, every int, seed int64) {
	equivRun(t, n, hunks, steps, every, seed, 0)
}

// equivRun is equivSeq with one step in edits an agent's edit of one to
// three files (0: none), and a read landing as often.
func equivRun(t *testing.T, n, hunks, steps, every int, seed int64, edits int) {
	fx := newFixture(t, n, hunks)
	sess, bufs := fx.sess, fx.bufs
	patched, whole := New(bufs), New(bufs)
	t.Cleanup(patched.Close)
	t.Cleanup(whole.Close)
	o := Options{Fold: map[reviewdoc.ContentID]bool{}, FoldSig: map[reviewdoc.ContentID][32]byte{}, FoldNotes: map[reviewdoc.ContentID]string{}}
	doc := sess.Doc()
	patched.Update(doc, o)
	r := rand.New(rand.NewSource(seed))
	cmp := func(step int, what string) {
		whole.Update(doc, o)
		got, want := dumpShown(patched.Current()), dumpShown(whole.Current())
		if got != want {
			gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
			if os.Getenv("EQUIV_DUMP") != "" {
				os.WriteFile(os.Getenv("EQUIV_DUMP")+".patched", []byte(got), 0o644)
				os.WriteFile(os.Getenv("EQUIV_DUMP")+".whole", []byte(want), 0o644)
			}
			for i := range min(len(gl), len(wl)) {
				if gl[i] != wl[i] {
					e := min(i+4, len(gl), len(wl))
					t.Fatalf("n=%d step %d (%s): line %d differs:\npatched %s\nwhole   %s", n, step, what, i, strings.Join(gl[i:e], "\n        "), strings.Join(wl[i:e], "\n        "))
				}
			}
			t.Fatalf("n=%d step %d (%s): %d lines patched, %d whole", n, step, what, len(gl), len(wl))
		}
	}
	cmp(0, "load")
	refused, why := 0, map[string]int{}
	defer func() {
		if edits > 0 {
			t.Logf("n=%d: %d reloads, %d patches refused %v", n, fx.reloads, refused, why)
		}
	}()
	for step := 1; step <= steps; step++ {
		items := doc.Items
		it := items[r.Intn(len(items))]
		var what string
		var err error
		if edits > 0 && r.Intn(edits) == 0 {
			files := []int{r.Intn(n)}
			for len(files) < 3 && r.Intn(2) == 0 {
				files = append(files, r.Intn(n))
			}
			lag := r.Intn(3) == 0
			plan := fx.editLag(r, lag, files...)
			what = fmt.Sprintf("agent edit of %v (documents lagging %v)", files, lag)
			if !lag && len(fx.lagging) > 0 && r.Intn(2) == 0 {
				if _, ok := patched.PatchReload(o, plan); !ok {
					refused++
					why[patched.Refusal()]++
					patched.Update(plan.To(), o)
				}
				plan = fx.merge()
				what += ", then the lagging documents merged"
			}
			if _, ok := patched.PatchReload(o, plan); !ok {
				refused++
				why[patched.Refusal()]++
				patched.Update(plan.To(), o)
			}
			doc = plan.To()
			if step%every == 0 || n <= 10 {
				cmp(step, what)
			}
			continue
		}
		if edits > 0 && r.Intn(edits) == 0 {
			// a read landing of a file: its segments made again
			what = "read landing"
			if !patched.Patch(doc, o, Change{Tail: -1, Names: []string{fx.name(r.Intn(n))}}) {
				t.Fatalf("step %d: a read landing's patch was refused", step)
			}
			if step%every == 0 || n <= 10 {
				cmp(step, what)
			}
			continue
		}
		switch k := r.Intn(10); {
		case k < 3:
			what, err = "mark", sess.Mark(it.Content)
		case k < 5:
			what, err = "unread", sess.Mark(it.Content)
		case k < 7:
			if !(it.State == reviewdoc.Reviewed) {
				what, err = "mark", sess.Mark(it.Content)
			} else {
				what, err = "unmark", sess.Unmark(it.Content)
			}
		case k < 8:
			var bulk []reviewdoc.ContentID
			for _, x := range items {
				if x.NewPath == it.NewPath && x.OldPath == it.OldPath {
					bulk = append(bulk, x.Content)
				}
			}
			what = "bulk"
			_, err = sess.MarkAll(bulk)
		default:
			what = "fold"
			var cs []reviewdoc.ContentID
			for j := 0; j < 1+r.Intn(3); j++ {
				c := items[r.Intn(len(items))].Content
				if o.Fold[c] {
					delete(o.Fold, c)
				} else {
					o.Fold[c], o.FoldSig[c] = true, patched.Current().LiveSig(c)
				}
				cs = append(cs, c)
			}
			patched.RefoldItems(o, cs)
			if step%every == 0 || n <= 10 {
				cmp(step, what)
			}
			continue
		}
		if err != nil {
			t.Fatalf("step %d %s: %v", step, what, err)
		}
		next := sess.Doc()
		rows, tail, ok := next.Since(doc.Gen())
		if !ok {
			t.Fatalf("step %d %s: the document does not say what changed since the last", step, what)
		}
		if !patched.Patch(next, o, Change{Rows: rows, Tail: tail}) {
			t.Fatalf("step %d %s: patch refused", step, what)
		}
		doc = next
		if step%every == 0 || n <= 10 {
			cmp(step, what)
		}
	}
	cmp(steps+1, "end")
}

func TestZZPatchEquivalence(t *testing.T) {
	for _, c := range []struct{ n, hunks, steps, every int }{
		{1, 3, 60, 1}, {10, 3, 200, 1}, {3, 40, 100, 1}, {500, 2, 120, 20}, {4000, 1, 40, 20},
	} {
		if testing.Short() && c.n > 500 {
			c.steps = 20
		}
		t.Run(fmt.Sprint(c.n), func(t *testing.T) {
			for seed := int64(1); seed <= 2; seed++ {
				equivSeq(t, c.n, c.hunks, c.steps, c.every, seed)
			}
		})
	}
}

// TestZZPatchReloadEquivalence: as TestZZPatchEquivalence, with agents'
// edits (reloads: items changed, gone, new; marks lapsing, the banner's
// count) and read landings among the marks and folds.
func TestZZPatchReloadEquivalence(t *testing.T) {
	for _, c := range []struct{ n, hunks, steps int }{{1, 3, 40}, {10, 3, 80}, {3, 40, 60}, {100, 2, 60}} {
		t.Run(fmt.Sprint(c.n), func(t *testing.T) {
			for seed := int64(1); seed <= 3; seed++ {
				equivRun(t, c.n, c.hunks, c.steps, 1, seed, 3)
			}
		})
	}
}

// Promise 4: a patch while a full build of the same document is under
// way shows at once on the composite shown; the build goes on, and its
// end, patched to the newest document in the same call (as the pane does:
// stepCode, refreshCode), equals a full build of that document. No state
// of a file older than one shown is shown after it.
func TestZZPatchMidBuild(t *testing.T) {
	fx := newFixture(t, 120, 2)
	src, whole := New(fx.bufs), New(fx.bufs)
	t.Cleanup(src.Close)
	t.Cleanup(whole.Close)
	o := Options{}
	doc := fx.sess.Doc()
	src.Update(doc, o)
	r := rand.New(rand.NewSource(7))
	for round := 0; round < 6; round++ {
		// a full build of the document shown (a Dismiss, a theme) in small
		// slices; a patch while it runs shows at once, and the build, older
		// at its end, is dropped and the newest built (as stepCode does:
		// Restarted), at most maxRestarts times; then patches wait for it
		src.Begin(doc, o)
		steps, restarts := 0, 0
		for {
			if src.Step(512, 0) {
				if !src.Restarted() {
					break
				}
				restarts++
				if restarts > maxRestarts {
					t.Fatalf("round %d: more than %d builds dropped in a row", round, maxRestarts)
				}
				src.Begin(doc, o) // the newest
				continue
			}
			steps++
			if steps%3 != 1 {
				continue
			}
			it := doc.Items[r.Intn(len(doc.Items))]
			var err error
			if it.State == reviewdoc.Reviewed {
				err = fx.sess.Unmark(it.Content)
			} else {
				err = fx.sess.Mark(it.Content)
			}
			if err != nil {
				t.Fatal(err)
			}
			next := fx.sess.Doc()
			rows, tail, ok := next.Since(src.Current().Doc.Gen())
			if !ok || !src.Patch(next, o, Change{Rows: rows, Tail: tail}) {
				if restarts >= maxRestarts && src.Refusal() == "a build under way: shown when it ends" {
					doc = next // shown when the build ends (below)
					continue
				}
				t.Fatalf("round %d: a mark mid-build was not patched on the composite shown (%q)", round, src.Refusal())
			}
			c := src.Current()
			if hd, _ := c.Head(it.Content); hd == 0 {
				t.Fatalf("round %d: the marked item has no head", round)
			}
			if got := c.ItemOf(mustHead(t, c, it.Content)).State == reviewdoc.Reviewed; got == (it.State == reviewdoc.Reviewed) {
				t.Fatalf("round %d: the composite shown does not show the mark at once", round)
			}
			doc = next
		}
		if steps < 3 {
			t.Fatalf("premise: the builds took %d steps", steps)
		}
		// the build's end shows its own (older) document: patched to the
		// newest at once, as stepCode's refreshCode does
		built := src.Current().Doc
		if built != doc {
			rows, tail, ok := doc.Since(built.Gen())
			if !ok || !src.Patch(doc, o, Change{Rows: rows, Tail: tail}) {
				t.Fatalf("round %d: the build's end could not be patched to the newest document (%q)", round, src.Refusal())
			}
		}
		whole.Update(doc, o)
		if got, want := dumpShown(src.Current()), dumpShown(whole.Current()); got != want {
			t.Fatalf("round %d: after the build and the patch to the newest, not what a full build shows", round)
		}
	}
}

func mustHead(t *testing.T, s *Snapshot, c reviewdoc.ContentID) view.ItemID {
	t.Helper()
	hd, ok := s.Head(c)
	if !ok {
		t.Fatal("no head")
	}
	return hd
}

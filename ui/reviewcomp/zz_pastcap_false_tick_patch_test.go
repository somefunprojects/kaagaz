package reviewcomp

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// The tab guard (ui/foldfile.go computeChangedFolded and
// zeroTextTabChanged) hashes a clean open tab against the load only for an
// item that NeedsTabGuard and IsPastCap; a clean tab within MaxFiles that
// lags a disk write is let through (a known limit, the review reloads by
// itself), on the ground that its file is live and binds again. When a
// patched review's count runs one short (a saved file kept uncounted by
// PatchFile), a file a rebuild places past the cap reads "not past" in the
// patch: with its clean tab lagging the load, its item is a copy the guard
// skips, so markItem / tickPlan accept a tick, and a ticked item is drawn
// done, over a tab whose bytes are not the load's, where a rebuild guards
// it and says "changed".

var pftFiles = []string{"a0.go", "a1.go", "a2.go", "a3.go", "a4.go", "a5.go", "z_end_test.go"}

func pftBody(i int, changed bool) string {
	if changed {
		return fmt.Sprintf("package p\n\nfunc F%[1]d(x int) int { return %[1]d }\n", i)
	}
	return fmt.Sprintf("package p\n\nfunc F%d() int { return 0 }\n", i)
}

type pftRig struct {
	t        *testing.T
	old, now map[string]string
	bufs     *memBuffers
	doc      *reviewdoc.Doc
	patched  *Source
	opts     Options
	refused  []bool
}

func newPFTRig(t *testing.T) *pftRig {
	r := &pftRig{t: t, old: map[string]string{}, now: map[string]string{}, opts: Options{MaxFiles: 4}}
	r.bufs = &memBuffers{docs: map[string]*view.Document{}}
	for i, p := range pftFiles {
		r.old[p] = pftBody(i, false)
		r.now[p] = pftBody(i, i <= 2) // a0 a1 a2 changed; a3.. not in the review yet
		r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
	}
	return r
}

func (r *pftRig) start() {
	r.doc = buildReviewDocWithDeletes(r.t, r.old, r.now)
	r.patched = New(r.bufs)
	r.t.Cleanup(r.patched.Close)
	r.patched.Update(r.doc, r.opts)
}

// typeIn gives file p's tab unsaved edits.
func (r *pftRig) typeIn(p, text string) {
	r.t.Helper()
	d := r.bufs.docs[p]
	s := d.Buf.Snapshot()
	n := s.Text().Len()
	cs, err := change.New(n, change.Replace{Start: n, End: n, Text: text})
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s.Rev(), Changes: cs}); err != nil {
		r.t.Fatal(err)
	}
	if !d.Modified() {
		r.t.Fatal("premise: typed tab not Modified")
	}
}

// save writes p's tab to disk: the file holds its text, the tab is clean.
func (r *pftRig) save(p string) {
	r.now[p] = r.bufs.docs[p].Buf.Snapshot().Text().String()
	r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
}

// diskWrite changes p on disk; lag: its clean tab has not taken it in yet.
func (r *pftRig) diskWrite(p string, i int, lag bool) {
	r.now[p] = pftBody(i, true)
	if !lag {
		r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
	}
}

// reload is the ui's: PatchReload, Update where it refuses.
func (r *pftRig) reload() {
	next := buildReviewDocWithDeletes(r.t, r.old, r.now)
	_, ok := r.patched.PatchReload(r.opts, PlanReload(r.doc, next))
	if !ok {
		r.patched.Update(next, r.opts)
	}
	r.refused = append(r.refused, !ok)
	r.doc = next
}

// unguarded reports whether the ui's tab guard lets item it of file p
// through with p's tab clean and unlike the load (foldfile.go:437, :494):
// it needs the guard, the tab is not Modified, and it is not past the cap.
func (r *pftRig) unguarded(s *Snapshot, it *reviewdoc.Item) (skip, differ bool) {
	d := r.bufs.docs[it.NewPath]
	differ = d.Buf.Snapshot().Text().String() != r.now[it.NewPath]
	skip = s.NeedsTabGuard(it.Content) && !d.Modified() && !s.IsPastCap(it.Content)
	return skip, differ
}

func (r *pftRig) item(p string) *reviewdoc.Item {
	for _, it := range r.doc.Items {
		if it.NewPath == p {
			return it
		}
	}
	r.t.Fatalf("premise: no item for %s", p)
	return nil
}

func TestZZPastCapFalseTickLaggingTabUnguarded(t *testing.T) {
	r := newPFTRig(t)
	r.typeIn("a0.go", "// typing\n") // a0: live, not counted
	r.start()
	r.save("a0.go") // a0 saved: counts now; the patch keeps it uncounted
	r.reload()
	r.diskWrite("a3.go", 3, false) // a3: the cap's last place (4 counted: a0..a3)
	r.reload()
	r.diskWrite("a4.go", 4, true) // a4 written on disk; its clean tab lags
	r.reload()

	it := r.item("a4.go")
	fresh := New(r.bufs)
	defer fresh.Close()
	fs := fresh.Update(r.doc, r.opts)
	if !fs.IsPastCap(it.Content) {
		t.Fatalf("premise: a rebuild places a4 past the cap (a0..a3 counted, MaxFiles 4)")
	}
	if skip, differ := r.unguarded(fs, it); skip || !differ {
		t.Fatalf("premise: rebuilt, a4's lagging clean tab is guarded (skip=%v differ=%v)", skip, differ)
	}
	ps := r.patched.Current()
	if skip, differ := r.unguarded(ps, it); skip && differ {
		t.Errorf("patched review (refused per reload %v): a4 is past the cap in a rebuild, yet reads IsPastCap=%v with a copy (NeedsTabGuard=%v HasCopy=%v) while its clean tab holds bytes unlike the load: the ui's tab guard skips it and a tick is taken, or drawn done, over them with no \"changed\"",
			r.refused, ps.IsPastCap(it.Content), ps.NeedsTabGuard(it.Content), ps.HasCopy(it.Content))
	}
}

// Control: with no saved file (a0 never had unsaved edits) the patch
// counts a0..a3 and a4 is past the cap, guarded, as in a rebuild.
func TestZZPastCapFalseTickControlNoSave(t *testing.T) {
	r := newPFTRig(t)
	r.start()
	r.diskWrite("a3.go", 3, false)
	r.reload()
	r.diskWrite("a4.go", 4, true)
	r.reload()
	it := r.item("a4.go")
	if skip, differ := r.unguarded(r.patched.Current(), it); skip || !differ {
		t.Errorf("control: a4's lagging clean tab unguarded in the patch (skip=%v differ=%v, refused %v)", skip, differ, r.refused)
	}
}

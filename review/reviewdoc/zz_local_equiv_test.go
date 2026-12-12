package reviewdoc

// Stage 0 (a mark settles only its items, Session.local): after any
// sequence of marks, unmarks, unread marks, dismissals, bulk marks and
// reloads, the session's document equals a full build (Build) from the
// marks the store holds, in everything the UI reads: items with their
// states, marks and lapsed marks, rows and their text, the marks, the
// lapsed row, the counts and the coverage sentence, Item and Shown.

import (
	"bytes"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

// equivGo is a Go file of n functions; v[i] changes function i's body.
func equivGo(n int, v []int) []byte {
	var b bytes.Buffer
	b.WriteString("package p\n\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "// F%d works.\nfunc F%d() int {\n\tx := %d\n\treturn x\n}\n\n", i, i, v[i])
	}
	return b.Bytes()
}

// equivScene is a random review: Go files of several functions (one item
// per declaration), a text file, an added and a deleted file, some files
// renamed (one onto another's old path: items of two files share a path),
// and, when broken, a change no item holds (the check fails: marks held
// unread). variant picks the target's bodies, so two variants of one
// scene share items and differ in others (marks of one lapse in the
// other).
func equivScene(t testing.TB, seed int64, variant int, broken bool) *ledger.Ledger {
	t.Helper()
	r := rand.New(rand.NewSource(seed))
	files := 2 + r.Intn(5)
	base, work := tree{}, tree{}
	funcs := make([]int, files)
	for f := 0; f < files; f++ {
		funcs[f] = 1 + r.Intn(4)
		p := fmt.Sprintf("p/f%d.go", f)
		bv, wv := make([]int, funcs[f]), make([]int, funcs[f])
		for i := range wv {
			bv[i] = i
			wv[i] = i
			if r.Intn(3) > 0 {
				wv[i] = 100 + i
			}
			if variant > 0 && r.Intn(3) == 0 {
				wv[i] = 1000*variant + i
			}
		}
		base[p], work[p] = equivGo(funcs[f], bv), equivGo(funcs[f], wv)
	}
	base["docs/a.txt"], work["docs/a.txt"] = []byte("one\ntwo\nthree\n"), []byte(fmt.Sprintf("one\n2 %d\nthree\n", variant))
	work["new.txt"] = []byte(fmt.Sprintf("added %d\n", r.Intn(2)))
	base["gone.txt"] = []byte("deleted\n")
	cs := synth(t, "base1", base, work)
	renamed := 0
	for _, f := range cs.Files {
		if f.Status == changeset.Modified && f.Content == changeset.Text && r.Intn(3) == 0 {
			f.Status, f.OldPath = changeset.Renamed, "was/"+f.NewPath
			if renamed > 0 {
				f.OldPath = "was/shared.go" // two renamed files from one old path
			}
			renamed++
		}
	}
	if broken {
		f := cs.Files[0]
		f.Changes = append(f.Changes, changeset.Change{Kind: changeset.KindHunk, Path: f.Path()})
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	if broken {
		// the change is in the change set and in no unit: coverage fails
		f := l.ChangeSet.Files[0]
		f.Changes = append(f.Changes, changeset.Change{Kind: changeset.KindHunk, Path: f.Path(), Old: []byte("x\n")})
	}
	return l
}

// equalDocs fails unless got (the session's) shows what want (a full build)
// shows.
func equalDocs(t *testing.T, what string, got, want *Doc) {
	t.Helper()
	fail := func(f string, a ...any) { t.Helper(); t.Fatalf("%s: "+f, append([]any{what}, a...)...) }
	if got.Scope != want.Scope || got.Ledger != want.Ledger || got.Task != want.Task || got.Summary != want.Summary || got.Facts != want.Facts {
		fail("scope, ledger or options differ")
	}
	if len(got.Items) != len(want.Items) {
		fail("%d items, want %d", len(got.Items), len(want.Items))
	}
	for i := range want.Items {
		if !reflect.DeepEqual(*got.Items[i], *want.Items[i]) {
			g, w := got.Items[i], want.Items[i]
			fail("item %d (%s) differs:\n got state %v mark %v lapsed %d\nwant state %v mark %v lapsed %d",
				i, w.Header.Title, g.State, g.Mark != nil, len(g.Lapsed), w.State, w.Mark != nil, len(w.Lapsed))
		}
		c := want.Items[i].Content
		gi, gok := got.Item(c)
		wi, wok := want.Item(c)
		if gok != wok || !reflect.DeepEqual(gi, wi) || got.Shown(c) != want.Shown(c) {
			fail("Item or Shown of item %d differ", i)
		}
	}
	if len(got.Rows) != len(want.Rows) {
		fail("%d rows, want %d", len(got.Rows), len(want.Rows))
	}
	for i := range want.Rows {
		if !reflect.DeepEqual(got.Rows[i], want.Rows[i]) {
			fail("row %d (%T) differs: %+v, want %+v", i, want.Rows[i], got.Rows[i], want.Rows[i])
		}
		if Text(RowLines(got.Rows[i])) != Text(RowLines(want.Rows[i])) {
			fail("row %d's text differs", i)
		}
	}
	if !reflect.DeepEqual(got.Marks, want.Marks) {
		fail("marks differ: %d, want %d", len(got.Marks), len(want.Marks))
	}
	if !reflect.DeepEqual(got.Orphans, want.Orphans) {
		fail("lapsed row differs: %d, want %d", len(got.Orphans), len(want.Orphans))
	}
	if gp, wp := got.Progress(), want.Progress(); gp != wp || gp.String() != wp.String() || wp != progressOf(want) || gp != progressOf(got) {
		fail("progress %+v, want %+v (counted %+v)", gp, wp, progressOf(got))
	}
	if (got.Covered() == nil) != (want.Covered() == nil) || got.Complete() != want.Complete() {
		fail("coverage differs")
	}
}

// fullOf is the full build of s's ledger from the marks store holds.
func fullOf(t *testing.T, s *Session, store Store) *Doc {
	t.Helper()
	s.mu.Lock()
	l, o := s.l, s.opt
	s.mu.Unlock()
	scope, err := Scope(l.ChangeSet)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := store.Marks(scope)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Build(l, ms, o)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestZZLocalMarksEqualAFullBuild(t *testing.T) {
	seeds := 60
	if testing.Short() {
		seeds = 25
	}
	for seed := int64(1); seed <= int64(seeds); seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			r := rand.New(rand.NewSource(seed * 7919))
			broken := seed%5 == 0
			ls := []*ledger.Ledger{equivScene(t, seed, 0, broken), equivScene(t, seed, 1, broken)}
			store := NewMemStore()
			clock := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
			// marks on variant 0 (whole: reviewed marks, held unread while
			// the check fails), some from a fold (never apply): lapsed in 1
			s0, err := Open(store, equivScene(t, seed, 0, false), Options{})
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range s0.Doc().Items {
				if r.Intn(2) == 0 {
					s0.Mark(it.Content)
				}
				if r.Intn(9) == 0 {
					m := newMark(s0.Doc(), it, clock)
					m.Repeat = ContentID{9}
					store.Put(m)
				}
			}
			cur := 1
			s, err := Open(store, ls[cur], Options{Task: "F1 and docs"})
			if err != nil {
				t.Fatal(err)
			}
			s.now = func() time.Time { clock = clock.Add(time.Second); return clock }
			if !s.Doc().fr.local {
				t.Fatal("premise: the build is local")
			}
			equalDocs(t, "open", s.Doc(), fullOf(t, s, store))
			for step := 0; step < 80; step++ {
				d := s.Doc()
				it := d.Items[r.Intn(len(d.Items))]
				var what string
				switch k := r.Intn(12); {
				case k < 4:
					what, _ = "mark", s.Mark(it.Content)
				case k < 6:
					what, _ = "unread", s.Mark(it.Content)
				case k < 8:
					what, _ = "unmark", s.Unmark(it.Content)
				case k < 9:
					var lapsed []ContentID
					for _, m := range d.Marks {
						if !d.fr.applies(&m) {
							lapsed = append(lapsed, m.Content)
						}
					}
					what = "dismiss"
					if len(lapsed) > 0 {
						s.Dismiss(lapsed[r.Intn(len(lapsed))])
					}
				case k < 11:
					var bulk []ContentID
					for _, x := range d.Items {
						if x.Header.Title == it.Header.Title || r.Intn(6) == 0 {
							bulk = append(bulk, x.Content)
						}
					}
					what = fmt.Sprintf("bulk of %d", len(bulk))
					s.MarkAll(bulk)
				default:
					cur = 1 - cur
					what = "reload"
					if err := s.Reload(ls[cur]); err != nil {
						t.Fatal(err)
					}
				}
				equalDocs(t, fmt.Sprintf("step %d (%s of %s)", step, what, it.Header.Title), s.Doc(), fullOf(t, s, store))
			}
		})
	}
}

// A mark never changes the document it was made on (the UI holds it).
func TestZZLocalMarkLeavesTheEarlierDocumentAlone(t *testing.T) {
	store := NewMemStore()
	s, err := Open(store, equivScene(t, 3, 1, false), Options{})
	if err != nil {
		t.Fatal(err)
	}
	before := s.Doc()
	snap := func(d *Doc) string {
		var b bytes.Buffer
		for _, r := range d.Rows {
			b.WriteString(Text(RowLines(r)))
		}
		fmt.Fprintf(&b, "%+v %d", d.Progress(), len(d.Marks))
		for _, it := range d.Items {
			fmt.Fprintf(&b, "%v%v%v", it.State, it.Mark != nil, len(it.Lapsed))
		}
		return b.String()
	}
	want := snap(before)
	items := slices.Clone(before.Items)
	for _, it := range items {
		s.Mark(it.Content)
	}
	for _, it := range items[:len(items)/2] {
		s.Unmark(it.Content)
	}
	if snap(before) != want {
		t.Fatal("marks changed the document they were made on")
	}
}

// heldStore reads its marks, then waits for release before returning them:
// a build that read the store while marks are made after the read.
type heldStore struct {
	*MemStore
	mu               sync.Mutex
	hold             bool
	entered, release chan struct{}
}

func (h *heldStore) Marks(scope string) ([]Mark, error) {
	ms, err := h.MemStore.Marks(scope)
	h.mu.Lock()
	hold, release := h.hold, h.release
	h.hold = false
	h.mu.Unlock()
	if hold {
		h.entered <- struct{}{}
		<-release
	}
	return ms, err
}

// Marks made while a reload builds (after it read the store) are in the
// reloaded document, as a full build of the store shows them; neither the
// marks nor Doc wait for the build.
func TestZZLocalMarksDuringAReloadAreCarriedIn(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			r := rand.New(rand.NewSource(seed))
			broken := seed%4 == 0
			ls := []*ledger.Ledger{equivScene(t, seed, 0, broken), equivScene(t, seed, 1, broken)}
			store := &heldStore{MemStore: NewMemStore(), entered: make(chan struct{})}
			s, err := Open(store, ls[0], Options{})
			if err != nil {
				t.Fatal(err)
			}
			for round := 0; round < 4; round++ {
				store.mu.Lock()
				store.hold, store.release = true, make(chan struct{})
				release := store.release
				store.mu.Unlock()
				done := make(chan error, 1)
				go func() { done <- s.Reload(ls[(round+1)%2]) }()
				<-store.entered
				for k := 0; k < 6; k++ {
					t0 := time.Now()
					d := s.Doc()
					it := d.Items[r.Intn(len(d.Items))]
					switch r.Intn(3) {
					case 0:
						s.Mark(it.Content)
					case 1:
						s.Mark(it.Content)
					default:
						s.Unmark(it.Content)
					}
					if el := time.Since(t0); el > 2*time.Second {
						t.Fatalf("a mark waited %v for the build", el)
					}
				}
				close(release)
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				equalDocs(t, fmt.Sprintf("round %d", round), s.Doc(), fullOf(t, s, store))
			}
		})
	}
}

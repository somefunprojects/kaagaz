package mbuf

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

var (
	threeSeeds = flag.Int("mb.seeds", 40, "seeds of TestThreeSides")
	threeSteps = flag.Int("mb.steps", 40, "steps per seed of TestThreeSides")
)

// fileDisk is a host of real documents over files in a directory: what the
// workspace is to a multibuffer, with the file store's watch and the
// document's reload and merge (R39, R40a) as they are.
type fileDisk struct {
	dir  string
	docs map[string]*view.Document
	sess *history.Session // its own: seeds run side by side (history.Session)
}

func (f *fileDisk) Name(p string) (string, error) { return path.Clean(p), nil }
func (f *fileDisk) Release(string)                {}
func (f *fileDisk) Open(p string) *view.Document  { return f.docs[p] }
func (f *fileDisk) Copy(p string) (string, error) {
	b, err := os.ReadFile(filepath.Join(f.dir, p))
	return string(b), err
}

func (f *fileDisk) Acquire(p string) (*view.Document, error) {
	if d := f.docs[p]; d != nil {
		return d, nil
	}
	d, err := view.OpenDocument(context.Background(), filestore.Local{Poll: time.Hour}, filepath.Join(f.dir, p), buffer.Options{})
	if err != nil {
		return nil, err
	}
	if f.sess == nil {
		f.sess = history.NewSession()
	}
	d.Hist.SetSession(f.sess)
	f.docs[p] = d
	return d, nil
}

var font = port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}

// Edits from three sides at random (note 06 plan, step 3), many seeds: the
// person types in an excerpt, types in the file's tab, and a plain process
// writes the file on disk (a reload while the buffer is clean, a quiet
// merge while it has unsaved edits; now and then the person saves). After
// every step:
//   - each excerpt shows exactly the lines its markers and counts bound, less
//     the lines the excerpts just above it on the same buffer show (the
//     clip, worked out here from the markers on its own), with "shown
//     above" when none are left and "text deleted" when a focus lost its
//     text: what the List painted is that, line for line;
//   - every character the person typed is in the buffer, once;
//   - text typed in an excerpt is shown in that excerpt.
func TestThreeSides(t *testing.T) {
	seeds, steps := *threeSeeds, *threeSteps
	if testing.Short() {
		seeds = min(seeds, 8)
	}
	for seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			threeSides(t, int64(seed), steps)
		})
	}
}

// sides is a multibuffer over two real files with a List and the first
// file's tab, each painted on a text surface: what the randomized tests
// drive.
type sides struct {
	dir    string
	files  []string
	disk   *fileDisk
	m      *MB
	l      *view.List
	sf     *textsurface.Surface
	tabDoc *view.Document
	tab    *view.Editor
	tabSf  *textsurface.Surface
	now    time.Time
	log    []string
	fail   func(format string, args ...any)
}

// newSides makes the files, random entries (mostly f0.go, so consecutive
// excerpts of one file overlap) and the views; t's cleanup closes them.
func newSides(t *testing.T, seed int64, rnd *rand.Rand) *sides {
	s := &sides{dir: t.TempDir(), files: []string{"f0.go", "f1.go"}}
	s.fail = func(format string, args ...any) {
		t.Helper()
		t.Fatalf("seed %d, after:\n  %s\n%s", seed, strings.Join(s.log, "\n  "), fmt.Sprintf(format, args...))
	}
	for i, f := range s.files {
		var b strings.Builder
		for j := 1; j <= 24; j++ {
			fmt.Fprintf(&b, "f%d line %d\n", i, j)
		}
		if err := os.WriteFile(filepath.Join(s.dir, f), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.disk = &fileDisk{dir: s.dir, docs: map[string]*view.Document{}}
	t.Cleanup(func() {
		for _, d := range s.disk.docs {
			d.WaitSave()
			d.Close()
		}
	})
	var es []Entry
	for k := range 3 + rnd.Intn(3) {
		f := s.files[0]
		if rnd.Intn(4) == 0 {
			f = s.files[1]
		}
		first := 1 + rnd.Intn(18)
		c := &Code{Path: f, Ranges: []Lines{{first, first + rnd.Intn(4)}}, Before: rnd.Intn(3), After: rnd.Intn(3)}
		if rnd.Intn(4) == 0 {
			a := c.Ranges[0].Last + 2 + rnd.Intn(3)
			c.Ranges = append(c.Ranges, Lines{a, a + rnd.Intn(2)})
		}
		es = append(es, Entry{Key: fmt.Sprintf("h%d", k), Head: &view.HeadRow{Kind: view.HeadNotice, Cells: []view.HeadCell{{Text: fmt.Sprintf("h%d", k)}}}},
			Entry{Key: fmt.Sprintf("c%d", k), Code: c})
	}
	s.m = New(s.disk)
	t.Cleanup(s.m.Close) // runs before the documents' cleanup (LIFO)
	s.m.Set(es)
	s.l = view.NewList(s.m, font)
	t.Cleanup(s.l.Close)
	s.sf = textsurface.New(s.l, textsurface.Options{Cols: 200, Rows: 400})
	s.tabDoc, _ = s.disk.Acquire(s.files[0])
	s.tab = view.NewEditor(s.tabDoc, font)
	t.Cleanup(s.tab.Close)
	s.tabSf = textsurface.New(s.tab, textsurface.Options{Cols: 120, Rows: 40})
	s.now = time.Unix(1_000_000, 0)
	s.frame()
	return s
}

func (s *sides) frame() {
	s.now = s.now.Add(time.Second)
	s.sf.Frame(s.now)
	s.tabSf.Frame(s.now)
}

// settle merges disk changes into unsaved edits (as the workspace does)
// until every document is quiet, then paints.
func (s *sides) settle() {
	end := time.Now().Add(10 * time.Second)
	for {
		busy := false
		for _, d := range s.disk.docs {
			if d.CanMergeDisk() {
				d.MergeDisk(view.Agent)
			}
			st, _ := d.Status()
			busy = busy || d.Busy() || d.CanMergeDisk() || st == view.SaveDiskChanged
		}
		if !busy {
			break
		}
		if time.Now().After(end) {
			s.fail("the documents did not settle")
		}
		time.Sleep(time.Millisecond)
	}
	s.frame()
}

// diskWrite has a plain process change a file on disk (diskEdit) and the
// document look at it. merged: the document had unsaved edits.
func (s *sides) diskWrite(t *testing.T, rnd *rand.Rand, step int) (merged bool) {
	f := s.files[rnd.Intn(len(s.files))]
	if rnd.Intn(4) > 0 {
		f = s.files[0]
	}
	b, err := os.ReadFile(filepath.Join(s.dir, f))
	if err != nil {
		t.Fatal(err)
	}
	nl, what := diskEdit(rnd, strings.SplitAfter(string(b), "\n"), step)
	if err := os.WriteFile(filepath.Join(s.dir, f), []byte(strings.Join(nl, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	s.log = append(s.log, fmt.Sprintf("disk %s: %s", f, what))
	if d := s.disk.docs[f]; d != nil {
		merged = d.Modified()
		d.CheckDisk()
	}
	s.settle()
	return merged
}

// save saves every document with unsaved edits.
func (s *sides) save() {
	for _, d := range s.disk.docs {
		if d.Modified() {
			d.Save(false)
			d.WaitSave()
		}
	}
	s.log = append(s.log, "save")
	s.settle()
}

// windowOf is the window entry key is to show now.
func (s *sides) windowOf(key string) win {
	for _, w := range expectWindows(s.m) {
		if w.key == key {
			return w
		}
	}
	return win{}
}

// allText is the text of every open document.
func (s *sides) allText() string {
	var all strings.Builder
	for _, f := range s.files {
		if d := s.disk.docs[f]; d != nil {
			all.WriteString(d.Buf.Snapshot().Text().String())
		}
	}
	return all.String()
}

func threeSides(t *testing.T, seed int64, steps int) {
	rnd := rand.New(rand.NewSource(seed))
	s := newSides(t, seed, rnd)
	m, l, sf, tab, tabSf, tabDoc, fail := s.m, s.l, s.sf, s.tab, s.tabSf, s.tabDoc, s.fail
	frame, settle := s.frame, s.settle
	var typed []string // tokens the person typed
	var seen [4]int    // steps that showed: a hidden item, a clipped one, a "text deleted"; merges into unsaved edits

	for step := range steps {
		tok := fmt.Sprintf("<%d>", step)
		didType := false
		ownKey := "" // the excerpt typed in: the only one whose counts may change
		counts := map[string][2]int{}
		for k, lv := range m.lives {
			b, a := lv.X.Context()
			counts[k] = [2]int{b, a}
		}
		switch op := rnd.Intn(10); {
		case op < 4: // type in an excerpt
			ws := expectWindows(m)
			var ok []int
			for i, w := range ws {
				if w.live && !w.hide {
					ok = append(ok, i)
				}
			}
			if len(ok) == 0 {
				continue
			}
			w := ws[ok[rnd.Intn(len(ok))]]
			text := w.doc.Buf.Snapshot().Text()
			line := w.first + rnd.Intn(w.last-w.first+1)
			at := text.LineStart(line)
			if rnd.Intn(2) == 0 {
				at = text.LineEnd(line)
			}
			if rnd.Intn(3) == 0 {
				tok = "\n" + tok
			}
			l.FocusItem(sf, w.id)
			ed := l.EditorOf(w.id)
			if ed == nil {
				fail("excerpt %s has no editor", w.key)
			}
			ed.SelectRange(sf, at, at)
			sf.Type(tok)
			didType = true
			ownKey = w.key
			s.log = append(s.log, fmt.Sprintf("type %q in excerpt %s at line %d", tok, w.key, line+1))
			frame()
			if w2 := expectWindows(m)[slices.IndexFunc(ws, func(x win) bool { return x.key == w.key })]; !shows(w2, strings.TrimPrefix(tok, "\n")) {
				fail("excerpt %s does not show %q, typed in it: lines %d-%d of\n%s", w.key, tok, w2.first+1, w2.last+1, w2.doc.Buf.Snapshot().Text().String())
			}
		case op < 6: // type in the file's tab
			text := tabDoc.Buf.Snapshot().Text()
			line := rnd.Intn(text.LineCount())
			at := text.LineStart(line)
			if rnd.Intn(2) == 0 {
				at = text.LineEnd(line)
			}
			if rnd.Intn(3) == 0 {
				tok += "\n"
			}
			tab.SelectRange(tabSf, at, at)
			tabSf.Type(tok)
			didType = true
			s.log = append(s.log, fmt.Sprintf("type %q in the tab at line %d", tok, line+1))
			frame()
		case op < 9: // a plain process writes a file on disk
			if s.diskWrite(t, rnd, step) {
				seen[3]++
			}
		default: // the person saves
			s.save()
		}
		if didType {
			typed = append(typed, strings.Trim(tok, "\n"))
		}
		settle()
		check(t, m, l, fail, &seen)
		for k, lv := range m.lives {
			b, a := lv.X.Context()
			was := counts[k]
			if k == ownKey && b >= was[0] && a >= was[1] || [2]int{b, a} == was {
				continue
			}
			fail("excerpt %s: its counts went from %v to %v (typed in: %q)", k, was, [2]int{b, a}, ownKey)
		}
		all := s.allText()
		for _, tk := range typed {
			if strings.Count(all, tk) != 1 {
				fail("typed %q is in the buffers %d times:\n%s", tk, strings.Count(all, tk), all)
			}
		}
	}
	t.Logf("item-steps: hidden %d, clipped %d, text deleted %d; disk writes merged into unsaved edits %d", seen[0], seen[1], seen[2], seen[3])
}

// diskEdit changes lines as another program would. It does not change or
// delete a line that holds something the person typed and saved (that
// would be the agent's edit of saved text, not a lost keystroke).
func diskEdit(rnd *rand.Rand, ls []string, step int) ([]string, string) {
	if len(ls) > 0 && ls[len(ls)-1] == "" {
		ls = ls[:len(ls)-1]
	}
	free := func(a, b int) bool {
		for _, s := range ls[a:b] {
			if strings.Contains(s, "<") {
				return false
			}
		}
		return true
	}
	n := len(ls)
	for range 20 {
		switch rnd.Intn(4) {
		case 0, 1: // insert lines
			at, k := rnd.Intn(n+1), 1+rnd.Intn(2)
			var add []string
			for j := range k {
				add = append(add, fmt.Sprintf("disk %d.%d\n", step, j))
			}
			return slices.Insert(ls, at, add...), fmt.Sprintf("insert %d lines before line %d", k, at+1)
		case 2: // delete lines
			if n < 4 {
				continue
			}
			at, k := rnd.Intn(n), 1+rnd.Intn(4)
			k = min(k, n-at)
			if !free(at, at+k) {
				continue
			}
			return slices.Delete(ls, at, at+k), fmt.Sprintf("delete lines %d-%d", at+1, at+k)
		case 3: // rewrite a line
			if n == 0 {
				continue
			}
			at := rnd.Intn(n)
			if !free(at, at+1) {
				continue
			}
			ls[at] = fmt.Sprintf("rewritten %d\n", step)
			return ls, fmt.Sprintf("rewrite line %d", at+1)
		}
	}
	return slices.Insert(ls, n, fmt.Sprintf("disk %d\n", step)), "append a line"
}

// win is what an item is to show, worked out from the excerpt's markers
// and counts and the order of the items, apart from the window code.
type win struct {
	key         string
	id          view.ItemID
	doc         *view.Document
	live, hide  bool
	where       string // hide: what the note says ("" is shown above)
	folded      bool   // a folded head hides it (job B): hide is set too
	first, last int    // lines shown (hide: where the item is)
	note        string
	noteAt      int
	undoNote    string // a refused undo's note, under the last line
}

// expectWindows works out each code entry's window at its buffer's head,
// by sets of lines: within a run of consecutive live entries of one
// document, an item with a later one around it on both sides shows nothing
// ("shown below"); any other shows its lines less those the items above it
// show, which must leave one run of lines. An item counts for another only
// if it is not folded away, or the same fold hides both.
func expectWindows(m *MB) []win {
	var out []win
	type member struct {
		at    int // in out
		hider string
		f, l  int
	}
	var run []member
	var runDoc *view.Document
	flush := func() {
		for i, a := range run {
			// as the reader would see it with a's fold open (if any)
			in := func(o member) bool { return o.hider == "" || o.hider == a.hider }
			inside := func(k int) bool {
				for _, o := range run[k+1:] {
					if in(o) && o.f < run[k].f && o.l > run[k].l {
						return true
					}
				}
				return false
			}
			w := &out[a.at]
			above := map[int]bool{}
			for k, o := range run[:i] {
				if in(o) && !inside(k) {
					for ln := o.f; ln <= o.l; ln++ {
						above[ln] = true
					}
				}
			}
			if inside(i) {
				w.hide, w.first = true, a.l
				n := 0
				for ln := a.f; ln <= a.l; ln++ {
					if above[ln] {
						n++
					}
				}
				w.where = map[bool]string{true: "shown above", false: "shown above and below"}[n == a.l-a.f+1]
				if n == 0 {
					w.where = "shown below"
				}
				continue
			}
			first, last := -1, -1
			for ln := a.f; ln <= a.l; ln++ {
				if !above[ln] {
					if first < 0 {
						first = ln
					}
					if last >= 0 && last != ln-1 {
						panic(fmt.Sprintf("the clip of %s leaves two runs of lines", w.key))
					}
					last = ln
				}
			}
			if first < 0 {
				w.hide, w.first = true, a.l
				continue
			}
			w.first, w.last = first, last
		}
		run, runDoc = nil, nil
	}
	for _, e := range m.es {
		if e.Code == nil {
			continue
		}
		id, _ := m.ID(e.Key)
		w := win{key: e.Key, id: id}
		lv := m.lives[e.Key]
		var f, last int
		ok := lv != nil
		var snap *buffer.Snapshot
		if ok {
			snap = lv.Doc.Buf.Snapshot()
			f, last, ok = lv.lines(snap)
		}
		if lv == nil {
			flush()
			out = append(out, w)
			continue
		}
		if !ok { // not in the buffer now: in the run, showing nothing
			out = append(out, w)
			continue
		}
		if runDoc != lv.Doc {
			flush()
			runDoc = lv.Doc
		}
		w.live, w.doc, w.first, w.last = true, lv.Doc, f, last
		w.note, w.noteAt = lv.deleted(snap)
		w.undoNote = lv.noteOf(snap)
		run = append(run, member{at: len(out), hider: m.hidden[e.Key], f: f, l: last})
		out = append(out, w)
	}
	flush()
	for k := range out {
		if out[k].live && m.hidden[out[k].key] != "" {
			out[k].hide, out[k].folded = true, true
		}
	}
	return out
}

// foldedLines is "N lines" of the code entries after head i up to the next
// head: the lines their windows show (the clip and "shown above" applied).
func foldedLines(m *MB, i int) string {
	n := 0
	for _, e := range m.es[i+1:] {
		if e.Head != nil {
			break
		}
		if lv := m.lives[e.Key]; lv != nil {
			if w, ok := lv.window(lv.Doc.Buf.Snapshot()); ok && !w.Hide {
				n += w.Last - w.First + 1
			}
		}
	}
	return count(n, "line")
}

func shows(w win, tok string) bool {
	if !w.live || w.hide {
		return false
	}
	text := w.doc.Buf.Snapshot().Text()
	return strings.Contains(text.Slice(text.LineStart(w.first), text.LineEnd(w.last)).String(), tok)
}

// check compares what the List painted with what each item is to show.
func check(t *testing.T, m *MB, l *view.List, fail func(string, ...any), seen *[4]int) {
	t.Helper()
	ws := expectWindows(m)
	for _, w := range ws {
		switch {
		case w.folded:
		case w.hide:
			seen[0]++
		case w.live && func() bool { f, _, _ := m.lives[w.key].X.Lines(w.doc.Buf.Snapshot()); return f < w.first }():
			seen[1]++
		}
		if w.note != "" {
			seen[2]++
		}
	}
	var want []string
	k := 0
	for i, e := range m.es {
		if e.Head != nil {
			switch {
			case m.hidden[e.Key] != "":
			case m.folded[e.Key] && i+1 < len(m.es) && m.es[i+1].Head == nil:
				want = append(want, "note: "+e.Head.Cells[0].Text+" ⋯ "+foldedLines(m, i)+" · unfold")
			case i+1 < len(m.es) && m.es[i+1].Head == nil:
				want = append(want, "note: "+e.Head.Cells[0].Text+" fold") // the open head's chevron, named last
			default:
				want = append(want, "note: "+e.Head.Cells[0].Text)
			}
			continue
		}
		w := ws[k]
		k++
		if !w.live {
			fail("excerpt %s is not live: %v", w.key, m.states[w.key])
		}
		if w.folded {
			continue
		}
		note := func() {
			if w.note != "" {
				want = append(want, "  · "+w.note)
			}
		}
		if w.hide {
			note()
			want = append(want, "  · "+cmp.Or(w.where, "shown above"))
			continue
		}
		text := w.doc.Buf.Snapshot().Text()
		for i := w.first; i <= w.last; i++ {
			want = append(want, fmt.Sprintf("    %d\t%s", i+1, strings.TrimRight(text.Line(i).String(), "\r\n")))
			if i == max(w.first, min(w.noteAt, w.last)) {
				note()
			}
		}
		if w.undoNote != "" {
			want = append(want, "  · "+w.undoNote)
		}
	}
	got := l.Dump()
	if !slices.Equal(got, want) {
		fail("the list shows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

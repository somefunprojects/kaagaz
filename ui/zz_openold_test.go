package ui

// Open Old Version (CmdOpenOld, oldversion.go): a review item's file as it
// was at the base, read-only, in the other side, at the item, the removed
// lines washed red; never a file, never shown once it is not the base.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

type oldRig struct {
	t    *testing.T
	l    *Loop
	w    *Workspace
	s    *surface
	root string
	dir  string
	base string
}

const oldBigLines = 5000

func oldBigBase() string {
	var b strings.Builder
	for i := range oldBigLines {
		fmt.Fprintf(&b, "line %04d\n", i)
	}
	return b.String()
}

// oldBigNew: lines 2500..2502 removed, 4000 replaced, two lines added after 100.
func oldBigNew() string {
	ls := strings.SplitAfter(oldBigBase(), "\n")
	ls = ls[:len(ls)-1]
	ls[4000] = "line 4000 changed\n"
	ls = slices.Delete(ls, 2500, 2503)
	ls = slices.Insert(ls, 101, "added a\n", "added b\n")
	return strings.Join(ls, "")
}

func oldMulti(drop ...int) string {
	var b strings.Builder
	for i := range 60 {
		if !slices.Contains(drop, i) {
			fmt.Fprintf(&b, "multi %02d\n", i)
		}
	}
	return b.String()
}

var oldRen = "rename one\nrename two\nrename three\nrename four\nrename five\nrename six\nrename seven\nrename eight\n"

const oldCRLF = "keep\r\nold one\r\nlone\rcr\r\nbad \xff\xfe byte\nlast\r\n"

func newOldRig(t *testing.T) *oldRig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	commit, err := NewScratchWorkspace(root, map[string]string{
		"a.go": "package a\n", "big.txt": oldBigBase(), "gone.txt": "gone one\ngone two\n",
		"multi.txt": oldMulti(), "ren_old.txt": oldRen, "crlf.txt": oldCRLF, "bin.dat": "bin\x00base\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"big.txt": oldBigNew(), "multi.txt": oldMulti(3, 4, 30, 50),
		"new.txt": "brand new\n", "ren_new.txt": strings.Replace(oldRen, "rename eight", "rename EIGHT", 1),
		"crlf.txt": strings.Replace(oldCRLF, "old one", "new one", 1), "bin.dat": "bin\x00head\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"gone.txt", "ren_old.txt"} {
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Base: commit, Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	r := &oldRig{t: t, l: l, w: l.W, root: root, dir: dir, base: commit}
	r.s = newSurface(t, l.W)
	r.w.Event(r.s.h, port.FocusEvent{Focused: true})
	r.s.settle()
	r.s.until("the review", func() bool {
		return r.w.CodeView() && r.w.rv.shown != nil && len(r.w.rv.shown.Items) >= 6 && !r.w.Busy()
	})
	return r
}

func (r *oldRig) frames() {
	for range 3 {
		r.s.frame()
	}
}

// item is the first review item whose base path is path and, if line >= 0,
// that has a line part at base line line.
func (r *oldRig) item(path string, line int) *reviewdoc.Item {
	r.t.Helper()
	for _, it := range r.w.rv.shown.Items {
		if it.OldPath != path && !(path == "" || it.NewPath == path && it.OldPath == "") {
			continue
		}
		if line < 0 {
			return it
		}
		for _, e := range it.Excerpts {
			for _, pt := range e.Parts {
				if pt.Lines && pt.BaseLine == line {
					return it
				}
			}
		}
	}
	var have []string
	for _, it := range r.w.rv.shown.Items {
		have = append(have, it.OldPath+">"+it.NewPath)
	}
	r.t.Fatalf("no item of %s at base line %d; items %v", path, line, have)
	return nil
}

func (r *oldRig) open(it *reviewdoc.Item) {
	r.t.Helper()
	r.w.toReview(r.s.h)
	r.w.openOldOf(r.s.h, it)
	r.frames()
}

func (r *oldRig) olds() []*mbPane {
	var out []*mbPane
	for _, p := range r.w.results() {
		if p.by == byOld {
			out = append(out, p)
		}
	}
	return out
}

func (r *oldRig) only() *mbPane {
	r.t.Helper()
	ps := r.olds()
	if len(ps) != 1 {
		r.t.Fatalf("%d old-version tabs, want 1 (%q)", len(ps), r.w.Message())
	}
	return ps[0]
}

// caretLine is the line of the old tab's caret, and its item's editor.
func (r *oldRig) caretLine(p *mbPane) int {
	r.t.Helper()
	id, _ := p.m.ID(byOld)
	ed := p.list.EditorOf(id)
	if ed == nil {
		r.t.Fatal("the old version's item has no editor after frames")
	}
	snap := ed.Doc.Buf.Snapshot()
	return snap.Text().OffsetToPoint(ed.Selections().Main().Head).Line
}

// washed is every line the old tab paints red.
func oldWashed(p *mbPane) []int {
	it := p.m.Snapshot().Item(0).Text
	snap := it.Doc.Buf.Snapshot()
	text := snap.Text()
	var out []int
	for _, sp := range it.Decor(snap, 0, text.Len()) {
		if sp.LineBg == 0 {
			continue
		}
		for l := text.OffsetToPoint(sp.From).Line; l <= text.OffsetToPoint(max(sp.From, sp.To-1)).Line; l++ {
			out = append(out, l)
		}
	}
	return out
}

func oldSpan(a, b int) []int {
	var out []int
	for i := a; i < b; i++ {
		out = append(out, i)
	}
	return out
}

func TestOpenOldIsNoFileByConstruction(t *testing.T) {
	r := newOldRig(t)
	r.open(r.item("big.txt", 2500))
	p := r.only()
	if p.title != "old: big.txt" || p.name() != "old: big.txt" {
		t.Errorf("title %q", p.title)
	}
	snap := p.m.Snapshot()
	if snap.Len() != 1 {
		t.Fatalf("%d items, want the one text item", snap.Len())
	}
	it := snap.Item(0)
	if it.Text == nil || it.Text.Path != "" || it.Text.Locked == "" || it.Text.Doc.ReadOnlyReason() == "" {
		t.Fatalf("item: path %q locked %q", it.Text.Path, it.Text.Locked)
	}
	if p.m.PathOf(it.ID) != "" || len(p.m.Files()) != 0 {
		t.Errorf("the multibuffer names a file: %q %v", p.m.PathOf(it.ID), p.m.Files())
	}
	if _, _, ok := p.m.TargetOf(it.ID); ok {
		t.Error("TargetOf has a file")
	}
	for name, tb := range r.w.tabs {
		if tb.doc == it.Text.Doc {
			t.Errorf("the old document is the workspace's tab %q", name)
		}
	}
	if got := r.w.Focus(); got != "results" {
		t.Errorf("Focus %q", got)
	}
	if v := r.w.reviewTab(); v == nil || r.w.whereIs(v) == r.w.whereIs(r.w.resultsTab(p)) {
		t.Error("the old version is not beside the review")
	}
	if want := oldBigBase(); it.Text.Doc.Buf.Snapshot().Text().String() != want {
		t.Error("the document is not the base text")
	}
}

func TestOpenOldNothingWritesOrTakesItForTheFile(t *testing.T) {
	r := newOldRig(t)
	r.open(r.item("big.txt", 2500))
	p := r.only()
	doc := p.m.Snapshot().Item(0).Text.Doc
	disk := func() string {
		b, _ := os.ReadFile(filepath.Join(r.root, "big.txt"))
		return string(b)
	}
	was, onDisk := oldBigBase(), disk()
	d := r.s.driver()
	for name, act := range map[string]func(){
		"typed":   func() { d.Type("zz") },
		"pasted":  func() { r.w.Event(r.s.h, port.PasteEvent{Text: "pasted"}) },
		"enter":   func() { d.Key(port.KeyEnter, 0) },
		"tab":     func() { d.Key(port.KeyTab, 0) },
		"delete":  func() { d.Key(port.KeyBackspace, 0) },
		"cut":     func() { d.Chord('X', 0) },
		"undo":    func() { d.Chord('Z', 0) },
		"save":    func() { r.w.Run(r.s.h, CmdSave) },
		"comment": func() { r.w.Run(r.s.h, CmdComment) },
		"rename":  func() { r.w.Run(r.s.h, CmdRename) },
		"def":     func() { r.w.Run(r.s.h, CmdDefinition) },
		"refs":    func() { r.w.Run(r.s.h, CmdReferences) },
		"follow":  func() { r.w.Run(r.s.h, CmdFollow) },
		"enter file": func() {
			r.w.Run(r.s.h, CmdMbEnter)
		},
	} {
		act()
		r.frames()
		if got := doc.Buf.Snapshot().Text().String(); got != was {
			t.Errorf("%s changed the old text", name)
		}
		if disk() != onDisk {
			t.Fatalf("%s wrote the file", name)
		}
		if r.w.comp != nil {
			t.Errorf("%s opened a comment box on the old text", name)
		}
		if len(r.olds()) != 1 {
			t.Fatalf("%s: the old tab went", name)
		}
		if r.w.cur != nil && r.w.cur.doc == doc {
			t.Fatalf("%s: the old document became the file role's", name)
		}
	}
	// the real file changes on disk: the old text does not follow it
	if err := os.WriteFile(filepath.Join(r.root, "big.txt"), []byte("rewritten\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.s.settle()
	if doc.Buf.Snapshot().Text().String() != was {
		t.Error("the old text followed the disk")
	}
	// close: never asks
	r.w.Run(r.s.h, CmdTabClose)
	r.frames()
	if r.w.modal != nil {
		t.Fatal("closing the old version asked")
	}
	if len(r.olds()) != 0 {
		t.Fatal("the old tab did not close")
	}
}

func TestOpenOldPlaceAndWash(t *testing.T) {
	r := newOldRig(t)
	// removed lines 2500..2502 in the middle of 5000 lines
	r.open(r.item("big.txt", 2500))
	p := r.only()
	if got := r.caretLine(p); got != 2500 {
		t.Errorf("caret on line %d, want 2500", got)
	}
	if dump := strings.Join(p.list.Dump(), "\n"); !strings.Contains(dump, "line 2500") {
		t.Errorf("line 2500 not in view:\n%s", dump)
	}
	want := append(oldSpan(2500, 2503), 4000)
	if got := oldWashed(p); !slices.Equal(got, want) {
		t.Errorf("washed %v, want %v (the whole file's removed lines, no other)", got, want)
	}
	// an item with only added lines: where they went in
	r.open(r.item("big.txt", 101))
	if got := r.caretLine(r.only()); got != 101 {
		t.Errorf("added-only item: caret on line %d, want 101", got)
	}
	if dump := strings.Join(r.only().list.Dump(), "\n"); !strings.Contains(dump, "line 0101") {
		t.Errorf("line 101 not in view:\n%s", dump)
	}
	// several hunks in one file, other items of it too
	r.open(r.item("multi.txt", -1))
	ps := r.olds()
	if len(ps) != 2 {
		t.Fatalf("%d tabs: two files are two tabs", len(ps))
	}
	for _, q := range ps {
		if q.title == "old: multi.txt" {
			if got, want := oldWashed(q), []int{3, 4, 30, 50}; !slices.Equal(got, want) {
				t.Errorf("multi washed %v, want %v", got, want)
			}
		}
	}
}

func TestOpenOldOneTabPerFile(t *testing.T) {
	r := newOldRig(t)
	it := r.item("big.txt", 2500)
	r.open(it)
	r.open(it)
	p := r.only()
	if !p.list.HasFocus() {
		t.Error("the second open did not give the tab the keys")
	}
	r.open(r.item("big.txt", 4000))
	if q := r.only(); q != p && q.old.doc != p.old.doc {
		t.Error("a second item of the file made the document again")
	}
	if got := r.caretLine(r.only()); got != 4000 {
		t.Errorf("moved to line %d, want 4000", got)
	}
}

func TestOpenOldKinds(t *testing.T) {
	r := newOldRig(t)
	// deleted: every line is removed
	r.open(r.item("gone.txt", -1))
	p := r.only()
	if got := oldWashed(p); !slices.Equal(got, []int{0, 1}) {
		t.Errorf("deleted file washed %v", got)
	}
	r.w.closeResults(r.s.h, r.w.resultsTab(p), false)
	r.frames()
	// renamed: titled by the base path
	r.open(r.item("ren_old.txt", -1))
	if p := r.only(); p.title != "old: ren_old.txt" {
		t.Errorf("rename titled %q", p.title)
	} else if got := oldWashed(p); !slices.Equal(got, []int{7}) {
		t.Errorf("rename washed %v", got)
	}
	r.w.closeResults(r.s.h, r.w.resultsTab(r.only()), false)
	r.frames()
	// CRLF, a lone CR, bytes that are not UTF-8
	r.open(r.item("crlf.txt", -1))
	p = r.only()
	if got := oldWashed(p); !slices.Equal(got, []int{1}) {
		t.Errorf("crlf washed %v", got)
	}
	if line := r.caretLine(p); line != 1 {
		t.Errorf("crlf caret on %d", line)
	}
	r.w.closeResults(r.s.h, r.w.resultsTab(p), false)
	r.frames()
	// binary and added: refused, nothing opens
	for _, c := range []struct{ path, says string }{{"bin.dat", "Old version is binary"}, {"", "No old version: added file"}} {
		var it *reviewdoc.Item
		if c.path == "" {
			for _, x := range r.w.rv.shown.Items {
				if x.NewPath == "new.txt" {
					it = x
				}
			}
		} else {
			it = r.item(c.path, -1)
		}
		if it == nil {
			t.Fatalf("no item for %q", c.path)
		}
		r.open(it)
		if len(r.olds()) != 0 || r.w.Message() != c.says {
			t.Errorf("%q: %d tabs, said %q", c.path, len(r.olds()), r.w.Message())
		}
	}
}

func TestOpenOldCommandFromTheReview(t *testing.T) {
	r := newOldRig(t)
	if err := r.w.CodeGoTo(r.s.h, "line 4000 changed"); err != nil {
		t.Fatal(err)
	}
	r.frames()
	if !r.w.Run(r.s.h, CmdOpenOld) {
		t.Fatal("not run")
	}
	r.frames()
	if got := r.caretLine(r.only()); got != 4000 {
		t.Errorf("caret on %d, want 4000", got)
	}
	// with the keys in the old tab the command is not live
	if r.w.Run(r.s.h, CmdOpenOld) {
		t.Error("ran outside the review")
	}
}

func TestOpenOldClosesWhenTheBaseMoves(t *testing.T) {
	r := newOldRig(t)
	r.open(r.item("big.txt", 2500))
	p := r.only()
	// a reload with the same base bytes: stays, the wash follows the review
	if err := os.WriteFile(filepath.Join(r.root, "big.txt"), []byte(oldBigBase()[:strings.Index(oldBigBase(), "line 0010")]+"tail\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdReviewReload)
	r.s.until("the review reloaded", func() bool { return r.w.rv.shown != nil && p.old.of == r.w.rv.shown.Ledger && !r.w.Busy() })
	r.frames()
	if len(r.olds()) != 1 {
		t.Fatal("a reload with the same base bytes closed it")
	}
	if got := oldWashed(r.only()); !slices.Equal(got, oldSpan(10, oldBigLines)) {
		t.Errorf("after reload washed %d lines from %v", len(got), got[:min(3, len(got))])
	}
	// the base moves: closes before a frame shows it
	gitBlameExec(t, r.root, nil, "add", "big.txt")
	gitBlameExec(t, r.root, nil, "commit", "-q", "-m", "moved")
	r.w.rv.baseGone = "missing" // UseHeadAsBase's premise: the host's base went
	r.w.UseHeadAsBase(r.s.h)
	r.s.until("the new base", func() bool { return len(r.olds()) == 0 })
	if !strings.Contains(r.w.Message(), "base changed") {
		t.Errorf("said %q", r.w.Message())
	}
}

func TestOpenOldSidesAndRestart(t *testing.T) {
	r := newOldRig(t)
	// one side only: close what is beside the review
	// one side only: no file, the review in the first side
	for p := range r.w.sides {
		for _, v := range slices.Clone(r.w.sides[p].tabs) {
			if v.kind == kindFile && v != r.w.emptyTab {
				r.w.closeTab(r.s.h, v.file.path)
			}
		}
	}
	r.frames()
	r.w.toReview(r.s.h)
	r.w.moveTab(r.s.h, paneLeft)
	r.frames()
	if r.w.twoSides() {
		t.Fatalf("premise: one side (%d tabs beside the review)", len(r.w.sides[other(r.w.whereIs(r.w.reviewTab()))].tabs))
	}
	rv := r.w.reviewTab()
	at := r.w.whereIs(rv)
	r.open(r.item("big.txt", 2500))
	if !r.w.twoSides() || r.w.whereIs(rv) != at || r.w.whereIs(r.w.resultsTab(r.only())) == at {
		t.Fatal("the old version did not make the second side, or moved the review")
	}
	// the review in the second side
	r.w.Run(r.s.h, CmdTabClose)
	r.frames()
	r.w.toReview(r.s.h)
	r.w.moveTab(r.s.h, paneRight)
	r.frames()
	rv = r.w.reviewTab()
	at = r.w.whereIs(rv)
	r.open(r.item("big.txt", 2500))
	if p := r.w.whereIs(r.w.resultsTab(r.only())); p == at || r.w.whereIs(rv) != at {
		t.Fatalf("review at %v, old at %v", at, p)
	}
	// restart: not restored
	root, state := r.root, filepath.Join(r.dir, "state")
	r.l.Close()
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: state, Base: r.base, Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()
	for _, p := range l.W.results() {
		if p.by == byOld || strings.HasPrefix(p.title, "old:") {
			t.Fatal("restored at restart")
		}
	}
}

// R102: building it for a 5,000-line base is one open, not per frame. Counted,
// not timed: once open, frames and a review refresh with nothing changed keep
// the same old text (its document, its removed ranges, its base bytes and the
// load the wash came from); nothing builds it again.
func TestOpenOldCost(t *testing.T) {
	r := newOldRig(t)
	it := r.item("big.txt", 2500)
	start := time.Now()
	r.w.toReview(r.s.h)
	r.w.openOldOf(r.s.h, it)
	took := time.Since(start)
	o := r.only().old
	if o == nil || o.doc == nil || len(o.removed) == 0 {
		t.Fatalf("old text not built: %+v", o)
	}
	type built struct {
		o       *oldText
		doc     any
		removed *[2]int
		n       int
		base    *byte
		of      any
	}
	id := func() built {
		o := r.only().old
		return built{o, o.doc, &o.removed[0], len(o.removed), unsafe.SliceData(o.base), o.of}
	}
	want := id()
	start = time.Now()
	for range 20 {
		r.s.frame()
	}
	t.Logf("5,000-line base: open %v, 20 frames %v (information only)", took, time.Since(start))
	if got := id(); got != want {
		t.Errorf("frames built the old text again: %+v, was %+v", got, want)
	}
	r.w.refreshReview()
	r.frames()
	if got := id(); got != want {
		t.Errorf("a refresh with nothing changed built the old text again: %+v, was %+v", got, want)
	}
}

// The old tab's chrome offers nothing it has no file for, and save there
// does and says nothing.
func TestOpenOldChrome(t *testing.T) {
	r := newOldRig(t)
	r.open(r.item("big.txt", 2500))
	r.w.say("before")
	if !r.w.Run(r.s.h, CmdSave) {
		t.Error("save in the old tab went on to another view")
	}
	r.frames()
	if got := r.w.Message(); got != "before" {
		t.Errorf("save said %q", got)
	}
	hs := strings.Join(r.w.Hints(), " | ")
	for _, no := range []string{"save", "comment", "open full file", "more lines"} {
		if strings.Contains(hs, no) {
			t.Errorf("hints offer %q: %s", no, hs)
		}
	}
	r.w.Run(r.s.h, CmdComment)
	if got := r.w.Message(); got != "Comment: old version" {
		t.Errorf("comment said %q", got)
	}
}

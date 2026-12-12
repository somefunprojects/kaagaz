package reviewcomp

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

var countWords = regexp.MustCompile(`(^|[^0-9,])([0-9][0-9,]* lines?)\b`)

// says reports whether folded text t states nothing the open texts do
// not: no count, a count one of them states, or one of them whole.
func says(t string, open []string) bool {
	if t == "" || slices.Contains(open, t) {
		return true
	}
	for _, o := range open {
		for _, m := range countWords.FindAllStringSubmatch(o, -1) {
			if m[2] == t {
				return true
			}
		}
	}
	return false
}

// wholeRow reports whether item it has a whole-file row: an excerpt of
// any kind but a line hunk.
func wholeRow(it *reviewdoc.Item) bool {
	return slices.ContainsFunc(it.Excerpts, func(e reviewdoc.Excerpt) bool { return e.Kind != changeset.KindHunk })
}

// foldText is a folded head's fold words: the count cell after its
// spring, or "" for a head with no count (a fold note after the spring is
// no count); empty reports a count cell with no words.
func foldText(h *view.HeadRow) (w string, empty bool) {
	for k, c := range h.Cells {
		if c.Role == view.CellSpring && k+1 < len(h.Cells) && h.Cells[k+1].Role == view.CellDim {
			return h.Cells[k+1].Text, h.Cells[k+1].Text == ""
		}
	}
	return "", false
}

// Folded text never states a count the open rows would not: every item
// with a whole-file row (any kind but a line hunk), as shown, folded and
// open, says the count its row says, its words for "empty", or none.
func TestZZFoldCountEveryKindShown(t *testing.T) {
	r := newRev3Repo(t)
	long := strings.Repeat("a line of text that stays the same\n", 30)
	huge := strings.Repeat("h\n", 1500) // over HugeBytes below
	r.write("d0.txt", "", 0o644)
	r.write("d1.txt", "x\n", 0o644)
	r.write("d20.txt", strings.Repeat("d\n", 20), 0o644)
	r.write("d5.sh", "#!/bin/sh\necho\n", 0o755)
	r.write("db.bin", "a\x00b", 0o644)
	r.write("dh.txt", huge, 0o644)
	r.link("d1.txt", "dl")
	r.write("r1.txt", long, 0o644)
	r.write("r2.txt", long+"x\n", 0o644)
	r.write("m.txt", "m\n", 0o644)
	r.write("me.txt", "m\nn\n", 0o644)
	r.write("mb.bin", "a\x00b", 0o644)
	r.write("t.txt", "t\n", 0o644)
	r.link("d1.txt", "tl")
	r.write("eol.txt", "a\nb\n", 0o644)
	r.write("bom.txt", "a\n", 0o644)
	r.git("init", "-q")
	r.git("add", "-A")
	r.git("commit", "-qm", "base")

	for _, p := range []string{"d0.txt", "d1.txt", "d20.txt", "d5.sh", "db.bin", "dh.txt", "dl", "r1.txt", "r2.txt", "t.txt", "tl"} {
		if err := os.Remove(filepath.Join(r.root, p)); err != nil {
			t.Fatal(err)
		}
	}
	r.write("r1b.txt", long, 0o644)       // renamed
	r.write("r2b.txt", long+"X\n", 0o644) // renamed and edited
	for _, p := range []string{"m.txt", "mb.bin"} {
		if err := os.Chmod(filepath.Join(r.root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.write("me.txt", "m\nN\n", 0o755) // mode and an edit
	r.link("m.txt", "t.txt")           // a file become a link
	r.write("tl", "now\na\nfile\n", 0o644)
	r.write("cp.txt", long, 0o644) // a copy of r1's bytes
	r.write("a0.txt", "", 0o644)
	r.write("a1.txt", "1\n", 0o644)
	r.write("a4.txt", "1\n2\n3\n4\n", 0o644)
	r.write("ab.bin", "c\x00d\x00e", 0o644)
	r.write("ah.txt", strings.Repeat("g\n", 1600), 0o644)
	r.link("a1.txt", "al")
	r.write("eol.txt", "a\r\nb\r\n", 0o644)
	r.write("bom.txt", "\xef\xbb\xbfa\n", 0o644)
	for _, p := range []string{"big/1", "big/2", "big/3", "big/4"} { // too large to examine
		r.write(p, "b\n", 0o644)
	}
	cs, err := changeset.Load(context.Background(), r.root, "HEAD", "", changeset.Options{Git: diskGit, HugeBytes: 2000, ExamineFiles: 2})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	doc := sess.Doc()
	// shown is, per item, its head's texts and its rows' texts (open), or
	// its fold words (folded)
	shown := func(more string, fold bool, notes map[reviewdoc.ContentID]string) (open map[reviewdoc.ContentID][]string, folded map[reviewdoc.ContentID]string) {
		src := New(&dirBuffers{t: t, root: r.root, docs: map[string]*view.Document{}})
		defer src.Close()
		f := map[reviewdoc.ContentID]bool{}
		for _, it := range doc.Items {
			f[it.Content] = fold
		}
		snap := src.Update(doc, Options{ClaimMore: more, Fold: f, FoldSig: map[reviewdoc.ContentID][32]byte{}, FoldNotes: notes})
		th := tintTheme()
		lst := view.NewList(src, th.Code)
		defer lst.Close()
		lst.SetTheme(th)
		textsurface.New(lst, textsurface.Options{Cols: 120, Rows: 400}).Frame(time.Unix(1_000_000, 0))
		painted := map[view.ItemID]view.PaintedItem{}
		for _, p := range lst.PaintedItems() {
			painted[p.ID] = p
		}
		open, folded = map[reviewdoc.ContentID][]string{}, map[reviewdoc.ContentID]string{}
		for i := range snap.Len() {
			x := snap.Item(i)
			ri := snap.ItemOf(x.ID)
			if x.Head == nil || ri == nil || (x.Head.Kind != view.HeadItem && x.Head.Kind != view.HeadNotice) {
				continue
			}
			if fold && x.Head.Kind == view.HeadItem {
				w, empty := foldText(x.Head)
				if !x.Head.Folded {
					continue // no rows under it: nothing to fold
				}
				if empty {
					t.Errorf("more %q: %s: an empty count cell", more, ri.Header.Title)
				}
				if p, ok := painted[x.ID]; ok && p.Cut {
					t.Errorf("more %q notes %d: %s folded head painted cut at 120 columns: %q", more, len(notes), ri.Header.Title, w)
				}
				folded[ri.Content] = w
			}
			for _, c := range x.Head.Cells {
				open[ri.Content] = append(open[ri.Content], c.Text)
			}
		}
		return open, folded
	}
	notes := map[reviewdoc.ContentID]string{}
	for k, it := range doc.Items {
		if k%2 == 0 {
			notes[it.Content] = "1 draft"
		}
	}
	var kinds []changeset.Kind
	for _, more := range []string{claim.More, ""} {
		for _, nt := range []map[reviewdoc.ContentID]string{{}, notes} {
			open, _ := shown(more, false, nt)
			_, folded := shown(more, true, nt)
			for _, it := range doc.Items {
				if !wholeRow(it) {
					continue // a line hunk's fold counts the lines it hides (R70a)
				}
				for _, e := range it.Excerpts {
					if !slices.Contains(kinds, e.Kind) {
						kinds = append(kinds, e.Kind)
					}
				}
				w, ok := folded[it.Content]
				if !ok {
					continue
				}
				if !says(w, open[it.Content]) {
					t.Errorf("more %q notes %d: %s (%v) folded says %q; open: %q", more, len(nt), it.Header.Title, it.Excerpts[0].Kind, w, open[it.Content])
				}
				if strings.Contains(w, "1 lines") || w == "0 lines" {
					t.Errorf("more %q: %s folded says %q", more, it.Header.Title, w)
				}
			}
		}
	}
	for _, k := range []changeset.Kind{changeset.KindAdd, changeset.KindDelete, changeset.KindRename, changeset.KindMode,
		changeset.KindEOL, changeset.KindBOM, changeset.KindReplace, changeset.KindUnexamined} {
		if !slices.Contains(kinds, k) {
			t.Errorf("premise: no whole-file item of kind %v (kinds %v)", k, kinds)
		}
	}
	// the known cases, by name
	_, folded := shown(claim.More, true, map[reviewdoc.ContentID]string{})
	want := map[string]string{"a0.txt": "new file, empty", "a1.txt": "1 line", "a4.txt": "4 lines", "cp.txt": "30 lines",
		"d0.txt": "deleted, empty", "d1.txt": "1 line", "d20.txt": "20 lines", "d5.sh": "2 lines",
		"db.bin": "", "dh.txt": "", "dl": "", "ab.bin": "", "ah.txt": "", "al": "", "tl": "3 lines", "t.txt": "", "m.txt": "", "mb.bin": ""}
	for _, it := range doc.Items {
		if w, ok := want[it.Header.Title]; ok && wholeRow(it) && (it.Excerpts[0].Kind != changeset.KindMode || w == "") {
			got, shown := folded[it.Content]
			if shown && got != w {
				t.Errorf("%s folded says %q, want %q", it.Header.Title, got, w)
			}
			if shown {
				delete(want, it.Header.Title)
			}
		}
	}
	delete(want, "mb.bin") // no rows under it: it does not fold
	if len(want) > 0 {
		t.Errorf("premise: not shown folded as a whole-file item: %v", want)
	}
}

// Every kind and content, as rowWords words it: a folded item of that
// excerpt says no count its row does not, so a kind added later is held
// to the rule too.
func TestZZFoldCountEveryKindTable(t *testing.T) {
	s := &Snapshot{}
	for k := changeset.Kind(0); !strings.HasPrefix(k.String(), "Kind(") || k <= changeset.KindUnexamined+1; k++ {
		for c := changeset.Content(0); c <= changeset.Submodule+1; c++ {
			for _, parts := range [][]reviewdoc.Part{nil, {{Old: []byte("o\n"), New: []byte("n\nm\n")}}} {
				it := &reviewdoc.Item{NewPath: "p", Excerpts: []reviewdoc.Excerpt{{Kind: k, Path: "p", From: "f", OldMode: 0o100644, NewMode: 0o120000, Content: c, Parts: parts}}}
				w := s.foldWords(it, nil)
				words, _ := rowWords(nil, it, 0)
				if k != changeset.KindHunk && !says(w, []string{words}) {
					t.Errorf("%v %v: folded %q, open %q", k, c, w, words)
				}
			}
		}
	}
}

// Past the 64-file cap a new file's whole-file row folds to its count too.
func TestZZFoldCountPastTheCap(t *testing.T) {
	doc, bufs := paneWordsFixture(t)
	src := New(bufs)
	t.Cleanup(src.Close)
	fold := map[reviewdoc.ContentID]bool{}
	for _, it := range doc.Items {
		fold[it.Content] = true
	}
	snap := src.Update(doc, Options{ClaimMore: claim.More, Fold: fold, FoldSig: map[reviewdoc.ContentID][32]byte{}, FoldNotes: map[reviewdoc.ContentID]string{}})
	seen := 0
	for _, it := range doc.Items {
		if it.NewPath != "z63.txt" || !wholeRow(it) {
			continue
		}
		hd, ok := snap.Head(it.Content)
		if !ok {
			t.Fatal("premise: z63.txt has no head")
		}
		for i := range snap.Len() {
			if x := snap.Item(i); x.ID == hd {
				if w, _ := foldText(x.Head); !x.Head.Folded || w != "1 line" {
					t.Errorf("z63.txt folded %v says %q, want \"1 line\"", x.Head.Folded, w)
				}
				seen++
			}
		}
	}
	if seen != 1 {
		t.Fatalf("premise: z63.txt's whole-file head shown %d times", seen)
	}
}

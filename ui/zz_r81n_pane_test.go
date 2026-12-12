package ui

// Ruling R81, option N, front's sub-ruling (b): the run-time second
// checkers are deleted; what they held about the pane is held here, on
// generated input. (a) The rows the pane draws, read back, are every
// changed byte of both sides, and a mode change is said; (b) a mark stops
// counting when its item's bytes or place change on disk. (Git keeps only
// the executable bit, so a mode cannot change on its own here twice; the
// mode half of (b) is reviewdoc's TestR81NMarkLapsesOnBytesModeOrPlace.)
// Amended 2026-12-02 (the owner: "send png/binary to orbit as well"): a
// binary side of whole content is not drawn byte by byte; its item's row
// says its facts: binary, both sizes, a mode change, and that the bytes
// are not shown. Every other side is read back as before.

import (
	"bytes"
	"cmp"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/reviewdoc/readback"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// r81Text is a file of random lines: invisible and control characters, a
// no-break space, tabs, backslashes, lone CR, CR LF, no final newline.
func r81Text(r *rand.Rand) []byte {
	words := []string{"a", "b c", " ", "\t", `\`, "\x01", "​", "é", "x ", "\r", "if x {", "}"}
	var b []byte
	for range r.IntN(7) {
		for range 1 + r.IntN(3) {
			b = append(b, words[r.IntN(len(words))]...)
		}
		b = append(b, []string{"\n", "\n", "\r\n", "\r"}[r.IntN(4)]...)
	}
	if len(b) > 0 && r.IntN(4) == 0 {
		b = b[:len(b)-1] // no final newline (or a CR LF cut to CR)
	}
	return b
}

type r81File struct {
	path, moved  string // moved: renamed to, "" for none
	base, target []byte // nil: absent
	mode         os.FileMode
}

func r81Files(r *rand.Rand, n int) []r81File {
	var fs []r81File
	for i := range n {
		f := r81File{path: fmt.Sprintf("g/f%02d.txt", i), base: r81Text(r), mode: 0o644}
		f.target = slices.Clone(f.base)
		switch r.IntN(9) {
		case 0:
			f.base = nil // added
		case 1:
			f.target = nil // deleted
		case 2:
			f.mode = 0o755 // mode only
		case 3:
			f.mode, f.target = 0o755, append(f.target, "more\n"...)
		case 4:
			f.base, f.target = append(f.base, 0, 0xff, '\n'), []byte{0xfe, 0, 1, 2} // binary
		case 5:
			f.moved = fmt.Sprintf("g/moved%02d.txt", i) // renamed, with an edit
			f.base = append([]byte("one\ntwo\nthree\nfour\n"), f.base...)
			f.target = append(slices.Clone(f.base), "tail\n"...)
		case 6:
			f.base, f.target = []byte{}, []byte("now\n") // empty to text
		case 7:
			f.target = []byte{} // text to empty
		default:
			f.target = r81Text(r)
		}
		fs = append(fs, f)
	}
	return fs
}

// r81Lines cuts bytes into lines as the review's text does: after "\n",
// after a CR not followed by "\n", and the last line without a terminator.
func r81Lines(b []byte) []string {
	var out []string
	for len(b) > 0 {
		i := bytes.IndexAny(b, "\r\n")
		switch {
		case i < 0:
			i = len(b)
		case b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n':
			i += 2
		default:
			i++
		}
		out, b = append(out, string(b[:i])), b[i:]
	}
	return out
}

// r81DrawnApart reads back what the pane draws of each item: a live window's
// new lines (the ranges it paints as added) and removed rows, raw, which
// must hold nothing that draws as nothing; a read-only copy's lines,
// decoded with the test decoder. A side of whole content shown as hex is
// one entry of its bytes.
//
// Amended 2026-12-02 (manager's ruling, added-tint: an added line is
// painted as added whichever item's excerpt shows it): a live window's
// added lines are not its item's alone. They are read back apart: live,
// per item, the added lines its windows show (within First..Last), and
// tinted, per file, each painted added line once (by its offset in the
// buffer). got's side 1 holds a copy's new lines only.
func r81DrawnApart(t *testing.T, snap *reviewcomp.Snapshot) (got map[reviewdoc.ContentID]*[2][]string, live map[reviewdoc.ContentID][]string, tinted map[string]map[int]string) {
	t.Helper()
	got = map[reviewdoc.ContentID]*[2][]string{}
	live = map[reviewdoc.ContentID][]string{}
	tinted = map[string]map[int]string{}
	addLive := func(it *reviewdoc.Item, at int, l string) {
		live[it.Content] = append(live[it.Content], l)
		if tinted[it.NewPath] == nil {
			tinted[it.NewPath] = map[int]string{}
		}
		tinted[it.NewPath][at] = l
	}
	// raw: a live row's bytes all draw as something; trailing blanks only
	// where the row draws them visibly (vis: its byte ranges that do, as
	// decor.Span.Blanks and view.RowBlock.Blanks say; tf-review-ws)
	raw := func(line string, vis [][2]int) {
		t.Helper()
		trail := len(strings.TrimRight(line, " \t"))
		for i := trail; i < len(line); i++ {
			if !slices.ContainsFunc(vis, func(v [2]int) bool { return i >= v[0] && i < v[1] }) {
				t.Errorf("a live row draws a trailing blank as nothing: %q", line)
				break
			}
		}
		if !utf8.ValidString(line) || strings.ContainsAny(line, "\r\n") || strings.ContainsFunc(line, readback.Unseen) {
			t.Errorf("a live row draws bytes that are not seen: %q", line)
		}
	}
	for i := range snap.Len() {
		x := snap.Item(i)
		it := snap.ItemOf(x.ID)
		if it == nil || x.Kind != view.TextWindow || x.Text == nil {
			continue
		}
		if x.Text.Doc == nil && x.Text.EnsureDoc != nil {
			x.Text.EnsureDoc()
		}
		if x.Text.Doc == nil {
			continue
		}
		d := got[it.Content]
		if d == nil {
			d = &[2][]string{}
			got[it.Content] = d
		}
		buf := x.Text.Doc.Buf.Snapshot()
		text := buf.Text().String()
		if x.Text.Window != nil { // live: the file itself
			w, ok := x.Text.Window(buf)
			if !ok {
				t.Fatalf("%s: a live window that shows nothing", it.Header.Title)
			}
			decs := x.Text.Decor(buf, 0, len(text))
			// the bytes of the lines the window shows
			rt := buf.Text()
			wlo, whi := rt.LineStart(min(w.First, rt.LineCount()-1)), len(text)
			if w.Last+1 < rt.LineCount() {
				whi = rt.LineStart(w.Last + 1)
			}
			for _, sp := range decs {
				if sp.Blanks {
					continue // marks on bytes another span draws
				}
				from, to := max(sp.From, wlo), min(sp.To, whi)
				if to <= from {
					continue // added lines of the file this window does not show
				}
				at := from
				for _, l := range r81Lines([]byte(text[from:to])) {
					var vis [][2]int
					for _, b := range decs {
						if b.Blanks && b.From < at+len(l) && b.To > at {
							vis = append(vis, [2]int{b.From - at, b.To - at})
						}
					}
					body, ok := strings.CutSuffix(l, "\r\n") // a live line's ending: never drawn
					if !ok {
						body = strings.TrimSuffix(l, "\n")
					}
					raw(body, vis)
					addLive(it, at, l)
					at += len(l)
				}
			}
			// a removed row ends as the file's lines do (a live part changes
			// no ending: reviewdoc.Part.EndsKept), its focus's last line too
			end := "\n"
			if strings.Contains(text, "\r\n") {
				end = "\r\n"
			}
			fs := map[int]bool{} // blocks at a focus that ends without a newline
			for _, sp := range decs {
				if !sp.Blanks && sp.To == len(text) && !strings.HasSuffix(text, "\n") {
					fs[buf.Text().OffsetToPoint(sp.From).Line] = true
				}
			}
			for _, b := range w.Blocks {
				if b.Note {
					continue
				}
				for k, l := range b.Lines {
					var vis [][2]int
					if k < len(b.Blanks) {
						vis = b.Blanks[k]
					}
					if it.NewPath == "" {
						// Deleted files (R117 ruling 2026-12-04): one empty-Document
						// Window item for every text deleted file, including CRLF,
						// no final newline, and control characters (BIG 1).
						trail := len(strings.TrimRight(l, " \t"))
						for j := trail; j < len(l); j++ {
							if !slices.ContainsFunc(vis, func(v [2]int) bool { return j >= v[0] && j < v[1] }) {
								t.Errorf("a live row draws a trailing blank as nothing: %q", l)
								break
							}
						}
						if !utf8.ValidString(l) || strings.ContainsAny(l, "\r\n") {
							t.Errorf("a deleted-file row draws invalid/EOL bytes: %q", l)
						}
						d[0] = append(d[0], l)
						continue
					}
					raw(l, vis)
					if text == "" || (k == len(b.Lines)-1 && fs[b.Line]) { // an emptied file: no line tells the ending
						d[0] = append(d[0], l)
						continue
					}
					d[0] = append(d[0], l+end)
				}
			}
			continue
		}
		var hex [2][]byte
		flush := func() {
			for s := range hex {
				if len(hex[s]) > 0 {
					d[s] = append(d[s], string(hex[s]))
				}
				hex[s] = nil
			}
		}
		// a copy (reviewdoc.CopyLine): blanks as they are, an ending as
		// EndCRLF or EndCR, else "\n" but where the part's place says a
		// side has no newline at the end: its last line has none
		var noEOL [2]bool
		var last [2]int // index in d[s] of the part's last line of side s
		endPart := func() {
			for s := range 2 {
				if noEOL[s] && last[s] >= 0 {
					d[s][last[s]] = strings.TrimSuffix(d[s][last[s]], "\n")
				}
			}
			noEOL, last = [2]bool{}, [2]int{-1, -1}
		}
		endPart()
		for _, l := range strings.Split(text, "\n") {
			s := -1
			if l != "" {
				s = strings.IndexByte("-+", l[0])
			}
			if s < 0 {
				flush()
				endPart()
				noEOL[0] = strings.HasSuffix(l, reviewdoc.NoNewlineOld) || strings.HasSuffix(l, "before or after")
				noEOL[1] = strings.HasSuffix(l, reviewdoc.NoNewlineNew) || strings.HasSuffix(l, "before or after")
				continue
			}
			if b, ok := readback.HexLine(l[1:], len(hex[s])); ok {
				hex[s] = append(hex[s], b...)
				continue
			}
			body, term := l[1:], "\n"
			switch {
			case strings.HasSuffix(body, reviewdoc.EndCRLF):
				body, term = strings.TrimSuffix(body, reviewdoc.EndCRLF), "\r\n"
			case strings.HasSuffix(body, reviewdoc.EndCR):
				body, term = strings.TrimSuffix(body, reviewdoc.EndCR), "\r"
			}
			if strings.ContainsFunc(body, readback.Unseen) {
				t.Errorf("%s: a copied row draws bytes that are not seen: %q", it.Header.Title, l)
			}
			if b, ok := readback.Decode(body, false); ok {
				d[s] = append(d[s], string(b)+term)
				last[s] = len(d[s]) - 1
			} else {
				t.Errorf("%s: a copied row no bytes encode: %q", it.Header.Title, l)
			}
		}
		endPart()
		flush()
	}
	return got, live, tinted
}

func r81Rig(t *testing.T, fs []r81File) *r77Rig {
	r := newR77(t, func(r *r77Rig) {
		for _, f := range fs {
			if f.base != nil {
				r.write(f.path, string(f.base))
			}
		}
	})
	for _, f := range fs {
		p := filepath.Join(r.o.Root, f.path)
		switch {
		case f.target == nil:
			os.Remove(p)
		case f.moved != "":
			os.Remove(p)
			r.write(f.moved, string(f.target))
			p = filepath.Join(r.o.Root, f.moved)
		default:
			r.write(f.path, string(f.target))
		}
		if f.target != nil {
			os.Chmod(p, f.mode)
		}
	}
	r.w.Run(r.s.h, CmdShowBinary) // binary rows read back: the section shown (hidden by default)
	r.reload()
	return r
}

func TestR81NPaneRowsReadBackAndMarksLapse(t *testing.T) {
	seeds, files := 2, 14
	if !testing.Short() {
		seeds, files = 8, 70
	}
	for seed := range uint64(seeds) {
		r := rand.New(rand.NewPCG(seed, 81))
		fs := r81Files(r, files)
		// (b)'s two, and a mode change for (a): bytes, place only (the same
		// edit of the other of two equal lines)
		fs = append(fs, r81File{path: "g/binmode.bin", base: []byte{0, 1, 2, 3}, target: []byte{0, 9, 9, 9, 9}, mode: 0o755}, // binary, mode changed
			r81File{path: "g/bytes.txt", base: []byte("a\nb\n"), target: []byte("a\nB\n"), mode: 0o644},
			r81File{path: "g/mode.txt", base: []byte("m\n"), target: []byte("m\n"), mode: 0o755},
			r81File{path: "g/place.txt", base: []byte("k\nX\nk\nk\nk\nk\nk\nk\nk\nX\nk\n"), target: []byte("k\nY\nk\nk\nk\nk\nk\nk\nk\nX\nk\n"), mode: 0o644})
		// no fold but R69a: each of these is drawn in full, every row
		long := strings.Repeat("line\n", 300)
		same := "func A() {\n\tx()\n}\n\nfunc B() {\n\tx()\n}\n\nfunc C() {\n\tx()\n}\n"
		fs = append(fs, r81File{path: "g/long.txt", base: []byte("top\n"), target: []byte("top\n" + long), mode: 0o644},
			r81File{path: "g/space.txt", base: []byte("a b\n\tc\n"), target: []byte("a  b\n    c\n"), mode: 0o644},
			r81File{path: "g/comment.go", base: []byte("package g\n\n// One.\nfunc One() {}\n"), target: []byte("package g\n\n// One, said again.\nfunc One() {}\n"), mode: 0o644},
			r81File{path: "g/crlf.txt", base: []byte("a\nb\nc\n"), target: []byte("a\r\nb\r\nc\r\n"), mode: 0o644},
			r81File{path: "g/same.go", base: []byte("package g\n\n" + same), target: []byte("package g\n\n" + strings.ReplaceAll(same, "\tx()\n", "\tx()\n\ty()\n")), mode: 0o644})
		emptied := map[string]bool{} // files whose target is empty: no line left
		for _, f := range fs {
			if f.target != nil && len(f.target) == 0 {
				emptied[cmp.Or(f.moved, f.path)] = true
			}
		}
		rig := r81Rig(t, fs)
		w := rig.w
		snap := w.ReviewComposite()
		if snap.Doc == nil || !snap.Doc.Complete() || len(snap.Doc.Items) < files/2 {
			t.Fatalf("seed %d: premise: the review of %d files: %v", seed, len(fs), snap.Doc.Covered())
		}

		// (a)
		drawn, live, tinted := r81DrawnApart(t, snap)
		fileWant := map[string][]string{} // every item's new lines, per file
		for _, it := range snap.Doc.Items {
			var want [2][]string
			mode := ""
			var binary []string // the binary row's facts, its words
			for _, e := range it.Excerpts {
				if e.OldMode != e.NewMode {
					mode = "mode=" + strconv.FormatUint(uint64(e.OldMode), 8) + "→" + strconv.FormatUint(uint64(e.NewMode), 8)
					if e.OldMode != 0 && e.NewMode != 0 { // in plain form (no raw form)
						mode = "mode " + strconv.FormatUint(uint64(e.OldMode), 8) + " → " + strconv.FormatUint(uint64(e.NewMode), 8)
					}
					if e.Kind == changeset.KindAdd { // a new file or link in plain form (no raw form): its mode when not 100644
						switch {
						case e.Content == changeset.Symlink:
							mode = "new link → "
						case e.Content == changeset.Text && e.NewMode == changeset.ModeFile:
							mode = "new file, "
						case e.Content == changeset.Text:
							mode = ", mode " + strconv.FormatUint(uint64(e.NewMode), 8)
						}
					}
					if e.Kind == changeset.KindDelete && e.Content != changeset.Binary { // a deleted file or link: said gone
						mode = "deleted"
					}
				}
				for _, pt := range e.Parts {
					if bo, bn := !pt.Lines && changeset.IsBinary(pt.Old), !pt.Lines && changeset.IsBinary(pt.New); bo || bn {
						binary = []string{"binary", r81Size(len(pt.Old), len(pt.New)), reviewdoc.BytesNotShown}
						if bo {
							pt.Old = nil // not drawn: the row says it
						}
						if bn {
							pt.New = nil
						}
					}
					for s, b := range [2][]byte{pt.Old, pt.New} {
						if !pt.Lines && !utf8.Valid(b) {
							want[s] = append(want[s], string(b))
						} else {
							want[s] = append(want[s], r81Lines(b)...)
						}
					}
				}
			}
			got := drawn[it.Content]
			if got == nil {
				got = &[2][]string{}
			}
			fileWant[it.NewPath] = append(fileWant[it.NewPath], want[1]...)
			for s := range 2 {
				if s == 0 && (it.NewPath == "" || emptied[it.NewPath]) && len(want[0]) > 0 && len(got[0]) > 0 {
					// (an emptied file too: its rows are drawn over an empty
					// buffer, whose lines tell no ending)
					// Deleted text files use an empty-Document Window (LF-normalized
					// RowBlocks under R117 2026-12-04); compare exact row bodies.
					trim := func(xs []string) []string {
						out := make([]string, len(xs))
						for i, x := range xs {
							out[i] = strings.TrimRight(x, "\r\n")
						}
						return out
					}
					want[0], got[0] = trim(want[0]), trim(got[0])
				}
				slices.Sort(want[s])
				slices.Sort(got[s])
				if s == 1 {
					// the item's own new lines are all drawn as added, by a
					// copy or a window of its own; a copy draws no other
					// (the file's check below: no line a window paints as
					// added is other than an added line)
					if miss := r81Minus(want[1], append(slices.Clone(got[1]), live[it.Content]...)); len(miss) > 0 {
						t.Errorf("seed %d: %s: new lines not drawn as added: %q (copy %q, windows %q)", seed, it.Header.Title, miss, got[1], live[it.Content])
					}
					if extra := r81Minus(got[1], want[1]); len(extra) > 0 {
						t.Errorf("seed %d: %s: a copy draws new lines that are not the item's: %q, want %q", seed, it.Header.Title, extra, want[1])
					}
					continue
				}
				if !slices.Equal(want[s], got[s]) {
					t.Errorf("seed %d: %s: side %d drawn as %q, want %q", seed, it.Header.Title, s, got[s], want[s])
				}
			}
			if mode != "" && !slices.ContainsFunc(r81Heads(snap, it), func(h string) bool { return strings.Contains(h, mode) }) {
				t.Errorf("seed %d: %s: no row says %s: %q", seed, it.Header.Title, mode, r81Heads(snap, it))
			}
			if binary != nil && !slices.ContainsFunc(r81Heads(snap, it), func(h string) bool {
				return !slices.ContainsFunc(binary, func(w string) bool { return !strings.Contains(h, w) })
			}) {
				t.Errorf("seed %d: %s: no row says %q: %q", seed, it.Header.Title, binary, r81Heads(snap, it))
			}
		}
		// per file: every line a window paints as added, counted once, is a
		// new line of one of the file's items
		for path, at := range tinted {
			var lines []string
			for _, l := range at {
				lines = append(lines, l)
			}
			if extra := r81Minus(lines, fileWant[path]); len(extra) > 0 {
				t.Errorf("seed %d: %s: painted as added, yet no item's new line: %q", seed, path, extra)
			}
		}

		// (b)
		for _, it := range snap.Doc.Items {
			if it.Unmarkable == "" {
				if err := w.rv.sess.Mark(it.Content); err != nil {
					t.Fatal(err)
				}
			}
		}
		rig.reload()
		for _, it := range w.rv.shown.Items {
			if it.Unmarkable == "" && it.State != reviewdoc.Reviewed {
				t.Fatalf("seed %d: premise: %s is %v after a reload", seed, it.Header.Title, it.State)
			}
		}
		rig.write("g/bytes.txt", "a\nC\n")
		rig.write("g/place.txt", "k\nX\nk\nk\nk\nk\nk\nk\nk\nY\nk\n")
		rig.reload()
		for _, it := range w.rv.shown.Items {
			changed := it.NewPath == "g/bytes.txt" || it.NewPath == "g/place.txt"
			if it.Unmarkable == "" && changed == (it.State == reviewdoc.Reviewed) {
				t.Errorf("seed %d: %s is %v after its bytes or place changed: %v", seed, it.Header.Title, it.State, changed)
			}
		}
	}
}

// r81Size is a binary row's sizes: the side added or removed, or "old →
// new", in bytes under 1 KB (every binary here).
func r81Size(old, new int) string {
	switch {
	case old == 0:
		return fmt.Sprintf("%d B", new)
	case new == 0:
		return fmt.Sprintf("%d B", old)
	}
	return fmt.Sprintf("%d B → %d B", old, new)
}

// r81Heads is the words of an item's head and fact rows.
func r81Heads(snap *reviewcomp.Snapshot, it *reviewdoc.Item) []string {
	var out []string
	for i := range snap.Len() {
		if x := snap.Item(i); x.Head != nil {
			if of := snap.ItemOf(x.ID); of != nil && of.Content == it.Content {
				out = append(out, headWords(x.Head))
			}
		}
	}
	return out
}

// r81Drawn is r81DrawnApart with each item's live added lines on its
// side 1 (what other tests read: everything drawn of an item).
func r81Drawn(t *testing.T, snap *reviewcomp.Snapshot) map[reviewdoc.ContentID]*[2][]string {
	t.Helper()
	got, live, _ := r81DrawnApart(t, snap)
	for c, ls := range live {
		if got[c] == nil {
			got[c] = &[2][]string{}
		}
		got[c][1] = append(got[c][1], ls...)
	}
	return got
}

// r81Minus is a less b, as multisets: each of a's lines b does not have
// as many times.
func r81Minus(a, b []string) []string {
	n := map[string]int{}
	for _, x := range b {
		n[x]++
	}
	var out []string
	for _, x := range a {
		if n[x] > 0 {
			n[x]--
			continue
		}
		out = append(out, x)
	}
	return out
}

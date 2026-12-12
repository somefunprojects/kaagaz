package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// Covers ticking, folding, cmd-K comment refusal, call order, and agent order
// list on NUL-binary, Latin-1 text, UTF-16LE binary, and late-NUL text files
// under git's binary rule in a real loop.
func TestBinaryBaseUITickFoldCommentOrderListAndReload(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0, 1, 2, 0xff}, 40)...)
	lateNul := "package p\n\n" + strings.Repeat("// filler line of ascii text\n", 320) + "func Nul() int { return 1 }\n\x00\n"
	lateNulNew := "package p\n\n" + strings.Repeat("// filler line of ascii text\n", 320) + "func Nul() int { return 2 }\n"

	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	base := map[string]string{
		"src/main.go":    "package main\n\nfunc main() { println(1) }\n",
		"data/lat.dat":   "caf\xe9 old\n",
		"data/u16le.txt": string([]byte{0xff, 0xfe, 'h', 0, 'i', 0, '\n', 0}),
		"src/latin.go":   "package p\n// caf\xe9\nfunc L1() int { return 1 }\nfunc L2() int { return 1 }\n",
		"src/latenul.go": lateNul,
		"img/gone.png":   string(png),
		"img/logo.png":   string(png) + "L",
	}
	if _, err := NewScratchWorkspace(root, base); err != nil {
		t.Fatal(err)
	}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "src/main.go", Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.settle()

	write := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("src/main.go", []byte("package main\n\nfunc main() { println(2) }\n"))
	write("data/lat.dat", []byte("caf\xe9 new!\n"))
	write("data/u16le.txt", []byte("now utf8\n"))
	write("src/latin.go", []byte("package p\n// cafe\nfunc L1() int { return 2 }\nfunc L2() int { return 2 }\n"))
	write("src/latenul.go", []byte(lateNulNew))
	write("img/logo.png", append(bytes.Clone(png), 'x'))
	write("img/new.png", png[:64])
	if err := os.Remove(filepath.Join(root, "img/gone.png")); err != nil {
		t.Fatal(err)
	}

	w.Run(s.h, CmdReviewPane)
	w.Run(s.h, CmdShowBinary)
	w.Run(s.h, CmdReviewReload)
	s.until("all items loaded", func() bool {
		return !w.Busy() && len(w.ReviewItems()) >= 8
	})
	s.settle()

	snap := w.ReviewComposite()
	find := func(p string) *reviewdoc.Item {
		for _, it := range w.ReviewComposite().Doc.Items {
			if it.NewPath == p || it.OldPath == p {
				return it
			}
		}
		return nil
	}

	// Verify R81a "binary" rows on true NUL-binary items.
	for _, p := range []string{"data/u16le.txt", "img/logo.png", "img/new.png", "img/gone.png"} {
		it := find(p)
		if it == nil {
			t.Fatalf("missing review item for %s", p)
		}
		heads := r81Heads(snap, it)
		if !slices.ContainsFunc(heads, func(h string) bool {
			return strings.Contains(h, "binary") && !strings.Contains(h, "not UTF-8") && strings.Contains(h, reviewdoc.BytesNotShown)
		}) {
			t.Errorf("%s: heads = %q, want R81a \"binary\" row", p, heads)
		}
	}

	// Latin-1 and late-NUL files are text diffs, not R81a binary rows.
	for _, p := range []string{"data/lat.dat", "src/latin.go", "src/latenul.go"} {
		it := find(p)
		if it == nil {
			t.Fatalf("missing review item for %s", p)
		}
		if f, ok := it.BinaryFacts(0); ok {
			t.Errorf("%s: got R81a row %q on a text file", p, f)
		}
	}
	// R14 hidden or unusual characters fires on added invalid UTF-8 bytes.
	if lat := find("data/lat.dat"); !slices.ContainsFunc(lat.Reasons, func(r reviewdoc.Reason) bool { return r.Plain() == "hidden or unusual characters" }) {
		t.Errorf("data/lat.dat: missing R14 hidden or unusual characters reason: %v", lat.Reasons)
	}

	// 1. Ticking & folding img/logo.png (SectionBinary).
	logo := find("img/logo.png")
	if logo.Section() != reviewdoc.SectionBinary {
		t.Fatalf("img/logo.png section = %v, want SectionBinary", logo.Section())
	}
	if err := w.rv.sess.Mark(logo.Content); err != nil {
		t.Fatalf("Mark(img/logo.png): %v", err)
	}
	w.Run(s.h, CmdReviewReload)
	s.until("reloaded with tick", func() bool { return !w.Busy() })
	s.settle()
	if got := find("img/logo.png").State; got != reviewdoc.Reviewed {
		t.Errorf("img/logo.png state after tick+reload = %v, want Reviewed", got)
	}
	if w.rv.code.foldFiles == nil {
		w.rv.code.foldFiles = map[string]bool{}
	}
	w.rv.code.foldFiles[logo.Header.Title] = true
	w.Run(s.h, CmdReviewReload)
	s.until("folded", func() bool { return !w.Busy() })
	s.settle()
	delete(w.rv.code.foldFiles, logo.Header.Title)
	w.Run(s.h, CmdReviewReload)
	s.until("unfolded", func() bool { return !w.Busy() })
	s.settle()

	// Modifying img/logo.png lapses its tick.
	write("img/logo.png", append(bytes.Clone(png), 'x', 'y'))
	w.Run(s.h, CmdReviewReload)
	s.until("lapsed", func() bool { return !w.Busy() && find("img/logo.png").State != reviewdoc.Reviewed })
	s.settle()
	if got := find("img/logo.png").State; got == reviewdoc.Reviewed {
		t.Errorf("img/logo.png stayed Reviewed after bytes changed")
	}

	// 2. Comment (cmd-K) with caret off code refuses cleanly.
	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdComment)
	s.frame()
	if w.comp != nil {
		t.Errorf("cmd-K opened a comment box on a non-code row: %+v", w.comp)
	}

	// 3. CallOrder skips SectionBinary (img/logo.png, img/new.png, img/gone.png).
	for _, c := range w.rv.order.seq {
		if c == logo.Content || c == find("img/new.png").Content || c == find("img/gone.png").Content {
			t.Errorf("CallOrder included binary item %v", c)
		}
	}

	// 4. Order list (CmdReviewOrder) showing stops on main.go, latin.go, and logo.png.
	spec := &agentOrder{
		title: "binary check",
		stops: []orderStop{
			{path: "src/main.go", name: "src/main.go", from: 3, to: 3, note: "main change"},
			{path: "src/latin.go", name: "src/latin.go", from: 1, to: 1, note: "latin base"},
			{path: "img/logo.png", name: "img/logo.png", from: 1, to: 1, note: "binary file"},
		},
	}
	w.rv.agent = spec
	w.rv.agentWalk = deriveWalk(spec, newOrderIndex(w.rv.order, nil))
	w.Run(s.h, CmdReviewOrder)
	s.settle()
	if es := orderEntries(w.rv.agent, w.rv.agentWalk, w.rv.agentAt); len(es) < 4 {
		t.Errorf("orderEntries = %d rows, want >= 4", len(es))
	}
	snap2 := w.ReviewComposite()
	for i := range snap2.Len() {
		vi := snap2.Item(i)
		if vi.Kind == view.TextWindow && vi.Text != nil && vi.Text.Doc != nil && vi.Text.Loading != nil {
			bs := vi.Text.Doc.Buf.Snapshot()
			if vi.Text.Loading(bs, 0, bs.Text().Len()) {
				t.Errorf("item %d is loading after opening order list", vi.ID)
			}
		}
	}
}

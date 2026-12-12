package reviewcomp

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

func ubSettle(t *testing.T, src *Source, doc *reviewdoc.Doc, opts Options) *Snapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		names := src.SettleTints()
		if len(names) > 0 {
			if !src.Patch(doc, opts, Change{Tail: -1, Names: names}) {
				src.Update(doc, opts)
			}
			continue
		}
		if !src.TintsBusy() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for base tints to settle")
		}
		time.Sleep(time.Millisecond)
	}
	return src.Current()
}

func bbItemHead(snap *Snapshot, cid reviewdoc.ContentID) string {
	for i := range snap.Len() {
		vi := snap.Item(i)
		if vi.Head != nil && vi.Head.Kind == view.HeadItem {
			if ri := snap.ItemOf(vi.ID); ri != nil && ri.Content == cid {
				var parts []string
				for _, c := range vi.Head.Cells {
					if c.Text != "" {
						parts = append(parts, c.Text)
					}
				}
				return strings.Join(parts, " ")
			}
		}
	}
	return ""
}

func bbAssertNoGreenRedOrLoading(t *testing.T, snap *Snapshot, it *reviewdoc.Item) (textWins int) {
	t.Helper()
	for i := range snap.Len() {
		vi := snap.Item(i)
		if vi.Kind != view.TextWindow || vi.Text == nil {
			continue
		}
		ri := snap.ItemOf(vi.ID)
		if ri == nil || ri.Content != it.Content {
			continue
		}
		textWins++
		if vi.Text.Doc == nil && vi.Text.EnsureDoc != nil {
			vi.Text.EnsureDoc()
		}
		if vi.Text.Doc == nil {
			continue
		}
		bs := vi.Text.Doc.Buf.Snapshot()
		if vi.Text.Loading != nil && vi.Text.Loading(bs, 0, bs.Text().Len()) {
			t.Errorf("%s: item is loading, want never loading", it.Header.Title)
		}
		if vi.Text.Decor != nil {
			for _, d := range vi.Text.Decor(bs, 0, bs.Text().Len()) {
				if !d.Blanks {
					t.Errorf("%s: item painted green decor %+v, want none", it.Header.Title, d)
				}
			}
		}
		if vi.Text.Window != nil {
			if win, ok := vi.Text.Window(bs); ok && len(win.Blocks) > 0 {
				t.Errorf("%s: item painted %d red removed blocks, want 0", it.Header.Title, len(win.Blocks))
			}
		}
	}
	return textWins
}

func TestBinaryBaseAllShapes(t *testing.T) {
	png := string(append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0, 1, 2, 0xff}, 30)...))
	lateNulBase := "package p\n\n" + strings.Repeat("// filler line of ascii text\n", 320) +
		"func A() int { return 1 }\nfunc B() int { return 1 }\n\x00\n"
	lateNulNow := "package p\n\n" + strings.Repeat("// filler line of ascii text\n", 320) +
		"func A() int { return 2 }\nfunc B() int { return 2 }\n"
	utf16BE := string([]byte{0xfe, 0xff, 0x65, 0xe5, 0x67, 0x2c})  // non-ASCII UTF-16BE with BOM, no NULs -> text
	utf16LE := string([]byte{0xff, 0xfe, 'h', 0, 'i', 0, '\n', 0}) // has NUL -> binary

	oldFiles := map[string]string{
		"img/gone.png":     png,
		"data/gone_l1.txt": "caf\xe9\nline2\n",
		"img/logo.png":     png,
		"tools/run.sh":     "#!/bin/sh\necho hi\n",
		"data/was.bin":     "\x00\x01\x02\x03",
		"src/latin.go":     "package p\n// caf\xe9\nfunc A() int { return 1 }\nfunc B() int { return 1 }\n",
		"data/l1_l1.dat":   "caf\xe9 old\n",
		"data/u16le.txt":   utf16LE,
		"data/u16be.txt":   utf16BE,
		"src/latenul.go":   lateNulBase,
		"src/crlf.txt":     "line1\r\nold2\r\nline3\r\n",
	}
	newFiles := map[string]string{
		"img/new.png":      png[:64],
		"img/gone.png":     "\x00gone",
		"data/gone_l1.txt": "\x00gone",
		"img/logo.png":     png + "x",
		"tools/run.sh":     "#!/bin/sh\necho hi\n\x00\x01",
		"data/was.bin":     "now text\n",
		"src/latin.go":     "package p\n// cafe\nfunc A() int { return 2 }\nfunc B() int { return 2 }\n",
		"data/l1_l1.dat":   "caf\xe9 new!\n",
		"data/u16le.txt":   "hi\n",
		"data/u16be.txt":   "hello\n",
		"src/latenul.go":   lateNulNow,
		"src/crlf.txt":     "line1\r\nnew2\r\nline3\r\n",
	}

	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	docs := map[string]*view.Document{}
	for p, body := range newFiles {
		if body == "\x00gone" || changeset.IsBinary([]byte(body)) {
			continue
		}
		d, err := view.NewDocumentBytes([]byte(body), buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		docs[p] = d
	}

	src := New(&memBuffers{docs: docs})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	snap := src.Update(doc, opts)
	if src.TintsBusy() {
		t.Fatal("TintsBusy() is true after Update, want false")
	}

	itemsOf := func(p string) []*reviewdoc.Item {
		var out []*reviewdoc.Item
		for _, it := range doc.Items {
			if it.NewPath == p || it.OldPath == p {
				out = append(out, it)
			}
		}
		return out
	}

	// Single-item R81a checks for true NUL-in-first-8000 binary cases.
	wantBinary := []struct {
		path      string
		wantSub   []string
		zeroWins  bool
		secBinary bool
	}{
		{"img/new.png", []string{"added · binary", "64 B", "mode 100644", reviewdoc.BytesNotShown}, true, true},
		{"img/gone.png", []string{"removed · binary", "mode 100644", reviewdoc.BytesNotShown}, true, true},
		{"img/logo.png", []string{"modified · binary", "→", reviewdoc.BytesNotShown}, true, true},
		{"tools/run.sh", []string{"modified · text → binary", "→", reviewdoc.BytesNotShown}, false, false},
		{"data/was.bin", []string{"modified · binary → text", "4 B → 9 B", reviewdoc.BytesNotShown}, false, false},
		{"data/u16le.txt", []string{"modified · binary → text", "→", reviewdoc.BytesNotShown}, false, false},
	}

	for _, tc := range wantBinary {
		its := itemsOf(tc.path)
		if len(its) != 1 {
			t.Fatalf("%s: got %d items, want 1", tc.path, len(its))
		}
		it := its[0]
		if tc.secBinary && it.Section() != reviewdoc.SectionBinary {
			t.Errorf("%s: section = %v, want SectionBinary", tc.path, it.Section())
		}
		head := bbItemHead(snap, it.Content)
		for _, sub := range tc.wantSub {
			if !strings.Contains(head, sub) {
				t.Errorf("%s: head = %q, missing %q", tc.path, head, sub)
			}
		}
		if a, rm := doc.FileLines(it.Header.Title); a != 0 || rm != 0 {
			t.Errorf("%s: FileLines = +%d -%d, want +0 -0", tc.path, a, rm)
		}
		wins := bbAssertNoGreenRedOrLoading(t, snap, it)
		if tc.zeroWins && wins != 0 {
			t.Errorf("%s: got %d TextWindows, want 0", tc.path, wins)
		}
	}

	// Non-UTF-8 without NUL is text under git's rule: diffed by line, invalid
	// bytes shown escaped, never R81a "binary".
	for _, p := range []string{"data/gone_l1.txt", "src/latin.go", "data/l1_l1.dat", "data/u16be.txt"} {
		its := itemsOf(p)
		if len(its) == 0 {
			t.Fatalf("%s: no item", p)
		}
		for _, it := range its {
			if f := b3Facts(it); len(f) != 0 {
				t.Errorf("%s: non-UTF-8 text file got R81a row %q", p, f)
			}
			if head := bbItemHead(snap, it.Content); strings.Contains(head, reviewdoc.BytesNotShown) {
				t.Errorf("%s: head %q has BytesNotShown", p, head)
			}
		}
	}
	// R14 "hidden or unusual characters" fires on added invalid UTF-8 bytes.
	l1 := itemsOf("data/l1_l1.dat")[0]
	if !slices.ContainsFunc(l1.Reasons, func(r reviewdoc.Reason) bool { return r.Plain() == "hidden or unusual characters" }) {
		t.Errorf("data/l1_l1.dat: missing R14 hidden or unusual characters reason: %v", l1.Reasons)
	}
	if txt := reviewdoc.Text(l1.PaneLines()); !strings.Contains(txt, `\xE9`) {
		t.Errorf("data/l1_l1.dat: invalid byte not escaped in PaneLines:\n%s", txt)
	}

	// Copy of a modified Latin-1 source stays text. git's list pairs no copies (R117 B 3c,
	// TestZZR117b3cGapCopyExactCopyIsAddedLineByLine): it is an added file.
	copyBody := strings.Repeat("a line that stays the same in both files\n", 40)
	copyDoc := buildReviewDocWithDeletes(t,
		map[string]string{"data/src.txt": "caf\xe9\n" + copyBody},
		map[string]string{"data/src.txt": "caf\xe9 changed\n" + copyBody, "data/copy.txt": "café\n" + copyBody})
	copyIts := b3Items(copyDoc, "data/copy.txt")
	if len(copyIts) == 0 {
		t.Fatal("data/copy.txt: no item")
	}
	if fc := copyIts[0].FileChange(); fc == nil || fc.Status != changeset.Added {
		t.Fatalf("data/copy.txt: status = %v, want Added", fc)
	}
	if f := b3Facts(copyIts[0]); len(f) != 0 {
		t.Errorf("data/copy.txt: copy of Latin-1 source got binary row %q", f)
	}

	// CRLF text file is NOT treated as binary: it still paints green/red live.
	crlfIts := itemsOf("src/crlf.txt")
	if len(crlfIts) != 1 {
		t.Fatalf("src/crlf.txt: got %d items, want 1", len(crlfIts))
	}
	if head := bbItemHead(snap, crlfIts[0].Content); strings.Contains(head, reviewdoc.BytesNotShown) {
		t.Errorf("src/crlf.txt falsely shown as binary: %q", head)
	}
	crlfDoc := docs["src/crlf.txt"]
	if ft := src.tints[crlfDoc]; ft == nil || ft.noBase || len(ft.at(crlfDoc.Buf.Snapshot())) == 0 {
		t.Errorf("src/crlf.txt lost live green tint: ft=%+v", ft)
	}
}

func TestBinaryBasePastCapHeld(t *testing.T) {
	// Past-cap (MaxFiles=1) held NUL-binary modified and deleted files:
	// 0 owned copy Documents built, R81a rows shown immediately, no green/red/loading.
	oldFiles := map[string]string{
		"a_cap.go":      "package p\n\nfunc Cap() int { return 1 }\n",
		"z_bin.dat":     "\x00\x01old bin",
		"z_del_bin.dat": "\x00\x01gone bin",
	}
	newFiles := map[string]string{
		"a_cap.go":      "package p\n\nfunc Cap() int { return 2 } //nolint\n",
		"z_bin.dat":     "\x00\x02new bin!",
		"z_del_bin.dat": "\x00gone",
	}
	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	dCap := view.NewDocument(newFiles["a_cap.go"], buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1
	snap := src.Update(doc, opts)
	if got := ownedCopyCount(src); got != 0 {
		t.Fatalf("ownedCopyCount = %d, want 0 (paint-only copies)", got)
	}
	for _, p := range []string{"z_bin.dat", "z_del_bin.dat"} {
		var it *reviewdoc.Item
		for _, x := range doc.Items {
			if x.NewPath == p || x.OldPath == p {
				it = x
				break
			}
		}
		if it == nil {
			t.Fatalf("missing item for %s", p)
		}
		head := bbItemHead(snap, it.Content)
		if !strings.Contains(head, "binary") || !strings.Contains(head, reviewdoc.BytesNotShown) {
			t.Errorf("%s: past-cap head = %q, want R81a row", p, head)
		}
		if wins := bbAssertNoGreenRedOrLoading(t, snap, it); wins != 0 {
			t.Errorf("%s: past-cap binary item has %d TextWindows, want 0", p, wins)
		}
	}
}

func TestBinaryBase2000ItemsR102Flat(t *testing.T) {
	const (
		nFiles = 2000
		budget = 512 * 64 // ui.codeStep
	)
	oldFiles := make(map[string]string, nFiles)
	newFiles := make(map[string]string, nFiles)
	docs := map[string]*view.Document{}
	for i := range nFiles {
		switch i % 4 {
		case 0:
			p := fmt.Sprintf("bin/f%04d.bin", i)
			oldFiles[p] = fmt.Sprintf("\x00\x01bin%04d", i)
			newFiles[p] = fmt.Sprintf("\x00\x02bin%04d!", i)
		case 1:
			p := fmt.Sprintf("lat/f%04d.dat", i)
			oldFiles[p] = fmt.Sprintf("caf\xe9 old %04d\n", i)
			newFiles[p] = fmt.Sprintf("caf\xe9 new %04d!\n", i)
		case 2:
			p := fmt.Sprintf("del/f%04d.bin", i)
			oldFiles[p] = fmt.Sprintf("\x00\x01gone %04d\n", i)
			newFiles[p] = "\x00gone"
		default:
			p := fmt.Sprintf("txt/f%04d.txt", i)
			oldFiles[p] = fmt.Sprintf("old %04d\n", i)
			newFiles[p] = fmt.Sprintf("new %04d\n", i)
			d := view.NewDocument(newFiles[p], buffer.Options{})
			t.Cleanup(d.Close)
			docs[p] = d
		}
	}
	doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	if len(doc.Items) < nFiles {
		t.Fatalf("premise: want >= %d items, got %d", nFiles, len(doc.Items))
	}
	src := New(&memBuffers{docs: docs})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	src.Begin(doc, opts)
	maxTicks := 0
	for {
		done := src.Step(budget, 0)
		if tk := src.Ticks(); tk > maxTicks {
			maxTicks = tk
		}
		if done {
			break
		}
	}
	if maxTicks > 2*budget {
		t.Errorf("2000-item binary/non-UTF-8 review slice spiked to %d ticks (budget %d)", maxTicks, budget)
	}
	if got := ownedCopyCount(src); got != 0 {
		t.Errorf("ownedCopyCount = %d at build, want 0", got)
	}
}

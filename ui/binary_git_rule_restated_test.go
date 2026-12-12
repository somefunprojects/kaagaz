package ui

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// Restated from TestZZNeonBinarySymlinkControlTargetNotHidden under the front's
// 2026-12-05 git-rule ruling: a POSIX symlink whose target contains control
// bytes is never hidden as binary — its target is shown escaped in the pane and
// carries R14's "hidden or unusual characters" reason.
func TestBinaryGitRuleSymlinkControlTargetShownEscaped(t *testing.T) {
	target := "\x01\x01\x01\x01\x01\x01/etc/passwd"
	r := newR77(t, nil)
	if err := os.MkdirAll(filepath.Join(r.o.Root, "z"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(r.o.Root, "z/link")); err != nil {
		t.Fatal(err)
	}
	r.reload()

	snap := r.w.ReviewComposite()
	var it *reviewdoc.Item
	for _, x := range snap.Doc.Items {
		if x.NewPath == "z/link" {
			it = x
			break
		}
	}
	if it == nil {
		t.Fatal("premise: z/link item missing from review")
	}
	if len(it.Excerpts) != 1 || it.Excerpts[0].Content != changeset.Symlink {
		t.Fatalf("premise: z/link excerpts = %+v, want Symlink", it.Excerpts)
	}
	if f, ok := it.BinaryFacts(0); ok {
		t.Errorf("z/link: symlink treated as binary by BinaryFacts: %q", f)
	}
	drawn := r81Drawn(t, snap)[it.Content]
	if drawn == nil || len(drawn[1]) == 0 || !strings.Contains(strings.Join(drawn[1], ""), "/etc/passwd") {
		t.Errorf("z/link: symlink target %q hidden in pane; drawn=%v, heads=%q", target, drawn, r81Heads(snap, it))
	}
	if !slices.ContainsFunc(it.Reasons, func(rs reviewdoc.Reason) bool { return rs.Plain() == "hidden or unusual characters" }) {
		t.Errorf("z/link: symlink with control chars lost \"hidden or unusual characters\" reason: %v", it.Reasons)
	}
}

// Restated from TestZZNeonBinaryControlTextTurnedBinaryShowsSuspicionInPane
// under the front's 2026-12-05 git-rule ruling:
//  1. Adding >30% control bytes (no NUL) to a script keeps it as text, shows
//     its bytes escaped in the pane (never hidden), and shows an amber
//     "hidden or unusual characters" suspicion badge.
//  2. Turning a script binary with a NUL byte hides the binary side behind
//     R81a's row and shows an amber "text file became binary" suspicion badge.
func TestBinaryGitRuleControlTextEscapedAndNulTurnedBinarySuspicion(t *testing.T) {
	oldText := []byte("#!/bin/sh\necho ok\n")
	newCtrl := []byte("\x01\x01\x01\x01\x01\x01\x01\x01\x01\x01echo pwn\n")
	newNul := []byte("\x00\x01\x02echo pwn\n")
	rig := r81Rig(t, []r81File{
		{path: "tools/ctrl.sh", base: oldText, target: newCtrl, mode: 0o644},
		{path: "tools/nul.sh", base: oldText, target: newNul, mode: 0o644},
	})
	snap := rig.w.ReviewComposite()
	findItem := func(p string) *reviewdoc.Item {
		for _, x := range snap.Doc.Items {
			if x.NewPath == p {
				return x
			}
		}
		return nil
	}
	suspicionsOf := func(it *reviewdoc.Item) []string {
		var out []string
		for i := range snap.Len() {
			if x := snap.Item(i); x.Head != nil {
				if of := snap.ItemOf(x.ID); of != nil && of.Content == it.Content {
					for _, c := range x.Head.Cells {
						if c.Role == view.CellSuspicion {
							out = append(out, c.Text)
						}
					}
				}
			}
		}
		return out
	}

	ctrl := findItem("tools/ctrl.sh")
	if ctrl == nil {
		t.Fatal("premise: tools/ctrl.sh missing")
	}
	if f, ok := ctrl.BinaryFacts(0); ok {
		t.Errorf("tools/ctrl.sh (no NUL): unexpectedly hidden behind BinaryFacts %q", f)
	}
	if !slices.ContainsFunc(ctrl.Reasons, func(rs reviewdoc.Reason) bool { return rs.Plain() == "hidden or unusual characters" }) {
		t.Errorf("tools/ctrl.sh: missing \"hidden or unusual characters\" reason: %v", ctrl.Reasons)
	}
	if s := suspicionsOf(ctrl); len(s) == 0 {
		t.Errorf("tools/ctrl.sh: missing amber suspicion badge; heads=%q", r81Heads(snap, ctrl))
	}
	if drawn := r81Drawn(t, snap)[ctrl.Content]; drawn == nil || !strings.Contains(strings.Join(drawn[1], ""), "echo pwn") {
		t.Errorf("tools/ctrl.sh: control-byte text hidden in pane; drawn=%v", drawn)
	}

	nul := findItem("tools/nul.sh")
	if nul == nil {
		t.Fatal("premise: tools/nul.sh missing")
	}
	if !slices.ContainsFunc(nul.Reasons, func(rs reviewdoc.Reason) bool { return rs.Plain() == "text file became binary" }) {
		t.Errorf("tools/nul.sh: missing \"text file became binary\" reason: %v", nul.Reasons)
	}
	if s := suspicionsOf(nul); len(s) == 0 {
		t.Errorf("tools/nul.sh: missing amber suspicion badge; heads=%q", r81Heads(snap, nul))
	}
}

// Restated from TestHyd2ReviewPagesMixedBinaryAndTextSides under the front's
// 2026-12-05 git-rule ruling: only NUL-in-first-8000 sides render as
// ±binary, N bytes, sha256 <12 hex>; text sides keep their lines, and a file
// whose first NUL is past byte 8000 stays text and shows its escaped line
// (+after\u{0}nul) instead of +binary.
func TestBinaryGitRuleReviewPagesMixedSidesAndLateNul(t *testing.T) {
	t2bOld := "old_plain_line_1\nold_plain_line_2\n"
	t2bNew := "\x00\x01\x02\xff"
	b2tOld := "\x00\x01\x02\x03"
	b2tNew := "package main\n\nfunc RecoveredCode() {}\n"
	prefix := strings.Repeat("keep\n", 1800) // 9000 bytes (> 8000)
	nulLateOld := prefix + "before_nul\n"
	nulLateNew := prefix + "after\x00nul\n"

	base := map[string]string{
		"main.go":      "package main\n\nfunc main() {}\n",
		"t2b.txt":      t2bOld,
		"b2t.go":       b2tOld,
		"nul_late.txt": nulLateOld,
	}
	wk := map[string]string{
		"t2b.txt":      t2bNew,
		"b2t.go":       b2tNew,
		"nul_late.txt": nulLateNew,
	}
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))

	for _, fm := range []int{wire.MaxFrame, 4096} {
		var text string
		_, _, err := g.serve(t, func() (err error) {
			text, _, err = allPages(context.Background(), ctl, fm)
			return err
		})
		if err != nil {
			t.Fatalf("frame %d: %v", fm, err)
		}
		if hexDumpLine.MatchString(text) {
			t.Fatalf("frame %d: hex dump leaked:\n%s", fm, hexDumpLine.FindString(text))
		}

		// 1. text -> binary: new side is +binary, old text lines remain visible.
		sec, ok := hyd2ItemSection(text, "t2b.txt")
		if !ok {
			t.Fatalf("frame %d: missing t2b.txt item", fm)
		}
		wantNew := fmt.Sprintf("+binary, %d bytes, sha256 %s", len(t2bNew), hyd2BinaryHash12([]byte(t2bNew)))
		if !strings.Contains(sec, wantNew) {
			t.Errorf("frame %d: t2b.txt missing %q:\n%s", fm, wantNew, sec)
		}
		if strings.Contains(sec, "-binary,") || !strings.Contains(sec, "-old_plain_line_1") {
			t.Errorf("frame %d: t2b.txt hid text old side as binary:\n%s", fm, sec)
		}

		// 2. binary -> text: old side is -binary, new Go code remains visible.
		sec, ok = hyd2ItemSection(text, "b2t.go")
		if !ok {
			t.Fatalf("frame %d: missing b2t.go item", fm)
		}
		wantOld := fmt.Sprintf("-binary, %d bytes, sha256 %s", len(b2tOld), hyd2BinaryHash12([]byte(b2tOld)))
		if !strings.Contains(sec, wantOld) {
			t.Errorf("frame %d: b2t.go missing %q:\n%s", fm, wantOld, sec)
		}
		if strings.Contains(sec, "+binary,") || !strings.Contains(sec, "+func RecoveredCode() {}") {
			t.Errorf("frame %d: b2t.go hid text new side as binary:\n%s", fm, sec)
		}

		// 3. NUL past 8000 bytes: text under git's rule, both sides shown as lines.
		sec, ok = hyd2ItemSection(text, "nul_late.txt")
		if !ok {
			t.Fatalf("frame %d: missing nul_late.txt item", fm)
		}
		if strings.Contains(sec, "binary,") || !strings.Contains(sec, "-before_nul") || !strings.Contains(sec, `+after\u{0}nul`) {
			t.Errorf("frame %d: nul_late.txt (NUL past 8000) should stay escaped text:\n%s", fm, sec)
		}
	}
}

// Restated from TestHyd2ReviewPagesBinaryEdgeCases under the front's
// 2026-12-05 git-rule ruling: empty binary transitions and mode-only binary
// changes keep their ±binary rules, while an added file whose first NUL is
// past byte 8000 stays text and shows its escaped lines instead of +binary.
func TestBinaryGitRuleReviewPagesEdgeCasesAndLateNulAdd(t *testing.T) {
	emptyToBin := "\x00\x01\x02"
	binToEmpty := "\x00\x01\x02\x04"
	lateAdd := strings.Repeat("line\n", 1800) + "\x00tail\n" // 9006 bytes, NUL past 8000

	base := map[string]string{
		"main.go":          "package main\n\nfunc main() {}\n",
		"empty_to_bin.dat": "",
		"bin_to_empty.dat": binToEmpty,
		"mode_bin.dat":     "\x00\xff\xfe\x01",
	}
	root, err := filepath.EvalSymlinks(grepo(t, base, nil))
	if err != nil {
		t.Fatal(err)
	}
	gwrite(t, root, map[string]string{
		"empty_to_bin.dat": emptyToBin,
		"late_add.dat":     lateAdd,
	})
	if err := os.WriteFile(filepath.Join(root, "bin_to_empty.dat"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "empty_added.bin"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "mode_bin.dat"), 0o755); err != nil {
		t.Fatal(err)
	}

	g := gopen(t, gscene{root: root, open: "main.go"}, reviewdoc.NewMemStore())
	g.frame()
	g.land()
	g.rest()
	g.settle(t)

	ctl := NewControl(g.w, wire.NewHub(nil))
	var text string
	_, _, err = g.serve(t, func() (err error) {
		text, _, err = allPages(context.Background(), ctl, wire.MaxFrame)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if hexDumpLine.MatchString(text) {
		t.Fatalf("hex dump in review text:\n%s", hexDumpLine.FindString(text))
	}

	// empty -> binary: +binary only, no -binary.
	if sec, ok := hyd2ItemSection(text, "empty_to_bin.dat"); !ok {
		t.Fatal("missing empty_to_bin.dat")
	} else {
		want := fmt.Sprintf("+binary, %d bytes, sha256 %s", len(emptyToBin), hyd2BinaryHash12([]byte(emptyToBin)))
		if !strings.Contains(sec, want) || strings.Contains(sec, "-binary,") {
			t.Errorf("empty_to_bin.dat unexpected:\n%s", sec)
		}
	}

	// binary -> empty: -binary only, no +binary.
	if sec, ok := hyd2ItemSection(text, "bin_to_empty.dat"); !ok {
		t.Fatal("missing bin_to_empty.dat")
	} else {
		want := fmt.Sprintf("-binary, %d bytes, sha256 %s", len(binToEmpty), hyd2BinaryHash12([]byte(binToEmpty)))
		if !strings.Contains(sec, want) || strings.Contains(sec, "+binary,") {
			t.Errorf("bin_to_empty.dat unexpected:\n%s", sec)
		}
	}

	// empty added file: no ±binary line.
	if sec, ok := hyd2ItemSection(text, "empty_added.bin"); !ok {
		t.Fatal("missing empty_added.bin")
	} else if strings.Contains(sec, "binary,") {
		t.Errorf("empty_added.bin should not have binary line:\n%s", sec)
	}

	// added file with NUL past 8000 bytes: text under git's rule, lines escaped.
	if sec, ok := hyd2ItemSection(text, "late_add.dat"); !ok {
		t.Fatal("missing late_add.dat")
	} else if strings.Contains(sec, "binary,") || !strings.Contains(sec, "+line") || !strings.Contains(sec, `+\u{0}tail`) {
		t.Errorf("late_add.dat (NUL past 8000) should stay escaped text:\n%s", sec)
	}

	// mode-only change on binary: mode change shown, no ±binary content line.
	if sec, ok := hyd2ItemSection(text, "mode_bin.dat"); !ok {
		t.Fatal("missing mode_bin.dat")
	} else if !strings.Contains(sec, "100644→100755") || strings.Contains(sec, "binary,") {
		t.Errorf("mode_bin.dat unexpected:\n%s", sec)
	}
}

// Restated from TestReviewTextBinaryIsOneLine under the front's 2026-12-05
// git-rule ruling:
//  1. Every NUL-binary side (first 8000 raw bytes contain NUL) renders as one
//     line ("±binary, N bytes, sha256 …"), never a hex dump or escaped dump,
//     keeping the review text small while the pane's own text still shows every
//     byte (R16).
//  2. Invalid UTF-8 without NUL (like Latin-1 or stray invalid bytes) is text
//     under git's rule and renders as escaped text lines rather than ±binary.
func TestBinaryGitRuleReviewTextBinaryIsOneLine(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	noise := func(n int) string {
		b := make([]byte, n)
		rnd.Read(b)
		return string(b)
	}
	nul := "header\x00" + strings.Repeat("abc\x00def\n", 3000)
	base := map[string]string{
		"main.go":         "package main\n\nfunc main() {}\n",
		"gone/old.ttf":    noise(200 << 10),
		"gone/nul.dat":    nul,
		"mod/image.png":   "\x89PNG\r\n\x1a\n" + noise(100<<10),
		"mod/bad.txt":     "old \xff\xfe\xfd line\n",
		"mod/becomes.txt": "plain text\n",
	}
	wk := map[string]string{
		"gone/old.ttf":           "",
		"gone/nul.dat":           "",
		"new/Inter.ttf":          noise(400 << 10),
		"new/nul.dat":            "other\x00" + noise(5000),
		"new/bad.txt":            "new \xc3\x28 line\n",
		"mod/image.png":          "\x89PNG\r\n\x1a\n" + noise(120<<10),
		"mod/bad.txt":            "mod \xff\xfe\xfd line\n",
		"mod/becomes.txt":        "now \x00 binary\n",
		"new/plain_neighbour.go": "package new\n\nvar X = 1\n",
	}
	g := rtOpen(t, base, wk)
	ctl := NewControl(g.w, wire.NewHub(nil))
	var text string
	if _, _, err := g.serve(t, func() (err error) { text, _, err = allPages(context.Background(), ctl, wire.MaxFrame); return err }); err != nil {
		t.Fatal(err)
	}
	pane := g.w.ReviewText()
	if hexDumpLine.MatchString(text) {
		t.Errorf("the review text has a hex dump:\n%s", hexDumpLine.FindString(text))
	}
	if len(text) > 32<<10 {
		t.Errorf("the review text of a few binary files is %d bytes", len(text))
	}
	binLine := regexp.MustCompile(`(?m)^[-+]binary, \d+ bytes, sha256 [0-9a-f]{12}$`)
	for _, p := range []string{"gone/old.ttf", "gone/nul.dat", "new/Inter.ttf", "new/nul.dat", "mod/image.png", "mod/becomes.txt"} {
		rest, ok := hyd2ItemSection(text, p)
		if !ok {
			t.Errorf("%s has no item in the review text", p)
			continue
		}
		if !binLine.MatchString(rest) {
			t.Errorf("%s: no one-line binary side in its item:\n%s", p, clipTo(rest, 600))
		}
	}
	for _, p := range []string{"new/bad.txt", "mod/bad.txt"} {
		rest, ok := hyd2ItemSection(text, p)
		if !ok {
			t.Errorf("%s has no item in the review text", p)
			continue
		}
		if binLine.MatchString(rest) || !strings.Contains(rest, `\x`) {
			t.Errorf("%s (NUL-free invalid UTF-8): want escaped text lines, not ±binary:\n%s", p, clipTo(rest, 600))
		}
	}
	if !strings.Contains(text, "+var X = 1") {
		t.Errorf("a text file beside them lost its lines")
	}
	if !hexDumpLine.MatchString(pane) && !strings.Contains(pane, "\\x00") {
		t.Errorf("premise: the pane's own text shows every byte (a hex dump or escapes)")
	}
}

// End-to-end verification of the now-side BOM window fix for file tab change
// marks (pollChanges -> chgDiffSnap) and blame (stepBlame -> isBinarySnap): a
// UTF-8 file with a BOM and a NUL at raw byte 8001 is text by git's rule and
// gets change marks on line 1 without blame calling it binary.
func TestBinaryGitRuleBOMWindowNowSideMarks(t *testing.T) {
	mk := func(first string) []byte {
		raw := []byte("\xef\xbb\xbf" + first)
		for len(raw) < 8001 {
			raw = append(raw, "abcdefghijklmnopqrstuvwxyz\n"...)
		}
		raw = append(raw[:8001], 0)
		return append(raw, "\ntail\n"...)
	}
	base, now := mk("first line\n"), mk("first line changed\n")
	if changeset.IsBinary(base) || changeset.IsBinary(now) {
		t.Fatal("premise: NUL at raw 8001 is past 8000")
	}
	b, err := buffer.Open(bytes.NewReader(now), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	snap := b.Snapshot()
	bt, none := chgText(base)
	if none {
		t.Fatal("premise: base is text")
	}
	spans, _, ok := chgDiffSnap(context.Background(), bt, snap)
	if !ok || len(spans) == 0 {
		t.Fatalf("chgDiffSnap: ok=%v spans=%v, want marks on line 1", ok, spans)
	}
	if isBinarySnap(snap) {
		t.Fatalf("isBinarySnap = true for BOM + NUL at raw 8001, want false")
	}

	// Also verify end-to-end through a real Workspace tab (pollChanges).
	root := grepo(t, map[string]string{"f.txt": string(base)}, map[string]string{"f.txt": string(now)})
	g := gopen(t, gscene{root: root, open: "f.txt"}, reviewdoc.NewMemStore())
	g.frame()
	g.land()
	g.rest()
	g.settle(t)
	if g.w.cur == nil || len(g.w.cur.chg.spans) == 0 {
		t.Fatalf("workspace tab pollChanges produced 0 change marks for BOM + NUL@8001 file")
	}
}

// End-to-end verification of read-only stray-byte file tab change marks:
// text/buffer keeps invalid UTF-8 read-only (lossless E1 save), and pollChanges
// diffs the preserved raw bytes via chgDiffSnap so the file tab shows change
// marks on line 2 just as the review does.
func TestBinaryGitRuleStrayByteWorkingFileTabMarks(t *testing.T) {
	base := []byte("one\ntwo\nthree\n")
	now := []byte("one\ntw\xe9\nthree\n")
	b, err := buffer.Open(bytes.NewReader(now), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	snap := b.Snapshot()
	if !snap.ReadOnly() {
		t.Fatal("premise: invalid UTF-8 opens read-only in text/buffer (E1)")
	}
	bt, none := chgText(base)
	if none {
		t.Fatal("premise: base is text")
	}
	spans, _, ok := chgDiffSnap(context.Background(), bt, snap)
	if !ok || len(spans) != 1 {
		t.Fatalf("chgDiffSnap on read-only stray-byte snap: ok=%v spans=%v, want 1 span on line 2", ok, spans)
	}
	if gotLine := snap.Text().OffsetToPoint(spans[0].from).Line; gotLine != 1 {
		t.Fatalf("chgDiffSnap mark line = %d (1-based %d), want line 2 (spans=%v)", gotLine, gotLine+1, spans)
	}
	if isBinarySnap(snap) {
		t.Fatalf("isBinarySnap = true for stray-byte text file, want false")
	}

	// End-to-end through a real Workspace tab (pollChanges).
	root := grepo(t, map[string]string{"f.txt": string(base)}, map[string]string{"f.txt": string(now)})
	g := gopen(t, gscene{root: root, open: "f.txt"}, reviewdoc.NewMemStore())
	g.frame()
	g.land()
	g.rest()
	g.settle(t)
	if g.w.cur == nil || len(g.w.cur.chg.spans) != 1 {
		t.Fatalf("workspace tab pollChanges spans=%v, want 1 span on line 2", g.w.cur.chg.spans)
	}
	tabTxt := g.w.cur.doc.Buf.Snapshot().Text()
	if gotLine := tabTxt.OffsetToPoint(g.w.cur.chg.spans[0].from).Line; gotLine != 1 {
		t.Fatalf("workspace tab mark line = %d (1-based %d), want line 2 (spans=%v)", gotLine, gotLine+1, g.w.cur.chg.spans)
	}
}

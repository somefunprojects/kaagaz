package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

func revCNWorkspace(t *testing.T, files map[string]string, open ...string) (*Workspace, *surface) {
	t.Helper()
	w, s, _ := newSearchIn(t, files)
	s.size = port.Point{X: 1100, Y: 900}
	for _, name := range open {
		if w.tabs[name] == nil {
			if err := w.Open(s.h, name, nil); err != nil {
				t.Fatal(err)
			}
			s.settle()
		}
	}
	return w, s
}

func revCNHintDraws(w *Workspace, s *surface, W float32) ([]string, *fcCanvas) {
	w.msg = ""
	c := fcFrame(w, s.h, time.Now(), port.Point{X: W, Y: 900})
	return fcIn(c, w.lay.hint), c
}

func revCNHintWithMsg(w *Workspace, s *surface, W float32, now time.Time) ([]string, *fcCanvas) {
	c := fcFrame(w, s.h, now, port.Point{X: W, Y: 900})
	return fcIn(c, w.lay.hint), c
}

// 1. Both sides show files (a.go on paneLeft, b.go on paneRight). In LayoutFile
// or narrow collapsed split, the hidden side's conflict is never carried at all
// because fileSide() returns the focused side (w.kside) and paintHeaders only
// calls carryFileCounters for p == fs.
func TestZZRevConflictNamesHiddenFileBehindOtherFile(t *testing.T) {
	setupTwoFiles := func(t *testing.T) (*Workspace, *surface) {
		t.Helper()
		w, s := revCNWorkspace(t, map[string]string{
			"a.go": searchA,
			"b.go": "beta one\nbeta two\n",
		}, "b.go")
		w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["b.go"]))
		w.moveTab(s.h, paneRight)
		w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
		s.settle()
		if w.sides[paneLeft].cur == nil || w.sides[paneLeft].cur.file.path != "a.go" {
			t.Fatalf("premise: paneLeft cur = %v", w.sides[paneLeft].cur)
		}
		if w.sides[paneRight].cur == nil || w.sides[paneRight].cur.file.path != "b.go" {
			t.Fatalf("premise: paneRight cur = %v", w.sides[paneRight].cur)
		}
		return w, s
	}

	t.Run("layout_file_hidden_left", func(t *testing.T) {
		w, s := setupTwoFiles(t)
		cnConflict(t, w, s, "a.go")
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneRight)
		hint := cnHint(w, s, 1100)
		if visible(w.lay.body[paneLeft]) {
			t.Fatalf("premise: paneLeft visible in LayoutFile")
		}
		if !strings.Contains(hint, "a.go: CONFLICT") {
			t.Fatalf("hidden file side a.go (while b.go is shown) not named on key line: %q", hint)
		}
	})

	t.Run("narrow_collapsed_hidden_left", func(t *testing.T) {
		w, s := setupTwoFiles(t)
		cnConflict(t, w, s, "a.go")
		w.cfg.Layout = LayoutSplit
		w.focusSide(s.h, paneRight)
		W := cnCollapseW(w) - 1
		hint := cnHint(w, s, W)
		if visible(w.lay.body[paneLeft]) {
			t.Fatalf("premise: paneLeft visible at W=%v", W)
		}
		if !strings.Contains(hint, "a.go: CONFLICT") {
			t.Fatalf("collapsed file side a.go (while b.go is shown) not named on key line: %q", hint)
		}
	})

	t.Run("layout_file_hidden_right", func(t *testing.T) {
		w, s := setupTwoFiles(t)
		cnConflict(t, w, s, "b.go")
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneLeft)
		hint := cnHint(w, s, 1100)
		if visible(w.lay.body[paneRight]) {
			t.Fatalf("premise: paneRight visible in LayoutFile")
		}
		if !strings.Contains(hint, "b.go: CONFLICT") {
			t.Fatalf("hidden file side b.go (while a.go is shown) not named on key line: %q", hint)
		}
	})
}

// 2. The shown tab has the same base name as the hidden conflicted file
// (dir2/x.go shown on paneRight, dir1/x.go conflicted on hidden paneLeft).
// Hidden dir1/x.go's conflict is completely silent on the key line.
func TestZZRevConflictNamesShownSameBaseAsHidden(t *testing.T) {
	w, s := revCNWorkspace(t, map[string]string{
		"a.go":      searchA,
		"dir1/x.go": "package dir1\nfunc One() {}\n",
		"dir2/x.go": "package dir2\nfunc Two() {}\n",
	}, "dir1/x.go", "dir2/x.go")
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["dir2/x.go"]))
	w.moveTab(s.h, paneRight)
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["dir1/x.go"]))
	s.settle()
	cnConflict(t, w, s, "dir1/x.go")

	w.cfg.Layout = LayoutFile
	w.focusSide(s.h, paneRight)
	hint := cnHint(w, s, 1100)
	if visible(w.lay.body[paneLeft]) {
		t.Fatalf("premise: paneLeft visible")
	}
	if !strings.Contains(hint, "dir1/x.go: CONFLICT") {
		t.Fatalf("hidden dir1/x.go while dir2/x.go is shown: want dir1/x.go: CONFLICT on key line, got %q", hint)
	}
}

// 3. Keys tab (?) open over a conflicted file on a visible side: a.go is not on
// the screen, yet paintHeaders puts a.go's conflict bare into the Keys header
// (and carries it bare when narrow) with no file name.
func TestZZRevConflictNamesKeysTabOverConflictedFile(t *testing.T) {
	w, s := revCNWorkspace(t, map[string]string{
		"a.go": searchA,
	})
	cnConflict(t, w, s, "a.go")
	w.openKeys(s.h)
	s.settle()
	if !w.focusIs(kindKeys) {
		t.Fatalf("premise: expected Keys tab focused, got %v", w.Focus())
	}

	t.Run("wide_keys_header_and_keyline", func(t *testing.T) {
		hint, c := revCNHintDraws(w, s, 1100)
		head := strings.Join(fcIn(c, w.lay.head[paneLeft]), "")
		hintStr := strings.Join(hint, "")
		if (strings.Contains(head, "CHANGED ON DISK") || strings.Contains(head, "CONFLICT")) && !strings.Contains(head, "a.go") {
			t.Fatalf("Keys tab header shows bare conflict for hidden a.go without naming a.go: header=%q keyline=%q", head, hintStr)
		}
		if !strings.Contains(hintStr, "a.go: CONFLICT") {
			t.Fatalf("expected hidden a.go's conflict named on key line while Keys tab is shown: header=%q keyline=%q", head, hintStr)
		}
	})

	t.Run("narrow_keys_header_no_bare_conflict", func(t *testing.T) {
		for x := float32(280); x >= 250; x -= 2 {
			hint, c := revCNHintDraws(w, s, x)
			hintStr := strings.Join(hint, "")
			head := strings.Join(fcIn(c, w.lay.head[paneLeft]), "")
			if strings.Contains(hintStr, "CONFLICT") && !strings.Contains(hintStr, "a.go: CONFLICT") {
				t.Fatalf("width %v: Keys tab shown (a.go hidden), key line shows bare CONFLICT without a.go: %q (header %q)", x, hintStr, head)
			}
			if (strings.Contains(head, "CHANGED ON DISK") || strings.Contains(head, "CONFLICT")) && !strings.Contains(head, "a.go") {
				t.Fatalf("width %v: Keys header shows bare conflict without a.go: %q", x, head)
			}
		}
	})
}

// 4. Same file split onto both sides, hidden behind Results in one-pane LayoutFile:
// layTabs feeds paneTabs() (containing both views of dir/sub/m.go) to tabNames so
// the visible strip labels the tab "dir/sub/m.go", while stripName deduplicates via
// w.strip() so the key line says "m.go: CONFLICT".
func TestZZRevConflictNamesSplitSameFileStripMismatch(t *testing.T) {
	w, s := revCNWorkspace(t, map[string]string{
		"a.go":         searchA,
		"dir/sub/m.go": "package sub\nfunc M() {}\n",
		"b.go":         "beta one\n",
	}, "dir/sub/m.go")
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["dir/sub/m.go"]))
	w.splitTab(s.h)
	s.settle()
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	cnConflict(t, w, s, "dir/sub/m.go")
	w.cfg.Layout = LayoutFile
	w.focusSide(s.h, paneRight)

	hint := cnHint(w, s, 1100)
	if visible(w.lay.body[paneLeft]) {
		t.Fatalf("premise: paneLeft visible")
	}
	sl := &w.lay.strips[paneRight]
	var stripLabel string
	for i, v := range sl.tabsOf {
		if v.kind == kindFile && v.file.path == "dir/sub/m.go" {
			stripLabel = sl.tabSpecs[i].Name
			break
		}
	}
	if stripLabel == "" {
		t.Fatalf("premise: dir/sub/m.go not in one-pane strip: %+v", sl.tabSpecs)
	}
	want := stripLabel + ": CONFLICT"
	if !strings.Contains(hint, want) {
		t.Fatalf("strip calls hidden tab %q, so key line should say %q, got %q", stripLabel, want, hint)
	}
}

// 5. Carried refusal before nk (dotted = [msg, nk]): paintHint subtracts msg
// from room when drawing it, but never removes msg from need, so line 2485
// double-counts msg and drops "a.go: " even with >150 px of room to spare —
// showing bare "CONFLICT" under the unrelated Review tab.
func TestZZRevConflictNamesCarriedRefusalDoubleCountDropsName(t *testing.T) {
	w, s := cnSetup(t, "a.go")
	w.toReview(s.h)
	s.settle()
	w.cfg.Layout = LayoutFile
	w.focusSide(s.h, paneRight)

	now := time.Now()
	// At W=500, limit-x=456; msg short form "3 not shown: outside" is 160px.
	// need=(160+36)+(64+36)=296 <= 456 -> room=456.
	// After msg (160+20=180), 276px remain — 164px more than "a.go: CONFLICT" (112px).
	// Yet paintHint checks need-d+width("a.go: ") (308) <= 276 -> false, dropping "a.go: ".
	w.msg, w.msgAt, w.msgForms = "3 not shown: outside the workspace", now, nil
	draws, _ := revCNHintWithMsg(w, s, 500, now)
	hint := strings.Join(draws, "")
	if !strings.Contains(hint, "a.go: CONFLICT") {
		t.Fatalf("W=500 with ample room beside carried refusal: dropped file name on key line (bare CONFLICT under Review tab): %q", hint)
	}
}

// 6. Carried refusal with forms before nk (dotted = [msg, nk]): paintHint lets
// msg expand via fitForm(room) without reserving room for nk, chopping CONFLICT
// mid-word ("CONFL…") at widths where both short forms fit whole.
func TestZZRevConflictNamesCarriedRefusalFormsCutsConflict(t *testing.T) {
	w, s := cnSetup(t, "a.go")
	w.focusSide(s.h, paneRight)
	w.moveTab(s.h, paneLeft)
	w.focusSide(s.h, paneLeft)
	w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
	w.moveTab(s.h, paneRight)
	s.settle()
	w.cfg.Layout = LayoutFile
	w.focusSide(s.h, paneLeft)

	now := time.Now()
	forms := []string{
		"3 not shown: outside the workspace — open a file inside",
		"3 not shown: outside",
		"3 not shown",
	}
	sp := &w.th.Space
	minBoth := w.width(forms[len(forms)-1]) + w.width("CONFLICT") + 2*(sp.HeaderGap+sp.Gap+sp.Mark)
	for W := float32(700); W >= 240; W -= 10 {
		if W-2*sp.Side < minBoth {
			continue
		}
		w.msg, w.msgAt, w.msgForms = forms[0], now, forms
		draws, _ := revCNHintWithMsg(w, s, W, now)
		hint := strings.Join(draws, "")
		if !strings.Contains(hint, "CONFLICT") {
			t.Fatalf("width %v: carried refusal forms before nk pushed/cut CONFLICT off key line: %q", W, hint)
		}
	}
}

// 7. Multi-byte UTF-8 disambiguated name > 390 bytes (every path component
// <= 201 bytes, legal on APFS): paintHint decides "name: CONFLICT" fits in room,
// then labelIn truncates text at 400 bytes before view.Fit — chopping CONFLICT
// mid-word (": CO") or deleting ": CONFLICT" completely.
func TestZZRevConflictNamesUTF8Over400BytesChopsConflict(t *testing.T) {
	t.Run("396_byte_name_chops_CONFLICT_to_CO", func(t *testing.T) {
		seg := strings.Repeat("क", 65)       // 195 bytes (< 255 APFS limit)
		p1 := "a/" + seg + "/" + seg + ".go" // 396 bytes; + ": CONFLICT" = 406 > 400
		p2 := "b/" + seg + "/" + seg + ".go"
		w, s := revCNWorkspace(t, map[string]string{
			"a.go": searchA,
			"b.go": "beta one\n",
			p1:     "package p1\nvar v = 1\n",
			p2:     "package p2\nvar v = 2\n",
		}, p1, p2)
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		w.switchTo(s.h, paneLeft, w.fileTab(w.tabs[p1]))
		cnConflict(t, w, s, p1)
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneRight)

		hint := cnHint(w, s, 2200)
		if !strings.Contains(hint, "CONFLICT") {
			t.Fatalf("UTF-8 disambiguated name (%d bytes) chopped CONFLICT mid-word on key line at W=2200: %q", len(p1), hint)
		}
	})

	t.Run("408_byte_name_deletes_CONFLICT_completely", func(t *testing.T) {
		seg := strings.Repeat("क", 67)       // 201 bytes
		p1 := "a/" + seg + "/" + seg + ".go" // 408 bytes > 400
		p2 := "b/" + seg + "/" + seg + ".go"
		w, s := revCNWorkspace(t, map[string]string{
			"a.go": searchA,
			"b.go": "beta one\n",
			p1:     "package p1\nvar v = 1\n",
			p2:     "package p2\nvar v = 2\n",
		}, p1, p2)
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		w.switchTo(s.h, paneLeft, w.fileTab(w.tabs[p1]))
		cnConflict(t, w, s, p1)
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneRight)

		hint := cnHint(w, s, 2300)
		if !strings.Contains(hint, "CONFLICT") {
			t.Fatalf("408-byte UTF-8 name deleted CONFLICT completely from key line at W=2300: %q", hint)
		}
	})
}

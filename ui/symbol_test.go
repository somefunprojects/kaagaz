package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/godecl"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Go to symbol (file + workspace): promises and adversarial attacks.

func TestSymbolFileOpensSelectsCaretFiltersAndJumps(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	// Put caret inside func (b *Box[K]) Width() (line 13, 0-based).
	s.caretTo(13)

	// VS Code / standalone key: cmd-shift-O.
	press(t, w, s.h, "cmd-shift-O")
	s.frame()
	if w.inp == nil || w.inp.kind != inputSymbolFile {
		t.Fatalf("cmd-shift-O did not open inputSymbolFile: inp=%v msg=%q", w.inp, w.Message())
	}
	if w.Focus() != "symbol.file" || w.CaretIn() != "symbol.file" {
		t.Fatalf("focus=%q caret=%q", w.Focus(), w.CaretIn())
	}
	rows, sel := w.SymbolFileRows()
	if len(rows) != 5 || sel != 2 || rows[sel] != "func (Box) Width" {
		t.Fatalf("rows=%v sel=%d, want sel=2 (func (Box) Width)", rows, sel)
	}

	// Esc closes without moving caret and restores focus.
	s.press(port.KeyEscape, 0)
	s.frame()
	if w.inp != nil || s.caretLine() != 13 || w.Focus() != "file" {
		t.Fatalf("after esc: inp=%v line=%d focus=%q", w.inp, s.caretLine(), w.Focus())
	}

	// Re-open, fuzzy filter for "lst" -> "func Last", press Enter -> jumps to line 17.
	press(t, w, s.h, "cmd-shift-O")
	s.frame()
	s.typ("lst")
	s.frame()
	rows, sel = w.SymbolFileRows()
	if len(rows) != 1 || rows[sel] != "func Last" {
		t.Fatalf("filtered rows=%v sel=%d, want [func Last]", rows, sel)
	}
	s.press(port.KeyEnter, 0)
	s.frame()
	if w.inp != nil {
		t.Fatal("Enter did not close symbol picker")
	}
	if got := s.caretLine(); got != 17 {
		t.Fatalf("caret line = %d, want 17 (func Last)", got)
	}

	// Nav history recorded: CmdNavBack returns to line 13.
	w.Run(s.h, CmdNavBack)
	s.frame()
	if got := s.caretLine(); got != 13 {
		t.Fatalf("after CmdNavBack: line = %d, want 13", got)
	}
}

func TestSymbolFileWorksAtNarrowWidthWithoutCrumb(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.size.X = 320 // narrow: decl crumb is hidden
	s.caretTo(5)
	if s.w.lay.fileHead.Decl.W > 0 {
		t.Fatalf("expected decl crumb hidden at width 320, got W=%v", s.w.lay.fileHead.Decl.W)
	}
	// CmdOutline does nothing when crumb is hidden, but CmdSymbolFile MUST work.
	if !w.Run(s.h, CmdSymbolFile) {
		t.Fatalf("CmdSymbolFile refused at narrow width: %q", w.Message())
	}
	s.frame()
	if w.inp == nil || w.inp.kind != inputSymbolFile {
		t.Fatalf("inputSymbolFile not open at narrow width")
	}
	s.typ("Last")
	s.frame()
	s.press(port.KeyEnter, 0)
	s.frame()
	if got := s.caretLine(); got != 17 {
		t.Fatalf("narrow jump landed on line %d, want 17", got)
	}
}

func TestSymbolFileHonestRefusals(t *testing.T) {
	// 1. Non-Go file.
	w, _, s := newOutline(t, outlineGo)
	w.openListed(s.h, "n.txt")
	s.settle()
	if w.Run(s.h, CmdSymbolFile) {
		t.Fatal("expected refusal on non-Go file")
	}
	if w.inp != nil || !strings.Contains(w.Message(), "Go") {
		t.Fatalf("unexpected msg on non-Go file: inp=%v msg=%q", w.inp, w.Message())
	}

	// 2. Keys tab.
	w.openListed(s.h, "a.go")
	s.settle()
	w.Run(s.h, CmdKeysList)
	s.frame()
	if w.Run(s.h, CmdSymbolFile) || w.inp != nil || w.Message() == "" {
		t.Fatalf("expected honest refusal on Keys tab: inp=%v msg=%q", w.inp, w.Message())
	}

	// 3. Empty Go file (no declarations).
	w2, _, s2 := newMemWorkspace(t, map[string]string{"empty.go": "package empty\n// no decls\n"}, "empty.go", nil)
	s2.settle()
	if w2.Run(s2.h, CmdSymbolFile) || w2.inp != nil || !strings.Contains(w2.Message(), "no Go declarations") {
		t.Fatalf("expected honest refusal on empty Go file: inp=%v msg=%q", w2.inp, w2.Message())
	}

	// 4. File too large for outline (> godecl.MaxBytes).
	big := "package big\nfunc A() {}\n" + strings.Repeat("// pad\n", godecl.MaxBytes/7+10)
	w3, _, s3 := newMemWorkspace(t, map[string]string{"big.go": big}, "big.go", nil)
	s3.settle()
	if w3.Run(s3.h, CmdSymbolFile) || w3.inp != nil || !strings.Contains(w3.Message(), "too large") {
		t.Fatalf("expected honest refusal on huge Go file: inp=%v msg=%q", w3.inp, w3.Message())
	}
}

// Attack 1: Agent edits file while picker is open (inserts lines above target,
// or deletes target declaration). Enter MUST re-resolve to new offset or refuse
// honestly if gone — never land on a stale offset.
func TestSymbolFileAttackAgentEditWhileOpen(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.caretTo(0)
	w.Run(s.h, CmdSymbolFile)
	s.frame()
	s.typ("Last")
	s.frame()
	rows, sel := w.SymbolFileRows()
	if len(rows) != 1 || rows[sel] != "func Last" {
		t.Fatalf("rows=%v sel=%d", rows, sel)
	}

	// Agent inserts 5 lines at top of buffer while picker is open.
	ed := w.FileEditor()
	snap := ed.Doc.Buf.Snapshot()
	ins, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "\n\n\n\n\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ed.Doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: ins}); err != nil {
		t.Fatal(err)
	}

	// Press Enter WITHOUT re-opening: must land on shifted line 17+5 = 22!
	s.press(port.KeyEnter, 0)
	s.frame()
	if got := s.caretLine(); got != 22 {
		t.Fatalf("after agent insert, landed on line %d, want 22", got)
	}

	// Now open picker again, select "func Last", and agent DELETES "func Last" before Enter.
	s.caretTo(0)
	w.Run(s.h, CmdSymbolFile)
	s.frame()
	s.typ("Last")
	s.frame()
	snap = ed.Doc.Buf.Snapshot()
	txt := snap.Text().String()
	idx := strings.Index(txt, "func Last()")
	if idx < 0 {
		t.Fatal("func Last not found")
	}
	del, err := change.New(len(txt), change.Replace{Start: idx, End: len(txt)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ed.Doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: del}); err != nil {
		t.Fatal(err)
	}
	// Press Enter directly without an intervening frame: jumpSymbolFile must
	// refuse honestly with "is no longer in the file" and refresh the list.
	s.press(port.KeyEnter, 0)
	s.frame()
	if s.caretLine() != 0 {
		t.Fatalf("jumped to deleted symbol: caret line = %d, want 0", s.caretLine())
	}
	if !strings.Contains(w.Message(), "is no longer in the file") {
		t.Fatalf("expected honest gone message, got %q", w.Message())
	}
	if w.inp == nil || w.inp.kind != inputSymbolFile {
		t.Fatal("expected file symbol picker to remain open and refreshed after gone symbol")
	}
	rows, _ = w.SymbolFileRows()
	if len(rows) != 0 {
		t.Fatalf("expected refreshed filtered rows to be empty, got %v", rows)
	}
}

func TestSymbolWorkspaceAsyncQueryJumpAndEscCancel(t *testing.T) {
	files := map[string]string{
		"a.go": "package a\nfunc Alpha() {}\n",
		"b.go": "package b\n\n\nfunc Beta() {}\n",
	}
	w, s := newFind(t, files)

	// Without SetSymbols: says one honest sentence.
	w.Run(s.h, CmdSymbolWorkspace)
	s.frame()
	if w.inp != nil || !strings.Contains(w.Message(), "no symbol index") {
		t.Fatalf("expected honest message when SetSymbols(nil): inp=%v msg=%q", w.inp, w.Message())
	}

	var cancelled bool
	w.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
		all := []WorkspaceSymbol{
			{Name: "Alpha", Kind: "func", Path: "a.go", Line: 2, Col: 6},
			{Name: "Beta", Kind: "func", Path: "b.go", Line: 4, Col: 6},
		}
		var out []WorkspaceSymbol
		for _, sym := range all {
			if query == "" || strings.Contains(strings.ToLower(sym.Name), strings.ToLower(query)) {
				out = append(out, sym)
			}
		}
		return WorkspaceSymbols{Symbols: out, Total: len(out)}, nil
	})

	// Open with VS Code / standalone key cmd-T.
	press(t, w, s.h, "cmd-T")
	s.until("ws symbols loaded", func() bool {
		s.frame()
		rs, _ := w.SymbolWorkspaceRows()
		return len(rs) == 2
	})
	s.typ("Beta")
	s.until("ws symbols filtered", func() bool {
		s.frame()
		rs, _ := w.SymbolWorkspaceRows()
		return len(rs) == 1 && rs[0].Name == "Beta"
	})
	s.press(port.KeyEnter, 0)
	s.until("opened b.go", func() bool {
		s.frame()
		return w.Summary().File == "b.go"
	})
	if w.inp != nil {
		t.Fatal("Enter did not close workspace symbol picker")
	}
	if got := s.caretLine(); got != 3 { // 0-based line 3 = 1-based line 4
		t.Fatalf("caret line = %d, want 3 (1-based line 4)", got)
	}

	// Verify Esc cancels in-flight context.
	block := make(chan struct{})
	w.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
		<-ctx.Done()
		cancelled = true
		close(block)
		return WorkspaceSymbols{}, ctx.Err()
	})
	w.Run(s.h, CmdSymbolWorkspace)
	s.frame()
	s.press(port.KeyEscape, 0)
	s.frame()
	select {
	case <-block:
	case <-time.After(2 * time.Second):
		t.Fatal("Esc did not cancel in-flight workspace symbol query")
	}
	if !cancelled || w.inp != nil {
		t.Fatalf("cancelled=%v inp=%v", cancelled, w.inp)
	}
}

// Attack 3 (R74): Target file is open with unsaved edits -> refuse jump with
// plain sentence, keep slot open, never land on stale disk line.
func TestSymbolWorkspaceAttackRefusesUnsavedFile(t *testing.T) {
	files := map[string]string{
		"a.go": "package a\nfunc Alpha() {}\n",
		"b.go": "package b\n\n\nfunc Beta() {}\n",
	}
	w, s := newFind(t, files)
	w.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
		return WorkspaceSymbols{
			Symbols: []WorkspaceSymbol{
				{Name: "Alpha", Kind: "func", Path: "a.go", Line: 2, Col: 6},
			},
			Total: 1,
		}, nil
	})

	// Modify a.go without saving.
	s.caretTo(0)
	s.typ("// unsaved edit\n")
	s.frame()
	if !w.cur.doc.Modified() {
		t.Fatal("expected a.go to be modified")
	}
	beforeLine := s.caretLine()

	w.Run(s.h, CmdSymbolWorkspace)
	s.until("loaded", func() bool {
		s.frame()
		rs, _ := w.SymbolWorkspaceRows()
		return len(rs) == 1
	})
	s.press(port.KeyEnter, 0)
	s.frame()

	if !strings.Contains(w.Message(), "unsaved changes") {
		t.Fatalf("expected unsaved edits refusal, got %q", w.Message())
	}
	if w.inp == nil || w.inp.kind != inputSymbolWorkspace {
		t.Fatal("expected workspace symbol slot to stay open on refusal")
	}
	if s.caretLine() != beforeLine {
		t.Fatalf("caret moved on refused jump: %d -> %d", beforeLine, s.caretLine())
	}
}

// Attack 4: Stale/slow async query response arriving after newer query or after
// Esc must be ignored and never overwrite list or jump.
func TestSymbolWorkspaceAttackStaleAsyncResponseIgnored(t *testing.T) {
	files := map[string]string{"a.go": "package a\nfunc A() {}\n"}
	w, s := newFind(t, files)

	slowRelease := make(chan struct{})
	w.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
		if query == "" {
			<-slowRelease
			return WorkspaceSymbols{
				Symbols: []WorkspaceSymbol{{Name: "StaleOld", Kind: "func", Path: "a.go", Line: 1}},
				Total:   1,
			}, nil
		}
		return WorkspaceSymbols{
			Symbols: []WorkspaceSymbol{{Name: "FreshNew", Kind: "func", Path: "a.go", Line: 2}},
			Total:   1,
		}, nil
	})

	w.Run(s.h, CmdSymbolWorkspace)
	s.frame()
	// Type a newer query while the first ("") is still blocked.
	s.typ("Fresh")
	s.until("fresh landed", func() bool {
		s.frame()
		rs, _ := w.SymbolWorkspaceRows()
		return len(rs) == 1 && rs[0].Name == "FreshNew"
	})

	// Now release the stale first response.
	close(slowRelease)
	time.Sleep(20 * time.Millisecond)
	s.frame()

	rs, _ := w.SymbolWorkspaceRows()
	if len(rs) != 1 || rs[0].Name != "FreshNew" {
		t.Fatalf("stale response overwrote newer results: %+v", rs)
	}
}

// Attack 6: Held Enter repeat, mouse click & wheel scroll, control char sanitization,
// honest notes, and JetBrains preset keys.
func TestSymbolStandardAxesAndJetBrainsKeys(t *testing.T) {
	// Build a file with many functions so scrolling is exercised.
	var b strings.Builder
	b.WriteString("package p\n\n")
	for i := range 30 {
		fmt.Fprintf(&b, "func Fn%02d() {}\n", i)
	}
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": b.String()}, "a.go", nil)
	s.size = port.Point{X: 800, Y: 300}
	s.c.keep = true
	s.settle()

	// JetBrains preset keys: cmd-F12 for file symbol, cmd-alt-O for workspace symbol.
	jb := PresetKeymap(PresetJetBrains)
	setKeys(w, jb)

	press(t, w, s.h, "cmd-F12")
	s.frame()
	if w.inp == nil || w.inp.kind != inputSymbolFile {
		t.Fatalf("JetBrains cmd-F12 did not open inputSymbolFile")
	}

	// Wheel scroll moves list view.
	r := w.lay.sym
	if r.Dy() <= 0 || w.lay.symRows == 0 {
		t.Fatalf("symbol list not laid out: rect=%v rows=%d", r, w.lay.symRows)
	}
	topBefore := w.inp.symFile.top
	w.Event(s.h, port.ScrollEvent{Pos: port.Point{X: r.Min.X + 10, Y: r.Min.Y + 10}, Delta: port.Point{Y: 5 * w.th.Space.NoticeRow}})
	s.frame()
	if w.inp.symFile.top <= topBefore {
		t.Fatalf("wheel scroll did not move list: top %d -> %d", topBefore, w.inp.symFile.top)
	}

	// Click on the first visible row jumps to it.
	wantLabel := w.inp.symFile.rows[w.inp.symFile.top].label
	clickPos := port.Point{X: r.Min.X + 20, Y: r.Min.Y + w.th.Space.NoticeRow/2}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: clickPos, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: clickPos, Clicks: 1})
	s.frame()
	if w.inp != nil {
		t.Fatal("click on symbol row did not close picker")
	}
	gotLine := w.FileEditor().TextView().Text.Line(s.caretLine()).String()
	if !strings.Contains(gotLine, strings.TrimPrefix(wantLabel, "func ")) {
		t.Fatalf("clicked %q, landed on line %q", wantLabel, gotLine)
	}

	// Held Enter repeat must NOT insert newlines into the file.
	beforeText := w.FileEditor().TextView().Text.String()
	press(t, w, s.h, "cmd-F12")
	s.frame()
	w.Event(s.h, port.KeyEvent{Key: port.KeyEnter})
	w.Event(s.h, port.KeyEvent{Key: port.KeyEnter, Repeat: true})
	w.Event(s.h, port.KeyEvent{Key: port.KeyEnter, Repeat: true})
	w.Event(s.h, port.KeyRelease{Key: port.KeyEnter})
	s.frame()
	if w.FileEditor().TextView().Text.String() != beforeText {
		t.Fatal("held Enter after closing symbol picker typed into the file")
	}

	// JetBrains cmd-alt-O opens workspace symbol picker; control chars & notes sanitized.
	w.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
		return WorkspaceSymbols{
			Symbols: []WorkspaceSymbol{
				{Name: "Evil\x1b[31m\nName", Kind: "func", Path: "dir/\x07bad\npath.go", Line: 1},
			},
			Total:     10,
			Truncated: true,
			Short:     "cut at 50000\nfiles",
		}, nil
	})
	press(t, w, s.h, "cmd-alt-O")
	s.until("jb ws symbols", func() bool {
		s.frame()
		rs, _ := w.SymbolWorkspaceRows()
		return len(rs) == 1
	})
	for _, painted := range s.c.texts {
		if strings.ContainsAny(painted, "\x1b\x07\n\r") {
			t.Fatalf("unsanitized control char painted: %q", painted)
		}
	}
	note := w.symbolNote()
	if !strings.Contains(note, "cut at 50000") || !strings.Contains(note, "showing 1 of 10") {
		t.Fatalf("expected honest Short + Truncated note, got %q", note)
	}

	// Error and Changed notes.
	w.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
		return WorkspaceSymbols{}, errors.New("boom\nnewline")
	})
	s.typ("x")
	s.until("error landed", func() bool {
		s.frame()
		return strings.Contains(w.symbolNote(), "boom")
	})
	if strings.Contains(w.symbolNote(), "\n") {
		t.Fatalf("unsanitized newline in error note: %q", w.symbolNote())
	}

	// Verify PageUp/PageDown don't panic or go out of bounds.
	w.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
		return WorkspaceSymbols{
			Symbols: []WorkspaceSymbol{
				{Name: "One", Kind: "func", Path: "a.go", Line: 3},
				{Name: "Two", Kind: "func", Path: "a.go", Line: 4},
				{Name: "Three", Kind: "func", Path: "a.go", Line: 5},
			},
			Total: 3,
		}, nil
	})
	s.typ("y")
	s.until("3 rows", func() bool {
		s.frame()
		rs, _ := w.SymbolWorkspaceRows()
		return len(rs) == 3
	})
	s.press(port.KeyPageDown, 0)
	s.frame()
	_, sel := w.SymbolWorkspaceRows()
	if sel != 2 {
		t.Fatalf("PageDown sel = %d, want 2", sel)
	}
	s.press(port.KeyPageUp, 0)
	s.frame()
	_, sel = w.SymbolWorkspaceRows()
	if sel != 0 {
		t.Fatalf("PageUp sel = %d, want 0", sel)
	}
	_ = slices.Clone([]int{sel})
}

// Sibling tests for BIG 1-4 and SMALL 1-3 classes.
func TestSymbolReviewSiblingCases(t *testing.T) {
	// 1. Workspace.Busy() reports true while workspace symbol query is in flight.
	files := map[string]string{
		"a.go": "package a\nfunc Alpha() {}\n",
		"b.go": "package b\nfunc Beta() {}\n",
	}
	w, s := newFind(t, files)
	release := make(chan struct{})
	w.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
		select {
		case <-release:
			return WorkspaceSymbols{
				Symbols: []WorkspaceSymbol{{Name: "Alpha", Kind: "func", Path: "a.go", Line: 2}},
				Total:   1,
			}, nil
		case <-ctx.Done():
			return WorkspaceSymbols{}, ctx.Err()
		}
	})
	w.Run(s.h, CmdSymbolWorkspace)
	s.frame()
	if !w.Busy() {
		t.Fatal("expected Workspace.Busy() == true while workspace symbol query is in flight")
	}
	close(release)
	s.until("query done", func() bool {
		s.frame()
		return !w.Busy()
	})
	s.press(port.KeyEscape, 0)
	s.frame()

	// 2. Jumping from a results multibuffer tab into w.cur records results in nav.back.
	if err := w.OpenMultibuffer(s.h, []string{"a.go:1-2"}); err != nil {
		t.Fatal(err)
	}
	s.until("results focused", func() bool {
		s.frame()
		return w.Focus() == "results"
	})
	w.Run(s.h, CmdSymbolWorkspace)
	s.until("ws symbols loaded", func() bool {
		s.frame()
		rs, _ := w.SymbolWorkspaceRows()
		return len(rs) == 1
	})
	s.press(port.KeyEnter, 0)
	s.settle()
	if w.Focus() != "file" {
		t.Fatalf("expected focus on file, got %q", w.Focus())
	}
	w.Run(s.h, CmdNavBack)
	s.frame()
	if w.Focus() != "results" {
		t.Fatalf("after CmdNavBack from file: focus = %q, want \"results\"", w.Focus())
	}

	// 3. Narrow window with bottom split: laySymbol uses bodyOf(in.at) and shows multiple rows.
	w2, _, s2 := newOutline(t, outlineGo)
	w2.SetSymbols(func(ctx context.Context, query string, limit int) (WorkspaceSymbols, error) {
		return WorkspaceSymbols{
			Symbols: []WorkspaceSymbol{
				{Name: "One", Kind: "func", Path: "a.go", Line: 5},
				{Name: "Two", Kind: "func", Path: "a.go", Line: 10},
				{Name: "Three", Kind: "func", Path: "a.go", Line: 13},
				{Name: "Four", Kind: "func", Path: "a.go", Line: 17},
			},
			Total: 4,
		}, nil
	})
	s2.size = port.Point{X: 500, Y: 600}
	s2.frame()
	w2.Run(s2.h, CmdSymbolWorkspace)
	s2.until("4 rows laid out", func() bool {
		s2.frame()
		return w2.lay.symRows == 4
	})
}

func TestSymbolFileGrowsPastLimitOnEnterClickAndNav(t *testing.T) {
	growPastLimit := func(w *Workspace) {
		ed := w.cur.ed
		big := "// " + strings.Repeat("x", godecl.MaxBytes+64) + "\n"
		n := ed.Len()
		ed.ReplaceText(n, n, big)
	}

	t.Run("enter", func(t *testing.T) {
		w, _, s := newOutline(t, outlineGo)
		if !w.Run(s.h, CmdSymbolFile) {
			t.Fatalf("CmdSymbolFile failed: %q", w.Message())
		}
		s.frame()
		growPastLimit(w)
		s.press(port.KeyEnter, 0)
		s.frame()
		if w.inp != nil {
			t.Fatalf("expected inputSymbolFile to close on Enter when past limit")
		}
	})

	t.Run("click", func(t *testing.T) {
		w, _, s := newOutline(t, outlineGo)
		if !w.Run(s.h, CmdSymbolFile) {
			t.Fatalf("CmdSymbolFile failed: %q", w.Message())
		}
		s.frame()
		row0 := port.Point{X: w.lay.sym.Min.X + 10, Y: w.lay.sym.Min.Y + w.th.Space.NoticeRow/2}
		growPastLimit(w)
		s.click(row0, 1)
		s.frame()
		if w.inp != nil {
			t.Fatalf("expected inputSymbolFile to close on click when past limit")
		}
	})

	t.Run("page_down", func(t *testing.T) {
		w, _, s := newOutline(t, outlineGo)
		if !w.Run(s.h, CmdSymbolFile) {
			t.Fatalf("CmdSymbolFile failed: %q", w.Message())
		}
		s.frame()
		growPastLimit(w)
		s.press(port.KeyPageDown, 0)
		s.frame()
		if w.inp != nil {
			t.Fatalf("expected inputSymbolFile to close on PageDown when past limit")
		}
	})
}

func TestRelayoutPreservesSymbolClickAndReplaceLineClick(t *testing.T) {
	t.Run("symbol_click_after_relayout", func(t *testing.T) {
		w, _, s := newOutline(t, outlineGo)
		if !w.Run(s.h, CmdSymbolFile) {
			t.Fatalf("CmdSymbolFile failed: %q", w.Message())
		}
		s.frame()
		w.relayout()
		// Click row 1 (type Box) using the preserved w.lay.sym before another frame.
		row1 := port.Point{X: w.lay.sym.Min.X + 10, Y: w.lay.sym.Min.Y + w.th.Space.NoticeRow*1.5}
		s.click(row1, 1)
		s.frame()
		if w.inp != nil {
			t.Fatalf("expected symbol picker to jump and close after relayout+click")
		}
	})

	t.Run("replace_other_line_click_after_relayout", func(t *testing.T) {
		w, _, s := newOutline(t, outlineGo)
		if !w.Run(s.h, CmdReplace) {
			t.Fatalf("CmdReplace failed: %q", w.Message())
		}
		s.frame()
		wasOnRepl := w.inp.onRepl
		otherMid := port.Point{
			X: (w.lay.inputOther.Min.X + w.lay.inputOther.Max.X) / 2,
			Y: (w.lay.inputOther.Min.Y + w.lay.inputOther.Max.Y) / 2,
		}
		w.relayout()
		s.click(otherMid, 1)
		s.frame()
		if w.inp == nil || w.inp.onRepl == wasOnRepl {
			t.Fatalf("expected click on inputOther after relayout to swap lines: onRepl=%v (was %v)", w.inp != nil && w.inp.onRepl, wasOnRepl)
		}
	})
}

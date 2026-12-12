package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The Keys tab (job C of "everything is a tab"): one test or more per
// promise of the brief, and its attacks.

// helpIn is the middle of the "?" the last frame painted in header r.
func helpIn(t *testing.T, w *Workspace, r port.Rect) port.Point {
	t.Helper()
	for _, h := range w.lay.helps {
		if in(r, h.Min) {
			return port.Point{X: (h.Min.X + h.Max.X) / 2, Y: (h.Min.Y + h.Max.Y) / 2}
		}
	}
	t.Fatalf("no \"?\" painted in %v: %v", r, w.lay.helps)
	return port.Point{}
}

// keysCount is how many Keys tabs there are.
func keysCount(w *Workspace) (n int) {
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			if v.kind == kindKeys {
				n++
			}
		}
	}
	return n
}

// rowsSay is the Keys tab's rows for filter, one "KEYS  what" a line.
func rowsSay(w *Workspace, filter string) string {
	var out []string
	for _, r := range w.keyRows(filter) {
		out = append(out, r.keys+"  "+r.what)
	}
	return strings.Join(out, "\n")
}

// 1, 3: the "?" (a hand) and cmd-shift-/ open one Keys tab in the focused
// side, listing KeyList's rows; again focuses it; cmd-shift-] / [ switch
// to it and away; cmd-W closes it; it opens again.
func TestKeysTabOpensFromCapAndKey(t *testing.T) {
	w, s, _ := newSearch(t)
	s.frame()
	q := helpIn(t, w, w.fileTitleRect())
	s.hover(q)
	s.wantShape(`the file header's "?"`, hand)
	s.click(q, 1)
	s.frame()
	if w.Focus() != "keys" || w.CaretIn() != "keys" || w.whereIs(w.keysTab()) != paneLeft {
		t.Fatalf("after \"?\": focus %q caret %q side %v", w.Focus(), w.CaretIn(), w.whereIs(w.keysTab()))
	}
	if !s.shows("cmd-alt-R") || !s.shows("Focus review pane") || !s.shows(keysTitle) {
		t.Fatalf("the list painted: %q", s.c.texts)
	}
	// one source: every KeyList line is a row (standalone: the host keeps none)
	if rows, list := w.keyRows(""), w.KeyList(); len(rows) != len(list) {
		t.Fatalf("%d rows for %d KeyList lines", len(rows), len(list))
	}
	s.key("cmd-shift-/")
	s.key("cmd-shift-[") // away, to a.go
	if w.Focus() != "file" || w.cur.path != "a.go" {
		t.Fatalf("cmd-shift-[: %q %s", w.Focus(), w.cur.path)
	}
	s.key("cmd-shift-]")
	if w.Focus() != "keys" {
		t.Fatalf("cmd-shift-]: %q", w.Focus())
	}
	s.key("cmd-alt-R") // the review's side, then the key again: the one tab, focused
	s.key("cmd-shift-/")
	if keysCount(w) != 1 || w.Focus() != "keys" || w.whereIs(w.keysTab()) != paneLeft {
		t.Fatalf("again from the review: %d tabs, focus %q", keysCount(w), w.Focus())
	}
	s.key("cmd-W")
	s.frame()
	if keysCount(w) != 0 || w.Focus() != "file" || w.cur.path != "a.go" {
		t.Fatalf("cmd-W: %d tabs, focus %q", keysCount(w), w.Focus())
	}
	s.key("cmd-shift-/")
	if keysCount(w) != 1 || w.Focus() != "keys" {
		t.Fatalf("reopened: %d, %q", keysCount(w), w.Focus())
	}
	// the strip's ×
	s.frame()
	sl := &w.lay.strips[paneLeft]
	for _, p := range sl.tabStrip.Tabs {
		if sl.tabsOf[p.Of].kind == kindKeys {
			s.click(port.Point{X: sl.tabs.Min.X + p.Close.X + p.Close.W/2, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}, 1)
		}
	}
	if keysCount(w) != 0 {
		t.Fatal("the × left the Keys tab")
	}
}

// 3: from the review's side the Keys tab opens there; esc twice goes back
// to the review, the tab staying.
func TestKeysTabInTheReviewSide(t *testing.T) {
	w, s, _ := newSearch(t)
	s.key("cmd-alt-R")
	s.frame()
	s.click(helpIn(t, w, w.reviewTitleRect()), 1)
	s.frame()
	if w.Focus() != "keys" || w.whereIs(w.keysTab()) != paneRight || !s.shows("Focus review pane") {
		t.Fatalf("focus %q side %v", w.Focus(), w.whereIs(w.keysTab()))
	}
	s.typ("fold")
	s.press(port.KeyEscape, 0)
	if k := w.keysFocused(); k == nil || k.filter != "" {
		t.Fatal("the first esc clears the filter, the keys stay")
	}
	s.press(port.KeyEscape, 0)
	if w.Focus() != "review" || keysCount(w) != 1 {
		t.Fatalf("the second esc: focus %q, %d tabs", w.Focus(), keysCount(w))
	}
	s.frame()
	if w.codeList() == nil {
		t.Fatal("the review is shown again: its list is the code view's")
	}
}

// 2: typing filters, case aside, by words or keys; backspace edits; an
// empty result says so; typed fast before a frame, non-ASCII, an input
// method's composition and a paste are the filter's.
func TestKeysTabFilter(t *testing.T) {
	w, s, _ := newSearch(t)
	text := w.Text()
	s.key("cmd-shift-/")
	k := w.keysFocused()
	for _, c := range "FOLD" { // fast: no frame between
		s.typ(string(c))
	}
	rows := w.keyRows(k.filter)
	if k.filter != "FOLD" || len(rows) == 0 {
		t.Fatalf("filter %q: %d rows", k.filter, len(rows))
	}
	for _, r := range rows {
		if !strings.Contains(strings.ToLower(r.keys+r.what), "fold") {
			t.Errorf("row %q does not hold fold", r)
		}
	}
	s.frame()
	if !s.shows("FOLD") || !s.shows("cmd-alt-[") {
		t.Fatalf("painted: %q", s.c.texts)
	}
	s.press(port.KeyBackspace, 0)
	s.typ("d")
	if k.filter != "FOLd" {
		t.Fatalf("backspace: %q", k.filter)
	}
	s.press(port.KeyBackspace, port.ModCmd)
	s.typ("cmd-alt-r")
	if got := rowsSay(w, k.filter); !strings.Contains(got, "cmd-alt-R  Focus review pane") {
		t.Fatalf("by key: %q", got)
	}
	s.press(port.KeyEscape, 0)
	s.typ("größe ✓")
	s.frame()
	if !s.shows("no command matches 'größe ✓'") {
		t.Fatalf("no match: %q", s.c.texts)
	}
	// a composition: marked, then committed
	s.press(port.KeyEscape, 0)
	s.frame() // the platform is told the emptied filter before its next key (view/imegate.go)
	ti := w.TextInput()
	ti.ReplaceText(0, 0, "f")
	ti.SetMarkedRange(0, 1)
	ti.ReplaceText(0, 1, "fo")
	ti.SetMarkedRange(0, 2)
	if a, b, ok := ti.MarkedRange(); !ok || a != 0 || b != 2 || k.filter != "fo" {
		t.Fatalf("composing: %q %d %d %v", k.filter, a, b, ok)
	}
	s.press(port.KeyEscape, 0) // ends the composition only
	if _, _, ok := ti.MarkedRange(); ok || k.filter != "fo" || w.Focus() != "keys" {
		t.Fatalf("esc in a composition: %q, %q", k.filter, w.Focus())
	}
	// a paste: cmd-V asks, the answer is the filter's, a line break a space
	s.key("cmd-V")
	if s.h.paste != 1 {
		t.Fatalf("cmd-V asked %d pastes", s.h.paste)
	}
	w.Event(s.h, port.PasteEvent{Text: "ld\nthe"})
	if k.filter != "fold the" {
		t.Fatalf("paste: %q", k.filter)
	}
	if w.Text() != text {
		t.Fatal("the file took typed text")
	}
	// a long filter: kept to keysCap, its end shown
	s.frame() // a paste no one asked for after the frame: the host's own
	w.Event(s.h, port.PasteEvent{Text: strings.Repeat("x", 500)})
	s.frame()
	if k.Len() != keysCap || !strings.Contains(w.Message(), "Filter truncated") {
		t.Fatalf("long paste: %d runes, %q", k.Len(), w.Message())
	}
	if !slices.ContainsFunc(s.c.texts, func(t string) bool { return strings.HasPrefix(t, "…x") }) {
		t.Fatalf("the filter's end is shown: %q", s.c.texts)
	}
}

// 3: read-only: letters are the filter's, never the file's; cmd-K, cmd-F
// and cmd-S say there is no code here and change nothing.
func TestKeysTabReadOnly(t *testing.T) {
	w, s, _ := newSearch(t)
	s.typ("Z") // unsaved text in a.go
	text := w.Text()
	s.key("cmd-shift-/")
	s.frame()
	for _, k := range []string{"cmd-K", "cmd-shift-K", "cmd-F", "cmd-S", "cmd-alt-F", "cmd-E"} {
		s.key(k)
		if !strings.Contains(w.Message(), "Keys tab") || w.Composing() || w.inp != nil || w.Focus() != "keys" {
			t.Fatalf("%s: %q, composing %v, focus %q", k, w.Message(), w.Composing(), w.Focus())
		}
	}
	s.typ("abc")
	s.settle()
	if w.Text() != text || !w.Document().Modified() {
		t.Fatalf("the file changed or was saved: %q", w.Text())
	}
	if strings.Join(w.Hints(), ", ") == "" || !slices.Contains(w.Hints(), "type filter") {
		t.Fatalf("hints: %q", w.Hints())
	}
}

// 4, 5: in a host, no key it keeps is a row of the window's: they are one
// row, the host's; a capture shows the standalone keys at once, and its end
// the host's again. Each keymap lists cmd-alt-R as the review, its own fold
// keys and its keys-list key.
func TestKeysTabHostKeysAndLive(t *testing.T) {
	reserved := []string{"cmd-K", "cmd-1", "cmd-9", "cmd-alt-1", "cmd-alt-9"}
	var keys []port.Stroke
	for _, k := range reserved {
		s, _ := ParseKey(k)
		keys = append(keys, s)
	}
	for _, c := range []struct {
		p          Preset
		fold, list string
	}{{PresetVSCode, "cmd-alt-[  Fold", "cmd-shift-/  Show keybindings"}, {PresetJetBrains, "cmd-minus  Fold", "cmd-alt-shift-/  Show keybindings"}} {
		km, err := HostKeymap(c.p, nil, keys)
		if err != nil {
			t.Fatal(err)
		}
		w := keymapWorkspace(t, &km, reserved...)
		s := newSurface(t, w)
		s.c.keep = true
		w.Run(s.h, CmdKeysList)
		s.frame()
		if w.Focus() != "keys" {
			t.Fatalf("%v: focus %q", c.p, w.Focus())
		}
		rows := w.keyRows("")
		for _, r := range rows[:len(rows)-1] {
			for _, one := range strings.Split(r.keys, " | ") {
				for _, k := range reserved {
					if strings.Fields(one)[0] == k {
						t.Errorf("%v: %q listed as the window's", c.p, r)
					}
				}
			}
		}
		if last := rows[len(rows)-1]; last.keys != strings.Join(reserved, " | ") || !strings.HasPrefix(last.what, "reserved by host") {
			t.Errorf("%v: the host's row: %q", c.p, last)
		}
		got := rowsSay(w, "")
		for _, want := range []string{"cmd-alt-R  Focus review pane", c.fold, c.list} {
			if !strings.Contains(got, want) {
				t.Errorf("%v: no %q in\n%s", c.p, want, got)
			}
		}
		if !s.shows("ctrl-alt-C | alt-F8") || s.shows("cmd-K") {
			t.Errorf("%v: painted %q", c.p, s.c.texts)
		}
		w.SetCapture(true)
		s.frame()
		if !slices.ContainsFunc(s.c.texts, func(t string) bool { return strings.HasPrefix(t, "cmd-K") }) || !strings.Contains(rowsSay(w, ""), "cmd-K | ctrl-alt-C  Comment on selection") { // keys-fix: cmd-K first of two
			t.Errorf("%v: capture: the standalone keys not shown", c.p)
		}
		w.SetCapture(false)
		s.frame()
		if s.shows("cmd-K") {
			t.Errorf("%v: capture ended: cmd-K still the window's", c.p)
		}
	}
	w := keymapWorkspace(t, nil)
	if got := rowsSay(w, ""); !strings.Contains(got, "cmd-alt-[  Fold") || !strings.Contains(got, "cmd-alt-R  Focus review pane") || !strings.Contains(got, "cmd-shift-/  Show keybindings") {
		t.Errorf("standalone:\n%s", got)
	}
}

// Neighbours: the close prompt keeps every key, the Keys key too; an open
// comment box is kept as a draft as for any command; closing files behind
// the Keys tab keeps one file and the tab shown; a show of the file the
// side holds behind it shows that file.
func TestKeysTabNeighbours(t *testing.T) {
	w, s, _ := newSearch(t)
	s.open("b.go")
	s.typ("unsaved ")
	s.key("cmd-W")
	if w.modal == nil {
		t.Fatalf("no prompt: %q", w.Message())
	}
	s.key("cmd-shift-/")
	s.frame()
	if keysCount(w) != 0 || w.modal == nil {
		t.Fatal("the Keys key acted under the close prompt")
	}
	s.press(port.KeyEscape, 0)
	if w.modal != nil {
		t.Fatal("esc kept the prompt")
	}
	s.frame()
	s.key("cmd-K")
	if !w.Composing() {
		t.Fatalf("no comment box: %q", w.Message())
	}
	s.typ("a note")
	s.key("cmd-shift-/")
	if w.Composing() || w.Focus() != "keys" || w.Summary().Drafts != 1 {
		t.Fatalf("comment box then the key: composing %v focus %q drafts %d", w.Composing(), w.Focus(), w.Summary().Drafts)
	}
	// closing files behind it: unsaved last file still prompts, Cancel keeps it behind the Keys tab
	if err := w.CloseFile(s.h, "a.go"); err != nil {
		t.Fatal(err)
	}
	if err := w.CloseFile(s.h, "b.go"); err == nil || w.modal == nil || w.cur.path != "b.go" || w.Focus() != "keys" {
		t.Fatalf("the last file: %v, modal=%v, %s, %q", err, w.modal != nil, w.cur.path, w.Focus())
	}
	s.press(port.KeyEscape, 0)
	if w.modal != nil || w.cur.path != "b.go" || w.Focus() != "keys" {
		t.Fatalf("esc on close prompt: modal=%v path=%s focus=%q", w.modal != nil, w.cur.path, w.Focus())
	}
	s.frame()
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.Focus() != "file" || w.keysShown(paneLeft) != nil || keysCount(w) != 1 {
		t.Fatalf("an open of the file behind it: focus %q", w.Focus())
	}
}

// Narrow (one side at a time) and the largest size: the tab paints, its
// header's "?" stays, and scrolling stays within the rows.
func TestKeysTabNarrowLarge(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 260, Y: 500}
	for range 8 {
		s.key("cmd-=")
	}
	s.frame()
	s.click(helpIn(t, w, w.fileTitleRect()), 1)
	s.frame()
	if w.Focus() != "keys" || !s.shows(keysTitle) {
		t.Fatalf("narrow: %q", w.Focus())
	}
	k := w.keysFocused()
	for range 500 {
		s.press(port.KeyPageDown, 0)
	}
	s.frame()
	rows, fit := w.keysClamp(k, w.rectOf(paneLeft))
	last := rows[len(rows)-1].what // its start, as much as fits
	cut := func(t string) bool { t = strings.TrimSuffix(t, "…"); return len(t) > 3 && strings.HasPrefix(last, t) }
	if first := int(k.scroll / w.th.Space.NoticeRow); first+fit != len(rows) || !slices.ContainsFunc(s.c.texts, cut) {
		t.Fatalf("scrolled to the end: first %d fit %d of %d", first, fit, len(rows))
	}
	w.Event(s.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 300}, Delta: port.Point{Y: -1e6}})
	s.frame()
	if k.scroll != 0 {
		t.Fatalf("scrolled back: %v", k.scroll)
	}
}

// The keys moved by the person while an open reads (a tab switch,
// cmd-alt-\, the Keys tab): the open lands as a tab, the keys stay where
// they were put, cmd-alt-O shows it. Quick open (the crumbs' rows take the
// same openFile), a host's open (dt open), a definition's jump.
func TestKeysMovedWhileAnOpenReads(t *testing.T) {
	for _, how := range []string{"quick open", "host open", "definition"} {
		for _, move := range []string{"cmd-alt-\\", "cmd-shift-/", "cmd-shift-]"} {
			t.Run(how+"/"+move, func(t *testing.T) {
				var w *Workspace
				var s *surface
				var finish func()
				switch how {
				case "quick open":
					var gate chan struct{}
					w, _, s, gate = quickOpenGated(t, "b.go")
					finish = func() { close(gate); s.landed() }
				case "host open":
					var g *gateStore
					w, g, s = gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n"})
					s.settle()
					gate := g.gate(w.cfg.Root + "/b.go")
					if err := w.Open(s.h, w.cfg.Root+"/b.go", nil); err != nil {
						t.Fatal(err)
					}
					g.waitEntered(t, w.cfg.Root+"/b.go")
					finish = func() { close(gate) }
				case "definition":
					r := newDefRig(t)
					w, s = r.w, r.surface
					finish = defPhases[1].start(r)
				}
				want := map[string]string{"cmd-alt-\\": "review", "cmd-shift-/": "keys", "cmd-shift-]": "file"}[move]
				s.key(move)
				if w.Focus() != want {
					t.Fatalf("%s: focus %q", move, w.Focus())
				}
				finish()
				s.settle()
				if w.Focus() != want || w.cur.path == "b.go" && want == "file" {
					t.Fatalf("the landing took the keys: focus %q, shown %s, said %q", w.Focus(), w.cur.path, w.Message())
				}
				if how == "definition" { // R72: a jump the person moved on from is not shown at all
					if !strings.Contains(w.Message(), "discarded: cursor moved") {
						t.Fatalf("the definition: %q", w.Message())
					}
					return
				}
				if b := w.tabs["b.go"]; b == nil || w.fileTab(b) == nil || w.inBg == nil || w.inBg.name != "b.go" {
					t.Fatalf("b.go is not a tab ready for cmd-alt-O: %q", w.Message())
				}
			})
		}
	}
}

package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
)

// Quick open (finding-things job 2): one test or more per promise.

func newQuick(t *testing.T, files map[string]string, extra ...string) (*Workspace, *surface) {
	t.Helper()
	w, s := newFind(t, files)
	var ps []string
	for p := range files {
		ps = append(ps, p)
	}
	ps = append(ps, extra...)
	slices.Sort(ps)
	w.SetPaths(func(context.Context, bool) ([]string, error) { return ps, nil })
	return w, s
}

// quickOpen is cmd-P and the list landed.
func (s *surface) quickOpen() {
	s.chord('p', 0)
	s.settle()
}

func rows(w *Workspace) []string { r, _ := w.QuickRows(); return r }

func selRow(w *Workspace) string {
	r, i := w.QuickRows()
	if i < 0 || i >= len(r) {
		return ""
	}
	return r[i]
}

var quickFiles = map[string]string{
	"a.go":              "package a\n",
	"cmd/dt/main.go":    "package main\n",
	"domain/x.go":       "package domain\n",
	"m/a/i/n/deep.go":   "package n\n",
	"lib/Mixed Case.md": "words\n",
	"docs/naïve.txt":    "words\n",
}

// 1: cmd-P opens the box (the keys in it) with the list under it, seeded
// with the last text, selected; the presets' keys; a host that keeps cmd-P.
func TestQuickOpenOpensSeeded(t *testing.T) {
	w, s := newQuick(t, quickFiles)
	s.quickOpen()
	if w.Focus() != "open" || w.CaretIn() != "open" || len(rows(w)) != len(quickFiles) || w.lay.quick.Dy() <= 0 {
		t.Fatalf("focus %q caret %q rows %v list %v", w.Focus(), w.CaretIn(), rows(w), w.lay.quick)
	}
	s.typ("main")
	s.press(port.KeyEscape, 0)
	s.quickOpen()
	if w.inp.ed.Text() != "main" || w.inp.ed.Selections().Main().From() != 0 || w.inp.ed.Selections().Main().To() != 4 {
		t.Fatalf("seeded %q sel %v", w.inp.ed.Text(), w.inp.ed.Selections().Main())
	}
	s.typ("dom")
	if w.inp.ed.Text() != "dom" {
		t.Fatalf("typing did not replace the selected text: %q", w.inp.ed.Text())
	}
	w.inp.ed.SelectRange(s.h, 1, 1)
	s.chord('p', 0) // again: its text selected
	if r := w.inp.ed.Selections().Main(); r.From() != 0 || r.To() != 3 {
		t.Fatalf("cmd-P again: %v", r)
	}
	p, _ := ParseKey("cmd-P")
	o, _ := ParseKey("cmd-shift-O")
	for _, pr := range []Preset{PresetVSCode, PresetJetBrains} {
		k := PresetKeymap(pr)
		want := p
		if pr == PresetJetBrains {
			want = o
			if k.Command(p) != "" {
				t.Errorf("jetbrains cmd-P runs %q", k.Command(p))
			}
		}
		if k.Command(want) != CmdQuickOpen {
			t.Errorf("%v: %s runs %q", pr, KeyString(want), k.Command(want))
		}
	}
	k, err := HostKeymap(PresetVSCode, nil, []port.Stroke{p})
	if err != nil || k.Command(p) != "" || !strings.Contains(strings.Join(k.Unbound(), " "), CmdQuickOpen) {
		t.Fatalf("a host keeping cmd-P: err %v runs %q unbound %v", err, k.Command(p), k.Unbound())
	}
}

// 2: subsequence on the path; case-insensitive unless an upper-case
// letter; non-ASCII and spaces; nothing matching says so.
func TestQuickOpenFilter(t *testing.T) {
	w, s := newQuick(t, quickFiles)
	s.quickOpen()
	for _, c := range []struct {
		q    string
		want []string
	}{
		{"cdmgo", []string{"cmd/dt/main.go"}},
		{"mixed c", []string{"lib/Mixed Case.md"}},
		{"Mixed C", []string{"lib/Mixed Case.md"}},
		{"MIXED", nil},
		{"naï", []string{"docs/naïve.txt"}},
		{"NAÏ", nil},
		{"zzz", nil},
	} {
		w.inp.ed.SelectRange(s.h, 0, len(w.inp.ed.Text()))
		s.typ(c.q)
		if got := rows(w); !slices.Equal(got, c.want) {
			t.Errorf("%q: %v, want %v", c.q, got, c.want)
		}
	}
	s.frame()
	if !strings.Contains(strings.Join(s.c.texts, "|"), "no file matches") {
		t.Fatalf("nothing matching said nothing: %q", s.c.texts)
	}
	// a rune is matched whole: "ï" (c3 af) is not "Ã" + "¯" across two runes
	if ok, _, _ := subseq("Ãx¯", "ï"); ok {
		t.Fatal("matched across runes")
	}
}

// 3: open tabs, then recent (most recent first), then the rest; in each a
// match in the base name, then fewer runs, then shorter, then by name; a
// file open and recent once; a closed tab is recent.
func TestQuickOpenRanking(t *testing.T) {
	w, s := newQuick(t, quickFiles)
	s.quickOpen()
	if got := rows(w)[0]; got != "a.go" {
		t.Fatalf("the open tab is not first: %v", rows(w))
	}
	s.typ("main")
	if got := rows(w); !slices.Equal(got, []string{"cmd/dt/main.go", "domain/x.go", "m/a/i/n/deep.go"}) {
		t.Fatalf("main: %v", got)
	}
	s.press(port.KeyEscape, 0)
	s.open("domain/x.go")
	s.open("docs/naïve.txt")
	w.closeTab(s.h, "domain/x.go")
	s.open("lib/Mixed Case.md")
	s.settle()
	s.quickOpen()
	w.inp.ed.SelectRange(s.h, 0, 4)
	s.typ("")
	s.press(port.KeyBackspace, 0)
	want := []string{"a.go", "docs/naïve.txt", "lib/Mixed Case.md", "domain/x.go", "cmd/dt/main.go", "m/a/i/n/deep.go"}
	got := rows(w)
	if !slices.Equal(got, want) {
		t.Fatalf("empty: %v, want %v", got, want)
	}
	for i := 0; i < 3; i++ { // the same input, the same order
		w.files.gen++
		if again := rows(w); !slices.Equal(again, got) {
			t.Fatalf("again %v", again)
		}
	}
	s.typ("main")
	if got := rows(w); got[0] != "domain/x.go" { // recent beats a better match in the rest
		t.Fatalf("main: %v", got)
	}
}

// 4: up/down (ctrl-N/P) move and stop at the ends; enter opens as a tab
// with the keys and closes the box; back retraces; esc changes nothing; a
// held enter opens one file and types nothing; a click on a row opens it.
func TestQuickOpenKeys(t *testing.T) {
	w, s := newQuick(t, quickFiles)
	s.quickOpen()
	s.press(port.KeyUp, 0)
	if selRow(w) != "a.go" {
		t.Fatalf("up past the top: %q", selRow(w))
	}
	for i := 0; i < 10; i++ {
		s.press(port.KeyDown, 0)
	}
	if r := rows(w); selRow(w) != r[len(r)-1] {
		t.Fatalf("down past the bottom: %q", selRow(w))
	}
	s.w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: 'P', Mods: port.ModCtrl})
	if r := rows(w); selRow(w) != r[len(r)-2] {
		t.Fatalf("ctrl-P: %q", selRow(w))
	}
	s.w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: 'N', Mods: port.ModCtrl})
	s.press(port.KeyEscape, 0)
	if w.inp != nil || w.cur.path != "a.go" || w.Focus() != "file" || len(w.strip()) != 1 {
		t.Fatalf("esc: open %v shown %s focus %q", w.inp != nil, w.cur.path, w.Focus())
	}
	s.quickOpen()
	s.typ("dtmain")
	s.press(port.KeyEnter, 0)
	s.w.Event(s.h, port.KeyEvent{Key: port.KeyEnter, Repeat: true})
	s.settle()
	s.w.Event(s.h, port.KeyEvent{Key: port.KeyEnter, Repeat: true})
	if w.inp != nil || w.cur.path != "cmd/dt/main.go" || w.Focus() != "file" || w.Text() != "package main\n" {
		t.Fatalf("enter: open %v shown %s focus %q text %q", w.inp != nil, w.cur.path, w.Focus(), w.Text())
	}
	if n := tabNames(w.strip()); len(n) != 2 {
		t.Fatalf("tabs %v", n)
	}
	s.chord('p', 0)
	s.settle()
	s.press(port.KeyBackspace, 0) // empty: a.go (an open tab) first
	s.press(port.KeyEnter, 0)
	s.settle()
	if w.cur.path != "a.go" || len(w.strip()) != 2 {
		t.Fatalf("an open tab: shown %s, %d tabs", w.cur.path, len(w.strip()))
	}
	s.w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: '-', Mods: port.ModCtrl}) // back
	s.settle()
	if w.cur.path != "cmd/dt/main.go" {
		t.Fatalf("back: %s", w.cur.path)
	}
	// a click on a row
	s.quickOpen()
	s.typ("deep")
	s.frame()
	r := w.lay.quick
	s.click(port.Point{X: r.Min.X + 20, Y: r.Min.Y + w.th.Space.NoticeRow/2}, 1)
	s.settle()
	if w.inp != nil || w.cur.path != "m/a/i/n/deep.go" {
		t.Fatalf("click: open %v shown %s", w.inp != nil, w.cur.path)
	}
	// enter with nothing listed: nothing opens, the box stays
	s.quickOpen()
	s.typ("zzz")
	s.press(port.KeyEnter, 0)
	if w.inp == nil || w.cur.path != "m/a/i/n/deep.go" {
		t.Fatal("enter on an empty list")
	}
}

// 5: at most 200 rows, "N more"; no index, a failed one, one being made:
// a painted line; a refresh while open keeps the selected path.
func TestQuickOpenCutAndNoIndex(t *testing.T) {
	var extra []string
	for i := range 300 {
		extra = append(extra, fmt.Sprintf("gen/f%03d.go", i))
	}
	w, s := newQuick(t, map[string]string{"a.go": "x\n"}, extra...)
	s.quickOpen()
	s.typ("gen")
	s.frame()
	if len(rows(w)) != 200 || !strings.Contains(strings.Join(s.c.texts, "|"), "100 more") {
		t.Fatalf("%d rows, painted %q", len(rows(w)), s.c.texts)
	}
	s.press(port.KeyDown, 0)
	s.press(port.KeyDown, 0)
	if selRow(w) != "gen/f002.go" {
		t.Fatalf("selected %q", selRow(w))
	}
	// a refresh: the selected path stays selected though its row moves
	w.SetPaths(func(context.Context, bool) ([]string, error) { return append([]string{"gen/a.go"}, extra...), nil })
	w.askFiles()
	s.settle()
	if selRow(w) != "gen/f002.go" || rows(w)[0] != "gen/a.go" {
		t.Fatalf("after a refresh %q, rows %v", selRow(w), rows(w)[:3])
	}
	// removed by a refresh: the best row
	w.SetPaths(func(context.Context, bool) ([]string, error) { return extra[3:], nil })
	w.askFiles()
	s.settle()
	if selRow(w) != "gen/f003.go" {
		t.Fatalf("after its removal %q", selRow(w))
	}
	s.press(port.KeyEscape, 0)

	for _, c := range []struct {
		fn   PathsFunc
		want string
	}{
		{nil, "No file index"},
		{func(context.Context, bool) ([]string, error) { return nil, errors.New("disk on fire") }, "no file index: disk on fire"},
	} {
		w2, s2 := newFind(t, map[string]string{"a.go": "x\n"})
		w2.SetPaths(c.fn)
		s2.quickOpen()
		if got := strings.Join(s2.c.texts, "|"); !strings.Contains(got, c.want) || !slices.Equal(rows(w2), []string{"a.go"}) {
			t.Errorf("painted %q rows %v, want %q", got, rows(w2), c.want)
		}
	}
	w3, s3 := newFind(t, map[string]string{"a.go": "x\n"})
	release := make(chan struct{})
	w3.SetPaths(func(context.Context, bool) ([]string, error) { <-release; return []string{"a.go", "b.go"}, nil })
	s3.chord('p', 0)
	s3.frame()
	if got := strings.Join(s3.c.texts, "|"); !strings.Contains(got, "Indexing workspace files") {
		t.Errorf("being made: %q", got)
	}
	close(release)
	s3.settle()
	if !slices.Equal(rows(w3), []string{"a.go", "b.go"}) {
		t.Errorf("landed: %v", rows(w3))
	}
}

// A file the stale list names but the disk lost: the open's error, painted.
func TestQuickOpenDeleted(t *testing.T) {
	w, s := newQuick(t, map[string]string{"a.go": "x\n"}, "gone.go")
	s.quickOpen()
	s.typ("gone")
	s.press(port.KeyEnter, 0)
	s.settle()
	if w.cur.path != "a.go" || len(w.strip()) != 1 || !strings.Contains(w.Message(), "Failed to open gone.go") {
		t.Fatalf("shown %s tabs %d message %q", w.cur.path, len(w.strip()), w.Message())
	}
}

// One input at a time: cmd-P replaces find (its query kept); the comment
// box's words are kept as a draft; from the review pane esc gives the keys
// back there; cmd-F with quick open open is find.
func TestQuickOpenAndTheOthers(t *testing.T) {
	w, s := newQuick(t, quickFiles)
	s.chord('f', 0)
	s.typ("package")
	s.quickOpen()
	if w.inp == nil || w.inp.kind != inputOpen || w.lastFind != "package" {
		t.Fatalf("find replaced: %+v last %q", w.inp, w.lastFind)
	}
	s.chord('f', 0)
	if w.inp == nil || w.inp.kind != inputFind || w.inp.ed.Text() != "package" {
		t.Fatal("cmd-F from quick open")
	}
	s.press(port.KeyEscape, 0)
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.frame()
	s.chord('k', 0)
	s.typ("my words")
	s.quickOpen()
	if w.Composing() || w.inp == nil || w.Summary().Drafts != 1 {
		t.Fatalf("composing %v open %v drafts %d", w.Composing(), w.inp != nil, w.Summary().Drafts)
	}
	s.press(port.KeyEscape, 0)
	s.press(port.KeyEscape, 0)
	s.chord('R', port.ModAlt)
	s.quickOpen()
	s.press(port.KeyEscape, 0)
	if w.Focus() != "review" {
		t.Fatalf("esc from the review: focus %q", w.Focus())
	}
}

// 320 px and size 32: the list under the box, the base name painted
// before its directory (the directory is cut first).
func TestQuickOpenNarrowAndBig(t *testing.T) {
	long := "very/long/directory/names/that/go/on/and/on/for/ever/and/ever/target_file.go"
	w, s := newQuick(t, map[string]string{"a.go": "x\n"}, long)
	s.quickOpen()
	s.typ("target")
	for _, size := range []float32{13, 32} {
		w.codeSize = size
		for _, width := range []float32{1100, 320} {
			s.size.X = width
			s.frame()
			if w.lay.quick.Dy() < w.th.Space.NoticeRow || w.lay.quick.Min.Y != w.lay.inputBox.Max.Y || w.lay.quick.Max.X > width {
				t.Fatalf("size %v width %v: list %v box %v", size, width, w.lay.quick, w.lay.inputBox)
			}
			if !slices.Contains(s.c.texts, "target_file.go") {
				t.Fatalf("size %v width %v: base name cut: %q", size, width, s.c.texts)
			}
		}
	}
}

// 6: typing on 100,000 paths: a one-letter query and on, per key.
func TestQuickOpenLatency(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("big input")
	}
	ps := make([]string, 100_000)
	for i := range ps {
		ps[i] = fmt.Sprintf("src/pkg%03d/sub%02d/file_%05d_handler.go", i%997, i%37, i)
	}
	slices.Sort(ps)
	w, s := newFind(t, map[string]string{"a.go": "x\n"})
	w.SetPaths(func(context.Context, bool) ([]string, error) { return ps, nil })
	s.quickOpen()
	worst := time.Duration(0)
	for _, r := range "src/handlerX" {
		start := time.Now()
		s.typ(string(r))
		rows(w)
		worst = max(worst, time.Since(start))
	}
	t.Logf("worst key on 100k paths: %v", worst)
	if worst > loadbudget.Budget(60*time.Millisecond) {
		t.Fatalf("worst key %v", worst)
	}
}

// One pane at a time with the review shown: the box is over it, in view.
func TestQuickOpenOnePane(t *testing.T) {
	w, _, s := newMemWorkspace(t, quickFiles, "a.go", func(c *Config) { c.Layout = LayoutFile })
	s.settle()
	w.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.go", "cmd/dt/main.go"}, nil })
	s.chord('R', port.ModAlt)
	s.settle()
	s.quickOpen()
	if w.lay.inputBox.Dx() < 100 || w.lay.quick.Dx() < 100 {
		t.Fatalf("focus %q box %v list %v", w.Focus(), w.lay.inputBox, w.lay.quick)
	}
	s.typ("main")
	s.press(port.KeyEnter, 0)
	s.settle()
	if w.cur.path != "cmd/dt/main.go" || w.Focus() != "file" || w.fileRect().Dx() < 100 {
		t.Fatalf("shown %s focus %q file %v", w.cur.path, w.Focus(), w.fileRect())
	}
}

// The refusal of a gone file is quick open's only: a host's Open (dt open)
// of a path not yet on disk opens it as a new empty file, as before.
func TestQuickOpenRefusalIsItsOwn(t *testing.T) {
	w, s := newQuick(t, map[string]string{"a.go": "x\n"})
	if err := w.Open(s.h, "new.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.cur.path != "new.go" || w.Text() != "" || w.fileTab(w.cur) == nil {
		t.Fatalf("host open of a new path: shown %s text %q open %v msg %q", w.cur.path, w.Text(), w.fileTab(w.cur) != nil, w.Message())
	}
}

// Events while the box is open: an agent's edit of the shown file leaves
// the box and its list; the window losing the keys keeps the box, and
// they come back to it; a host showing another file closes it.
func TestQuickOpenEventsWhileOpen(t *testing.T) {
	w, s := newQuick(t, quickFiles)
	s.quickOpen()
	s.typ("main")
	if _, err := w.cur.ed.AgentReplace(0, 0, "// agent\n"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	if w.inp == nil || w.Focus() != "open" || selRow(w) != "cmd/dt/main.go" || w.inp.ed.Text() != "main" {
		t.Fatalf("agent edit: open %v focus %q sel %q", w.inp != nil, w.Focus(), selRow(w))
	}
	s.w.Event(s.h, port.FocusEvent{Focused: false})
	s.frame()
	if w.inp == nil || w.CaretIn() != "none" {
		t.Fatalf("focus lost: open %v caret %q", w.inp != nil, w.CaretIn())
	}
	s.w.Event(s.h, port.FocusEvent{Focused: true})
	s.press(port.KeyDown, 0)
	if w.CaretIn() != "open" || selRow(w) == "cmd/dt/main.go" {
		t.Fatalf("focus back: caret %q sel %q", w.CaretIn(), selRow(w))
	}
	if err := w.Open(s.h, "docs/naïve.txt", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.inp != nil || w.cur.path != "docs/naïve.txt" || w.Focus() != "file" {
		t.Fatalf("host open: box %v shown %s focus %q", w.inp != nil, w.cur.path, w.Focus())
	}
}

// slotKeeps: find's keys act only on a find slot. In quick open cmd-G
// (key or Run) leaves the box as it is and says it is find's, as in
// search; cmd-P by Run keeps it.
func TestQuickOpenFindKeysCloseIt(t *testing.T) {
	w, s := newQuick(t, map[string]string{"a.go": "beta beta\n"})
	s.chord('f', 0)
	s.typ("beta")
	s.press(port.KeyEscape, 0)
	s.quickOpen()
	sel := s.selS()
	s.typ("a")
	s.chord('g', 0)
	if w.inp == nil || w.inp.kind != inputOpen || w.inp.ed.Text() != "a" || !strings.Contains(w.Message(), "find") {
		t.Fatalf("cmd-G in quick open: %+v %q", w.inp, w.Message())
	}
	if !w.Run(s.h, CmdQuickOpen) || w.inp == nil || w.inp.kind != inputOpen {
		t.Fatal("Run cmd-P closed quick open")
	}
	w.Run(s.h, CmdFindNext)
	if w.inp == nil || w.inp.kind != inputOpen || s.selS() != sel {
		t.Fatalf("Run cmd-G in quick open: %+v sel %s", w.inp, s.selS())
	}
}

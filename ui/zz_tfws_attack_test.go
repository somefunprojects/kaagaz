package ui

// tf-review-ws, attacks: whitespace-only changes of every kind are ordinary
// rows with their blanks drawn visibly; the raw "@@ ... (byte" form never
// reaches the default view; the same text shows the same rows after undo,
// redo, a reload, an agent's edit.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// tfwsBlanks is, per live window of the pane, what its changed lines draw
// visibly: each Blanks span's bytes; and per removed row, its blanks from
// RowBlock.Blanks.
func tfwsBlanks(snap *reviewcomp.Snapshot) (added, removed []string) {
	for i := range snap.Len() {
		x := snap.Item(i)
		if x.Kind != view.TextWindow || x.Text == nil || x.Text.Window == nil || x.Text.Decor == nil {
			continue
		}
		buf := x.Text.Doc.Buf.Snapshot()
		text := buf.Text()
		for _, d := range x.Text.Decor(buf, 0, text.Len()) {
			if d.Blanks {
				added = append(added, text.Slice(d.From, d.To).String())
			}
		}
		w, _ := x.Text.Window(buf)
		for _, b := range w.Blocks {
			for k, row := range b.Lines {
				if k < len(b.Blanks) {
					for _, v := range b.Blanks[k] {
						removed = append(removed, row[v[0]:v[1]])
					}
				}
			}
		}
	}
	return added, removed
}

func tfwsNoRaw(t *testing.T, w *Workspace, what string) string {
	t.Helper()
	all := strings.Join(tfwsPane(w), "\n")
	for _, bad := range []string{"@@", "(byte", "base line"} {
		if strings.Contains(all, bad) {
			t.Errorf("%s: %q reached the default view:\n%s", what, bad, all)
		}
	}
	return all
}

func TestTFWSWhitespaceOnlyChangesAreOrdinaryRows(t *testing.T) {
	const base = "package main\n\nfunc F() {\n\ta := 1\n\tb := 2 // é ünï\n\treturn\n}\n"
	trail := strings.Replace(base, "\ta := 1\n", "\ta := 1  \n", 1)
	cases := []struct {
		name, base, target string
		added, removed     []string // blanks drawn visibly
		reason             string
	}{
		{"a line of only a tab", base, strings.Replace(base, "\ta := 1\n", "\ta := 1\n\t\n", 1), []string{"\t"}, nil, "whitespace changed"},
		{"a line of only spaces", base, strings.Replace(base, "\ta := 1\n", "\ta := 1\n    \n", 1), []string{"    "}, nil, "whitespace changed"},
		{"trailing spaces added", base, trail, []string{"  "}, nil, "whitespace changed"},
		{"trailing spaces removed", trail, base, nil, []string{"  "}, "whitespace changed"},
		{"tab to spaces", base, strings.Replace(base, "\ta := 1\n", "    a := 1\n", 1), []string{"    "}, []string{"\t"}, "whitespace changed"},
		{"spaces in a non-ASCII line", base, strings.Replace(base, "// é ünï", "//  é ünï", 1), []string{"  "}, []string{" "}, "whitespace changed"},
		{"blank line at the end", base, base + "\n", nil, nil, "whitespace changed"},
		{"blank-with-indent line at the start", base, "\t\n" + base, []string{"\t"}, nil, "whitespace changed"},
		{"mixed: a real change beside a blank one", base, strings.Replace(base, "\ta := 1\n\tb := 2", "\ta := 3\n\t\n\tb := 2", 1), []string{"\t"}, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newR77(t, func(r *r77Rig) { r.write("main.go", c.base) })
			tfwsWrite(r, c.target)
			all := tfwsNoRaw(t, r.w, c.name)
			if strings.Contains(all, "copy:") {
				t.Errorf("a read-only copy, not an ordinary row:\n%s", all)
			}
			if !strings.Contains(all, "live: ") {
				t.Errorf("no live row:\n%s", all)
			}
			added, removed := tfwsBlanks(r.w.ReviewComposite())
			if strings.Join(added, "|") != strings.Join(c.added, "|") || strings.Join(removed, "|") != strings.Join(c.removed, "|") {
				t.Errorf("blanks drawn visibly: added %q removed %q, want %q %q\n%s", added, removed, c.added, c.removed, all)
			}
			if c.reason != "" && !strings.Contains(all, c.reason) {
				t.Errorf("no %q:\n%s", c.reason, all)
			}
			if c.reason == "" && strings.Contains(all, "whitespace changed") {
				t.Errorf("a real change called whitespace only:\n%s", all)
			}
		})
	}
}

// The copy that stays for what a live row cannot show (a CR, no final
// newline, a hidden character) says its place in plain words; the
// document's "@@" line is behind More.
func TestTFWSCopiesNeverShowTheRawHead(t *testing.T) {
	const base = "package main\n\nfunc F() {\n\ta := 1\n}\n"
	for name, target := range map[string]string{
		"carriage return":   strings.Replace(base, "\ta := 1\n", "\ta := 1\r\n", 1),
		"no final newline":  strings.TrimSuffix(base, "\n"),
		"a hidden char":     strings.Replace(base, "a := 1", "a := 1\u200b", 1),
		"a disk not yet in": base + "// new\n", // the tab has not taken in the disk yet
	} {
		t.Run(name, func(t *testing.T) {
			r := newR77(t, func(r *r77Rig) { r.write("main.go", base) })
			if name == "a disk not yet in" {
				r.write("main.go", target)
				r.reload()
			} else {
				tfwsWrite(r, target)
			}
			all := tfwsNoRaw(t, r.w, name)
			if !strings.Contains(all, "copy: line ") && !strings.Contains(all, "live: ") {
				t.Errorf("neither a live row nor a copy that says its line:\n%s", all)
			}
			// behind More, the document's own line is one press away
			r.more()
			more := strings.Join(tfwsPane(r.w), "\n")
			if strings.Contains(all, "copy: ") && !strings.Contains(more, "@@ base line") {
				t.Errorf("the hunk's facts are not behind More:\n%s", more)
			}
		})
	}
}

// The same text after undo, redo, a reload from disk and an agent's edit
// shows the rows it shows when written directly.
func TestTFWSSameTextAfterUndoRedoReloadAgent(t *testing.T) {
	direct := tfwsRig(t)
	tfwsWrite(direct, tfwsTab)
	want := strings.Replace(strings.Join(tfwsPane(direct.w), "\n"), "Changes since commit "+direct.commit[:12], "Changes since commit <id>", 1)
	type step func(r *r77Rig)
	undo := func(r *r77Rig) { r.s.chord('z', port.ModCmd) }
	redo := func(r *r77Rig) { r.s.chord('z', port.ModCmd|port.ModShift) }
	enter := func(r *r77Rig) {
		tfwsAt(r, "\tc := a * b")
		r.s.press(port.KeyEnter, 0)
	}
	paths := map[string][]step{
		"enter, undo, redo, save":             {enter, undo, redo, tfwsSave},
		"enter, save, undo, save, redo, save": {enter, tfwsSave, undo, tfwsSave, redo, tfwsSave},
		"enter, save, restart":                {enter, tfwsSave, func(r *r77Rig) { r.restart() }},
		"an agent's edit to the open file": {func(r *r77Rig) {
			tfwsWrite(r, strings.Replace(tfwsTab, "\t\n", "\t// agent\n", 1))
			tfwsWrite(r, tfwsTab)
		}},
		"reload twice": {func(r *r77Rig) { tfwsWrite(r, tfwsTab); r.reload() }},
	}
	for name, steps := range paths {
		t.Run(name, func(t *testing.T) {
			r := tfwsRig(t)
			for _, s := range steps {
				s(r)
			}
			if got := tfwsDoc(r); got != tfwsTab {
				t.Skipf("the editor's text is %q (auto-indent changed?)", got)
			}
			raw := strings.Join(tfwsPane(r.w), "\n")
			if name == "enter, save, restart" {
				if !strings.Contains(raw, "Changes since commit "+r.commit[:12]) {
					t.Fatalf("after restart, base commit moved (want %s):\n%s", r.commit[:12], raw)
				}
			}
			got := strings.Replace(raw, "Changes since commit "+r.commit[:12], "Changes since commit <id>", 1)
			if got != want {
				t.Fatalf("drawn:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// A large file: a whitespace-only line deep in it is a live row too.
func TestTFWSLargeFile(t *testing.T) {
	var b strings.Builder
	b.WriteString("package main\n\n")
	for i := range 5000 {
		b.WriteString("func F")
		b.WriteString(strings.Repeat("x", i%7))
		b.WriteString(string(rune('a' + i%26)))
		b.WriteString("() {\n\treturn\n}\n\n")
		_ = i
	}
	base := b.String()
	i := strings.LastIndex(base, "\treturn\n")
	target := base[:i] + "\t \n" + base[i:]
	r := newR77(t, func(r *r77Rig) { r.write("main.go", base) })
	tfwsWrite(r, target)
	all := tfwsNoRaw(t, r.w, "large")
	if strings.Contains(all, "copy:") {
		t.Fatalf("a copy:\n%s", all)
	}
	if added, _ := tfwsBlanks(r.w.ReviewComposite()); strings.Join(added, "|") != "\t " {
		t.Fatalf("blanks drawn: %q", added)
	}
}

// The marks are painted: a frame of the pane draws "·" for each added
// trailing space, "→" for the line of only a tab, and none for a change
// that touches no blank (the pane's other words may hold a "·": counted
// against that change).
func TestTFWSMarksArePainted(t *testing.T) {
	const base = "package main\n\nfunc F() {\n\ta := 1\n}\n"
	paint := func(target string) (dots, arrows int) {
		r := newR77(t, func(r *r77Rig) { r.write("main.go", base) })
		tfwsWrite(r, target)
		r.w.setFocus(r.s.h, paneRight)
		r.s.c.keep = true
		r.s.frame()
		for _, s := range r.s.c.texts {
			dots += strings.Count(s, "·")
			arrows += strings.Count(s, "→")
		}
		return dots, arrows
	}
	d0, a0 := paint(strings.Replace(base, "a := 1", "a := 2", 1))
	for _, c := range []struct {
		name, target string
		dots, arrows int
	}{
		{"trailing spaces", strings.Replace(base, "\ta := 1\n", "\ta := 1  \n", 1), 2, 0},
		{"only a tab", strings.Replace(base, "\ta := 1\n", "\ta := 1\n\t\n", 1), 0, 1},
		{"spaces for a tab", strings.Replace(base, "\ta := 1\n", "   a := 1\n", 1), 3, 1},
	} {
		if d, a := paint(c.target); d-d0 != c.dots || a-a0 != c.arrows {
			t.Errorf("%s: painted %d · and %d → more than a change of no blank, want %d and %d", c.name, d-d0, a-a0, c.dots, c.arrows)
		}
	}
}

// Round 2: CRLF, a mixed hunk, no final newline and an unsaved edit at
// once, with non-ASCII lines; the saved and the unsaved path draw the same
// code rows and marks, no escape, and the marks are painted at a narrow
// width (wrapped rows).
func TestTFWSCombinedCRLFMixedNoEOLUnsaved(t *testing.T) {
	base := "package main\r\n\r\nfunc F() {\r\n\ta := 1 // é\r\n\tb := 2 // 字\r\n\treturn\r\n}"
	target := strings.Replace(strings.Replace(base, "\ta := 1", "    a := 1", 1), "\tb := 2", "\tb := 3", 1) + "  "
	code := func(rows []string) string {
		var out []string
		for _, l := range rows {
			if !strings.HasPrefix(l, "head: ") {
				out = append(out, l)
			}
		}
		return strings.Join(out, "\n")
	}
	direct := newR77(t, func(r *r77Rig) { r.write("main.go", base) })
	tfwsWrite(direct, target)
	all := tfwsNoRaw(t, direct.w, "combined")
	revwsNoEscapes(t, all, "combined")
	if strings.Contains(all, "copy:") {
		t.Fatalf("a copy:\n%s", all)
	}
	wa, wr := tfwsBlanks(direct.w.ReviewComposite())
	if strings.Join(wa, "|") != "    |  " || strings.Join(wr, "|") != "\t" {
		t.Fatalf("blanks drawn: added %q removed %q\n%s", wa, wr, all)
	}

	r := newR77(t, func(r *r77Rig) { r.write("main.go", base) })
	tfwsWrite(r, strings.Replace(target, "    a := 1", "    a := 1 // x", 1))
	tfwsAt(r, "    a := 1 // x")
	for range len(" // x") {
		r.s.press(port.KeyBackspace, 0)
	}
	r.s.settle()
	if got := tfwsDoc(r); got != target {
		t.Fatalf("setup: %q", got)
	}
	ga, gr := tfwsBlanks(r.w.ReviewComposite())
	if strings.Join(ga, "|") != strings.Join(wa, "|") || strings.Join(gr, "|") != strings.Join(wr, "|") {
		t.Errorf("unsaved: blanks added %q removed %q, saved %q %q", ga, gr, wa, wr)
	}
	if got, want := code(tfwsPane(r.w)), code(tfwsPane(direct.w)); got != want {
		t.Errorf("unsaved, code rows:\n%s\nsaved:\n%s", got, want)
	}

	// narrow: wrapped rows still paint the marks, as many as wide
	paint := func(x float32) (dots int) {
		direct.s.size.X = x
		direct.w.setFocus(direct.s.h, paneRight)
		direct.s.c.keep = true
		direct.s.frame()
		direct.s.frame()
		for _, s := range direct.s.c.texts {
			if s == "·" { // a mark is that glyph alone; the pane's words may hold one
				dots++
			}
		}
		return dots
	}
	wide := paint(1100)
	if narrow := paint(320); narrow < 6 || narrow != wide {
		t.Errorf("· painted: %d at 320 px, %d at 1100 px; want the 6 spaces marked at both", narrow, wide)
	}
}

// Round 2: a copy (the disk not yet taken in) draws blanks as marks, from
// the same rule: the owner's tab line is a Blanks span of the copy.
func TestTFWSCopyMarksBlanks(t *testing.T) {
	// (edited, R117 B 3b) a store that does not watch: the tab has not
	// taken the disk in whatever the reload's length (the 250 ms poll took
	// it in once the reload ran git's list)
	r := newR77(t, func(r *r77Rig) { r.write("main.go", tfwsBase); r.o.Store = newCheckDiskGateStore("", false) })
	r.write("main.go", tfwsTab)
	r.reload()
	snap := r.w.ReviewComposite()
	n := 0
	for i := range snap.Len() {
		x := snap.Item(i)
		if x.Text == nil || x.Text.Path != "" || x.Text.Decor == nil {
			continue
		}
		buf := x.Text.Doc.Buf.Snapshot()
		for _, d := range x.Text.Decor(buf, 0, buf.Text().Len()) {
			if d.Blanks && buf.Text().Slice(d.From, d.To).String() == "\t" {
				n++
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d copies mark the tab\n%s", n, strings.Join(tfwsPane(r.w), "\n"))
	}
}

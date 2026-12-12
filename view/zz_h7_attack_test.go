package view

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// h7 attacks (the manager's list, on top of design 18's (d)), at the view's
// level: the platform is h7Gio, the editors are real.

// Two views of one file (the file on the left, an excerpt of it in the
// review pane: two editors over one Document). A composition is open in
// one; the other is edited. Elsewhere: the composition goes on, Gio never
// discards it, and both texts land. Touching the marked text: it is
// cancelled with a line, its late commit lands nowhere, and the other
// view's edit stays.
func TestH7AttackTwoViewsOfOneFile(t *testing.T) {
	const text = "AAAA\nBBBB\nCCCC\n"
	for _, tc := range []struct {
		name   string
		at     int    // the other view's caret
		typed  string // what it types there
		want   string
		cancel bool
	}{
		{"elsewhere", 12, "Q", "AA漢AA\nBBBB\nCCQCC\n", false},
		{"beforeOnItsLine", 1, "Q", "AQA漢AA\nBBBB\nCCCC\n", false},
		// cancelled: か and な go, Q stays, the caret where the composition
		// began; the truth told at the next frame makes Gio discard its
		// composition, and the next keys are a new one, at the caret
		{"insideTheMarkedText", 3, "Q", "AA漢QAA\nBBBB\nCCCC\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newHarness(t, text)
			x.setSel(0, selection.Caret(2))
			other := NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
			other.Event(x.host, port.FocusEvent{Focused: true})
			g := h7Ed(t, x)
			g.marked("k")
			g.marked("か") // "AAかAA": the marked text is bytes 2..5
			g.frame()
			at := tc.at
			if at > 2 {
				at += len("か")
			}
			if tc.cancel { // between the runes of "かな"
				g.marked("かな")
				g.frame()
				at = 2 + len("か")
			}
			other.sync()
			other.setSel(0, selection.Caret(at))
			other.ReplaceText(other.text.OffsetToRune(at), other.text.OffsetToRune(at), tc.typed) // its own platform: typed there
			x.ed.sync()
			if tc.cancel && x.ed.msg == "" {
				t.Errorf("the composition ended under the other view's edit with no line")
			}
			g.frame()
			if !tc.cancel && g.discards != 0 {
				t.Fatalf("Gio discarded the composition after the other view's edit")
			}
			if tc.cancel && (g.discards != 1 || strings.ContainsAny(x.text(), "かな") || !strings.Contains(x.text(), "Q")) {
				t.Fatalf("after the cancel: text %q, %d discards: want か and な gone, Q kept, Gio told", x.text(), g.discards)
			}
			g.marked("かん")
			g.commit("漢")
			g.frame()
			x.wantText(tc.want)
		})
	}
}

// Dead keys with several cursors: the accent is marked at the main cursor,
// the letter after it commits at every cursor; an accent then a space
// commits the accent alone.
func TestH7AttackDeadKeysSeveralCursors(t *testing.T) {
	for main := 0; main < 3; main++ {
		for _, tc := range []struct{ then, want string }{
			{"é", "aaé\nbbé\nccé\n"},
			{"´", "aa´\nbb´\ncc´\n"},
		} {
			t.Run(fmt.Sprintf("main%d/%s", main, tc.then), func(t *testing.T) {
				x := newHarness(t, "aa\nbb\ncc\n")
				x.setSel(main, selection.Caret(2), selection.Caret(5), selection.Caret(8))
				g := h7Ed(t, x)
				g.marked("´") // ⌥E: the dead key is marked text
				g.frame()
				if g.discards != 0 {
					t.Fatalf("Gio discarded the dead key's composition")
				}
				g.commit(tc.then)
				g.frame()
				x.wantText(tc.want)
				if n := len(x.ed.Selections().Ranges()); n != 3 {
					t.Errorf("%d cursors after the dead key, want 3", n)
				}
				x.do("edit.undo")
				x.wantText("aa\nbb\ncc\n")
			})
		}
	}
}

// An agent streams edits elsewhere for ten seconds of frames (600 at 60 Hz)
// while the person composes: an edit above the composition every frame, and
// the input method's update every 30 frames. Gio never discards it, the
// commit lands where it began, and every agent line is there.
func TestH7AttackAgentStreamsWhileComposing(t *testing.T) {
	x := newHarness(t, "top\nAAAA\nBBBB\n")
	x.setSel(0, selection.Caret(len("top\nAA")))
	g := h7Ed(t, x)
	g.marked("k")
	kana := []rune("かなにぬねのはひふへほまみむめもやゆよらりるれろわをん")
	for f := 1; f <= 600; f++ {
		z2Agent(t, x, 0, 0, "agent\n") // above the composition, every frame
		g.frame()
		if g.discards != 0 {
			t.Fatalf("frame %d: Gio discarded the composition while an agent edited elsewhere", f)
		}
		if f%30 == 0 {
			g.marked(string(kana[:f/30]))
		}
	}
	g.commit("漢字")
	g.frame()
	got := x.text()
	if n := strings.Count(got, "agent\n"); n != 600 {
		t.Errorf("%d agent lines, want 600", n)
	}
	if !strings.HasSuffix(got, "top\nAA漢字AA\nBBBB\n") {
		t.Errorf("the commit did not land where the composition began: ...%q", got[len(got)-30:])
	}
}

// An agent's edits stream across the marked text: the first touch cancels
// the composition (one line); the input method's later updates and commit,
// sent before it hears, land nowhere; the agent's text all stays.
func TestH7AttackAgentStreamsAcrossTheComposition(t *testing.T) {
	x := newHarness(t, "AAAA\nBBBB\n")
	x.setSel(0, selection.Caret(2))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("かな")
	z2Agent(t, x, 2+len("か"), 2+len("か"), "Z") // between か and な
	x.ed.sync()
	if x.ed.msg == "" {
		t.Errorf("cancelled with no line")
	}
	for range 5 {
		z2Agent(t, x, 0, 0, "y")
		g.marked("かなに")
	}
	g.commit("仮名に")
	g.frame()
	x.wantText("yyyyyAAZAA\nBBBB\n")
}

// Fix round 1's ruling: an agent edit touching what a suspended cursor
// holds cancels the composition. What zz_revh7's
// TestRevH7AgentTextInsideSuspendedSlotKept and zz_review2's
// TestZZReview2IMESecondaryCursorsAndAnotherWriter hold besides "it goes
// on" still holds: the agent's text inside or over the suspended text
// stays, the person's text stays, nothing composed lands, one line.
func TestH7AttackAgentTouchesASuspendedCursor(t *testing.T) {
	for _, tc := range []struct {
		name     string
		from, to int // in "aaka\nbbka\n" (the second cursor's "ka" is 7..9)
		text     string
		want     string
	}{
		{"insideItsText", 8, 8, "Z", "aa\nbbZ\n"},
		{"overItsText", 7, 9, "AGENT", "aa\nbbAGENT\n"},
		{"itsTextGone", 7, 9, "", "aa\nbb\n"},
		{"itsLineGone", 5, 10, "", "aa\n"},
	} {
		for _, end := range []string{"commit", "cancel", "update"} {
			t.Run(tc.name+"/"+end, func(t *testing.T) {
				x := newHarness(t, "aa\nbb\n")
				x.setSel(0, selection.Caret(2), selection.Caret(5))
				g := h7Ed(t, x)
				g.marked("ka")
				if x.text() != "aaka\nbbka\n" || !x.ed.Composing() {
					t.Fatalf("setup: %q", x.text())
				}
				z2Agent(t, x, tc.from, tc.to, tc.text)
				x.ed.sync()
				if x.ed.Composing() || x.ed.msg == "" {
					t.Fatalf("composing %v, line %q: want cancelled with a line", x.ed.Composing(), x.ed.msg)
				}
				switch end {
				case "commit":
					g.commit("仮")
				case "cancel":
					g.cancel()
				default:
					g.marked("かな")
					g.commit("仮名")
				}
				g.frame()
				x.wantText(tc.want)
			})
		}
	}
}

// Fix round 1, rebuilds: a List makes its editors again at a new scale
// with a composition open at one or two cursors: the composition goes on
// in the new editor (the gate knows it by name), commits at every cursor,
// and the person's next key lands once, at the caret.
func TestH7AttackListScaleChangeCarriesTheComposition(t *testing.T) {
	for _, n := range []int{1, 2} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			a := NewDocument(lines(40, "alpha"), buffer.Options{})
			ia, _ := excerptOf(t, 11, a, offOfLine(a, 5), offOfLine(a, 8))
			x := newListHarness(t, headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}), ia)
			x.l.FocusItem(x.h, 11)
			_, ea := x.l.Focused()
			ea.sync()
			rs := []selection.Range{selection.Caret(offOfLine(a, 5) + 2), selection.Caret(offOfLine(a, 6) + 2)}[:n]
			ea.setSel(0, rs...)
			x.frame()
			g := h7New(t, x.l.TextInput, func() string {
				if _, ed := x.l.Focused(); ed != nil {
					return ed.Text()
				}
				return ""
			})
			g.marked("k")
			g.marked("かな")
			g.frame()
			for _, scale := range []float32{2, 1, 3} {
				x.l.Frame(x.h, port.FrameInfo{Now: x.now, Size: port.Point{X: x.W, Y: x.H}, Scale: scale}, &recCanvas{}, fakeShaper{W: 8})
				g.frame()
				if g.discards != 0 {
					t.Fatalf("scale %v: Gio discarded the composition", scale)
				}
				if _, eb := x.l.Focused(); eb == nil || !eb.Composing() {
					t.Fatalf("scale %v: the made-again editor holds no composition", scale)
				}
			}
			g.marked("かなに")
			g.commit("仮名に")
			g.frame()
			g.commit("x")
			g.frame()
			got := a.Buf.Snapshot().Text().String()
			if c := strings.Count(got, "仮名に"); c != n || strings.Count(got, "仮名にx") != n || strings.Contains(got, "k") {
				t.Errorf("%d commits (want %d), each followed by the next key: %q", c, n, strings.Split(got, "\n")[4:6])
			}
		})
	}
}

// An item whose editor holds a composition goes from the List (its excerpt
// is replaced by another file's): the composition is cancelled, nothing of
// it stays at any cursor, a line says so, and the input method's late
// commit lands in neither file.
func TestH7AttackListItemGoesUnderTheComposition(t *testing.T) {
	a := NewDocument(lines(40, "alpha"), buffer.Options{})
	b := NewDocument(lines(40, "beta"), buffer.Options{})
	ia, _ := excerptOf(t, 11, a, offOfLine(a, 5), offOfLine(a, 8))
	ib, _ := excerptOf(t, 21, b, offOfLine(b, 5), offOfLine(b, 8))
	x := newListHarness(t, headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}), ia, headItem(20, HeadFile, HeadCell{Role: CellPath, Text: "b.go"}), ib)
	var said []string
	x.l.Say = func(s string) { said = append(said, s) }
	x.l.FocusItem(x.h, 11)
	_, ea := x.l.Focused()
	ea.sync()
	ea.setSel(0, selection.Caret(offOfLine(a, 5)+2), selection.Caret(offOfLine(a, 6)+2))
	x.frame()
	wantA, wantB := a.Buf.Snapshot().Text().String(), b.Buf.Snapshot().Text().String()
	g := h7New(t, x.l.TextInput, func() string {
		if _, ed := x.l.Focused(); ed != nil {
			return ed.Text()
		}
		return ""
	})
	g.marked("k")
	g.marked("かな")
	g.frame()
	x.src.snap = &listSnap{items: []Item{headItem(20, HeadFile, HeadCell{Role: CellPath, Text: "b.go"}), ib}}
	x.frame()
	if !slices.ContainsFunc(said, func(s string) bool { return strings.Contains(s, "composition cancelled") }) {
		t.Errorf("no line said the composition was cancelled: %q", said)
	}
	g.marked("かなに")
	g.commit("仮名に")
	g.frame()
	if got := a.Buf.Snapshot().Text().String(); got != wantA {
		t.Errorf("a.go kept part of the composition: %q", strings.Split(got, "\n")[4:6])
	}
	if got := b.Buf.Snapshot().Text().String(); got != wantB {
		t.Errorf("the late commit landed in b.go: %q", strings.Split(got, "\n")[4:6])
	}
}

// The stale-call rule (final round): Escape ends the composition as typed
// while the truth equals the platform's picture, so the platform keeps
// composing. Everything it then sends for that composition (a re-sent
// mark, more keys into it, its commit) lands nowhere, and the reports
// repeat its picture so that it is not cut off half way (review: commit
// after a reported cancel). Once it ends the composition itself, the next
// one begins at the caret; the as-typed text is untouched.
func TestH7AttackEndedCompositionThenTheNextOne(t *testing.T) {
	x := newHarness(t, "aa\nbb\n")
	x.setSel(0, selection.Caret(2))
	g := h7Ed(t, x)
	g.marked("k")
	g.marked("かな")
	g.frame()
	x.ed.Event(x.host, port.Stroke{Key: port.KeyEscape})
	g.frame()
	if g.discards != 0 {
		t.Fatal("premise: the truth equals the platform's picture")
	}
	g.marked("かなn") // the input method goes on with what Escape ended: dropped
	g.frame()
	g.marked("かなに")
	g.commit("仮名に") // and commits it: dropped
	g.frame()
	if x.text() != "aaかな\nbb\n" || g.discards != 0 {
		t.Fatalf("what the input method sent for the ended composition landed: %q (%d discards)", x.text(), g.discards)
	}
	g.marked("s")
	g.marked("す")
	g.commit("酢")
	g.frame()
	x.wantText("aaかな酢\nbb\n")
}

// A commit that shares its end with the marked text (okurigana: たべる
// becomes 食べる): the buffer keeps only what changed, and the caret still
// goes after the whole committed word, at one cursor and at three; the
// next key follows it.
func TestH7AttackCommitSharingItsEnd(t *testing.T) {
	for _, n := range []int{1, 3} {
		x := newHarness(t, "aa\nbb\ncc\n")
		x.setSel(0, []selection.Range{selection.Caret(2), selection.Caret(5), selection.Caret(8)}[:n]...)
		g := h7Ed(t, x)
		g.marked("t")
		g.marked("たべる")
		g.commit("食べる")
		g.frame()
		g.commit("x")
		g.frame()
		want := []string{"aa食べるx", "bb", "cc"}
		for i := 1; i < n; i++ {
			want[i] += "食べるx"
		}
		x.wantText(strings.Join(want, "\n") + "\n")
	}
}

// Fix round 2: the input method selects a clause (or puts its caret) at
// every place in its marked text, then commits text equal to it, shorter,
// longer, or sharing its end; at one cursor and three. The caret is after
// the whole committed text at every cursor (closeWith decides it), and the
// next key replaces none of it.
func TestH7AttackClauseThenCommit(t *testing.T) {
	const marked = "かなに"
	for _, commit := range []string{"かなに", "仮", "仮名にする", "仮なに"} {
		for a := 0; a <= 3; a++ {
			for b := a; b <= 3; b++ {
				for _, n := range []int{1, 3} {
					t.Run(fmt.Sprintf("%s/%d%d/%d", commit, a, b, n), func(t *testing.T) {
						x := newHarness(t, "aa\nbb\ncc\n")
						x.setSel(0, []selection.Range{selection.Caret(2), selection.Caret(5), selection.Caret(8)}[:n]...)
						g := h7Ed(t, x)
						g.marked("k")
						g.marked(marked)
						g.frame()
						g.markedSel(marked, a, b)
						g.frame()
						g.commit(commit)
						g.frame()
						g.commit("x")
						g.frame()
						want := []string{"aa", "bb", "cc"}
						for i := range n {
							want[i] += commit + "x"
						}
						x.wantText(strings.Join(want, "\n") + "\n")
					})
				}
			}
		}
	}
}

// Fix round 2: an excerpt over three composing cursors (lines 4, 5 and 6)
// shrinks, grows or moves. Hiding any of them cancels the composition at
// once: every line is as it was before it began, a line says so, and the
// platform's late update and commit land nowhere. Keeping all of them
// shown, it goes on and commits at all three.
func TestH7AttackExcerptUnderEachCursor(t *testing.T) {
	for _, tc := range []struct {
		name   string
		win    Window
		cancel bool
	}{
		{"growBoth", Window{First: 1, Last: 12}, false},
		{"moveKeepAll", Window{First: 4, Last: 9}, false},
		{"hideFirst", Window{First: 5, Last: 8}, true},
		{"hideMiddleByShrink", Window{First: 3, Last: 4}, true},
		{"hideLast", Window{First: 3, Last: 5}, true},
		{"moveAway", Window{First: 10, Last: 14}, true},
	} {
		for main := 0; main < 3; main++ {
			t.Run(fmt.Sprintf("%s/main%d", tc.name, main), func(t *testing.T) {
				a := NewDocument(lines(40, "alpha"), buffer.Options{})
				orig := a.Buf.Snapshot().Text().String()
				win := Window{First: 3, Last: 8}
				x := newListHarness(t, headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}), rev2Item(11, a, &win))
				var said []string
				x.l.Say = func(s string) { said = append(said, s) }
				x.l.FocusItem(x.h, 11)
				_, ea := x.l.Focused()
				ea.sync()
				ea.setSel(main, selection.Caret(offOfLine(a, 5)+2), selection.Caret(offOfLine(a, 6)+2), selection.Caret(offOfLine(a, 7)+2))
				x.frame()
				g := rev2ListGio(t, x)
				g.marked("k")
				g.marked("かな")
				g.frame()
				win = tc.win
				x.src.snap = &listSnap{items: slices.Clone(x.src.snap.items)}
				x.frame()
				_, ed := x.l.Focused()
				if !tc.cancel {
					g.frame()
					if g.discards != 0 || ed == nil || !ed.Composing() {
						t.Fatalf("all cursors shown: the composition ended (%d discards)", g.discards)
					}
					g.commit("仮名")
					g.frame()
					if got := a.Buf.Snapshot().Text().String(); strings.Count(got, "al仮名pha") != 3 {
						t.Errorf("committed at %d cursors, want 3: %q", strings.Count(got, "al仮名pha"), strings.Split(got, "\n")[4:7])
					}
					return
				}
				if ed != nil && ed.Composing() {
					t.Fatal("a composing cursor's line is hidden: the composition goes on")
				}
				if got := a.Buf.Snapshot().Text().String(); got != orig {
					t.Errorf("after the cancel lines 4..6 are %q, want them as before", strings.Split(got, "\n")[4:7])
				}
				if !slices.ContainsFunc(said, func(s string) bool { return strings.Contains(s, "cancel") }) {
					t.Errorf("no line said the composition was cancelled: %q", said)
				}
				g.marked("かなに") // late, before the platform hears
				g.commit("仮名に")
				if got := a.Buf.Snapshot().Text().String(); got != orig {
					t.Errorf("the late commit landed: %q", strings.Split(got, "\n")[4:7])
				}
			})
		}
	}
}

// Final round, the stale-call rule. Review checklist item 3: a plain key
// "e", the frame that tells the platform, an agent's edit above it, the
// frame that tells the shifted truth; then AppKit's press-and-hold accent
// replaces the range it remembers for the e, now two runes off. Applied
// by offset it replaced the person's "w" (it did, before this round). It
// names neither the platform's selection, nor a composition, nor what its
// last edit put in, as the picture now is: it touches nothing, and says
// so. At one cursor and three; the person's next key lands at the caret.
// The platform here is a window's gate (the workspace's, a List's), as in
// the product; an Editor's own gate is code's API and takes offsets from
// code that reads the editor's present text.
func TestH7AttackStaleRangeAfterAnAgentAbove(t *testing.T) {
	for _, n := range []int{1, 3} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			x := newHarness(t, "abcd\nwxyz\nwxyz\nwxyz\n")
			x.setSel(0, []selection.Range{selection.Caret(7), selection.Caret(12), selection.Caret(17)}[:n]...)
			win := NewIMEGate(func() (*Editor, *List) { return x.ed, nil })
			g := h7New(t, func() port.TextInputClient { return win }, x.text)
			g.commit("e")
			g.frame()
			z2Agent(t, x, 0, 0, "QQ")
			g.frame()
			before := x.text()
			x.ed.msg = ""
			g.ti().ReplaceText(7, 8, "é") // AppKit's remembered range: the e, before the agent
			g.ti().SetMarkedRange(-1, -1)
			if got := x.text(); got != before {
				t.Fatalf("a stale range was applied: %q, was %q", got, before)
			}
			if x.ed.msg == "" {
				t.Errorf("refused with no line")
			}
			g.frame()
			g.commit("!")
			g.frame()
			want := strings.Replace(before, "wxe", "wxe!", n)
			x.wantText(want)
		})
	}
}

// Updates that share their end with the marked text, then commit or
// cancel, at three cursors (review tested one and two): the whole marked text
// stays marked and goes whole.
func TestH7AttackSharedEndUpdatesThreeCursors(t *testing.T) {
	for _, end := range []string{"commit", "cancel"} {
		t.Run(end, func(t *testing.T) {
			x := newHarness(t, "aa\nbb\ncc\n")
			x.setSel(1, selection.Caret(2), selection.Caret(5), selection.Caret(8))
			g := h7Ed(t, x)
			g.marked("た")
			g.marked("たべる")
			g.frame()
			g.marked("食べる")
			g.frame()
			g.marked("食べるの")
			if end == "commit" {
				g.commit("食べるの")
				g.frame()
				g.commit("x")
				g.frame()
				x.wantText("aa食べるのx\nbb食べるのx\ncc食べるのx\n")
				return
			}
			g.cancel()
			g.frame()
			x.wantText("aa\nbb\ncc\n")
		})
	}
}

// A clause selected, the person's Escape (as typed: the caret after the
// marked text, not over the clause), the input method going on with its
// composition (its clause edit, its commit): nothing of it lands; then a
// new composition lands at the caret. At one cursor and three.
func TestH7AttackClauseEscapeThenGoingOn(t *testing.T) {
	for _, n := range []int{1, 3} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			x := newHarness(t, "aa\nbb\ncc\n")
			x.setSel(0, []selection.Range{selection.Caret(2), selection.Caret(5), selection.Caret(8)}[:n]...)
			g := h7Ed(t, x)
			g.marked("かな")
			g.frame()
			g.markedSel("かな", 0, 1)
			g.frame()
			x.ed.Event(x.host, port.Stroke{Key: port.KeyEscape})
			asTyped := x.text()
			if m := x.ed.Selections().Main(); !m.Empty() {
				t.Fatalf("after Escape the main cursor is a range %v (the input method's clause)", m)
			}
			g.frame()
			if g.cs != -1 {
				g.replace(g.cs, g.cs+1, "仮") // its clause, by its own range
				g.commit("仮名")
				g.frame()
			}
			if got := x.text(); got != asTyped {
				t.Fatalf("what the input method sent for the ended composition landed: %q, want %q", got, asTyped)
			}
			g.marked("s")
			g.commit("酢")
			g.frame()
			if c := strings.Count(x.text(), "酢"); c != n {
				t.Errorf("the next composition landed %d times, want %d: %q", c, n, x.text())
			}
		})
	}
}

// The platform puts its caret at one end of its own selection, then types
// there (h10's rig does this before a composition): by identity that is
// that end of every one of the editor's selections, so nothing selected
// is typed over. A caret it puts anywhere else is no end of its selection
// and moves nothing. At one cursor and three, either end.
func TestH7AttackCaretAtAnEndOfItsSelection(t *testing.T) {
	for _, n := range []int{1, 3} {
		for _, end := range []string{"start", "end"} {
			t.Run(fmt.Sprint(n, end), func(t *testing.T) {
				x := newHarness(t, "ab cd\nab cd\nab cd\n")
				x.setSel(0, []selection.Range{{Anchor: 0, Head: 2}, {Anchor: 6, Head: 8}, {Anchor: 12, Head: 14}}[:n]...)
				win := NewIMEGate(func() (*Editor, *List) { return x.ed, nil })
				ti := win
				a, b := ti.Selection()
				at := min(a, b)
				if end == "end" {
					at = max(a, b)
				}
				ti.SetSelection(at, at)
				ti.ReplaceText(at, at, "か")
				ti.SetMarkedRange(at, at+1)
				ti.ReplaceText(at, at+1, "仮")
				ti.SetMarkedRange(-1, -1)
				put := "仮ab"
				if end == "end" {
					put = "ab仮"
				}
				x.wantText(strings.Replace("ab cd\nab cd\nab cd\n", "ab", put, n))
			})
		}
	}
}

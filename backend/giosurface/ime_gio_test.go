package giosurface

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// The input method as the window delivers it, without a window (R17).
//
// What runs here, and how much of it is the real thing:
//
//   - this package's own frame code (surface.build: drain, the client's
//     frame, syncIME), as it is;
//   - Gio's input.Router, as it is: events queue in it, the frame's
//     commands (key.SelectionCmd, key.SnippetCmd) land in it;
//   - Gio's editor state and its rule for discarding a composition
//     (app/ime.go), copied verbatim into gio_ime_copy_test.go and compared
//     with the Gio in the module cache on every run;
//   - Gio's macOS entry points (app/os_macos.go: gio_setMarkedText,
//     gio_insertText, gio_unmarkText, EditorStateChanged) and the callbacks
//     they use (app/window.go), which are cgo and unexported: transcribed
//     below line for line, C.NSRange replaced by nsRange. Their source is
//     pinned by hash (gioPins): a Gio that changes one of them fails
//     TestGioIsWhatTheModelWasReadFrom and the transcription is read again.
//
// What is not here: AppKit. Which of these entry points an input method
// calls for a key press is written in the scenarios from Apple's
// NSTextInputClient contract, not recorded from a keyboard. A trace of a
// real session (DT_IME_TRACE, imetrace.go) is the check on that.

// ---------------------------------------------------------------- app/window.go, transcribed

// macWindow is the part of Gio's window and its macOS driver that the
// input method talks to.
type macWindow struct {
	imeState editorState   // app.Window.imeState
	queue    *input.Router // app.Window.queue
	// discards counts C.discardMarkedText calls that hit a live
	// composition: Gio found its picture of the text contradicted and threw
	// the user's composition away.
	discards int
}

// processEvent is Window.processEvent for an event.Event: it is queued.
func (w *macWindow) processEvent(e event.Event) { w.queue.Queue(e) }

func (w *macWindow) EditorState() editorState { return w.imeState }

func (w *macWindow) SetComposingRegion(r key.Range) {
	w.imeState.compose = r
	w.processEvent(key.CompositionEvent(r))
}

func (w *macWindow) EditorInsert(text string) {
	sel := w.imeState.Selection.Range
	w.EditorReplace(sel, text)
	start := min(sel.End, sel.Start)
	sel.Start = start + utf8.RuneCountInString(text)
	sel.End = sel.Start
	w.SetEditorSelection(sel)
}

func (w *macWindow) EditorReplace(r key.Range, text string) {
	w.imeState.Replace(r, text)
	w.processEvent(key.EditEvent{Range: r, Text: text})
	w.processEvent(key.SnippetEvent(w.imeState.Snippet.Range))
}

func (w *macWindow) SetEditorSelection(r key.Range) {
	w.imeState.Selection.Range = r
	w.processEvent(key.SelectionEvent(r))
}

// updateState is the end of Window.updateState, after a frame.
func (w *macWindow) updateState() {
	oldState := w.imeState
	newState := oldState
	newState.EditorState = w.queue.EditorState()
	if newState != oldState {
		w.imeState = newState
		w.EditorStateChanged(oldState, newState)
	}
}

// ---------------------------------------------------------------- app/os_macos.go, transcribed

type nsRange struct{ location, length int }

const nsNotFound = int(^uint(0) >> 1) // NSNotFound is NSIntegerMax

var noRange = nsRange{location: nsNotFound}

func (w *macWindow) EditorStateChanged(old, new editorState) {
	if shouldCancelComposition(old, new) {
		if old.compose.Start != -1 {
			w.discards++ // C.discardMarkedText(w.view) with marked text
		}
		w.SetComposingRegion(key.Range{Start: -1, End: -1})
	}
}

func (w *macWindow) unmarkText() {
	w.SetComposingRegion(key.Range{Start: -1, End: -1})
}

func (w *macWindow) setMarkedText(str string, selRange, replaceRange nsRange) {
	state := w.EditorState()
	rng := state.compose
	if rng.Start == -1 {
		rng = state.Selection.Range
	}
	if replaceRange.location != nsNotFound {
		// replaceRange is relative to marked (or selected) text.
		offset := state.UTF16Index(rng.Start)
		start := state.RunesIndex(replaceRange.location + offset)
		end := state.RunesIndex(replaceRange.location + replaceRange.length + offset)
		rng = key.Range{
			Start: start,
			End:   end,
		}
	}
	w.EditorReplace(rng, str)
	comp := key.Range{
		Start: rng.Start,
		End:   rng.Start + utf8.RuneCountInString(str),
	}
	w.SetComposingRegion(comp)

	sel := key.Range{Start: comp.End, End: comp.End}
	if selRange.location != nsNotFound {
		// selRange is relative to inserted text.
		offset := state.UTF16Index(rng.Start)
		start := state.RunesIndex(selRange.location + offset)
		end := state.RunesIndex(selRange.location + selRange.length + offset)
		sel = key.Range{
			Start: start,
			End:   end,
		}
	}
	w.SetEditorSelection(sel)
}

// insertText leaves out one branch of gio_insertText: text that is a
// command key (escape, return, arrows) only ends the composition there. No
// scenario types one.
func (w *macWindow) insertText(str string, crng nsRange) {
	state := w.EditorState()
	rng := state.compose
	if rng.Start == -1 {
		rng = state.Selection.Range
	}
	if crng.location != nsNotFound {
		rng = key.Range{
			Start: state.RunesIndex(crng.location),
			End:   state.RunesIndex(crng.location + crng.length),
		}
	}
	w.EditorReplace(rng, str)
	w.SetComposingRegion(key.Range{Start: -1, End: -1})
	start := rng.Start
	if rng.End < start {
		start = rng.End
	}
	pos := start + utf8.RuneCountInString(str)
	w.SetEditorSelection(key.Range{Start: pos, End: pos})
}

// ---------------------------------------------------------------- the pins

// gioCopied are the declarations of app/ime.go that gio_ime_copy_test.go
// holds verbatim.
var gioCopied = []string{"editorState", "shouldCancelComposition", "imeRange", "normRange",
	"editorState.Replace", "editorState.UTF16Index", "editorState.RunesIndex",
	"areSnippetsConsistent", "snippetSubstring"}

// gioPins are the declarations transcribed above, by file, with the SHA-256
// of their source in Gio v0.10.3.
var gioPins = map[string]map[string]string{
	"os_macos.go": {
		"gio_setMarkedText":         "42f551f8dd68bcf792d6bc258d7fea0fa6b260af117fc5f3740437a36ccc9c88",
		"gio_insertText":            "92b96926e98d7309b9851f8d74b0995e7bc1cecf24075872367f9f68eb83ff1c",
		"gio_unmarkText":            "5949abb026ed918a9506f5aef862ad01bc187ef168d7cfc5fe52c08050201af9",
		"window.EditorStateChanged": "b01b32d1df95fda813e9663f9df579d6bad83565cb62cd50a593635881f96f20",
	},
	"window.go": {
		"callbacks.EditorState":        "cd5e9d6bfb157a3f91850d6d51855e0baf4340355b580ec6ecc20afd2a2e62a7",
		"callbacks.SetComposingRegion": "db225b252f65ffdd8127ad07f2aed2d340455e0ded999c3d26cd7a71e451f58c",
		"callbacks.EditorInsert":       "2930d2389dcaff226a209ec7a0be9e55bfc84ae21da9187b3762436e70629eb8",
		"callbacks.EditorReplace":      "ee207559fb3baada77d4862aad3211d4e0362b45a872ccafcb46079419c27993",
		"callbacks.SetEditorSelection": "963bbb0360487202f5402053261774f967222c9b718c55e7f8ddd3423d819b22",
		"Window.updateState":           "7749d5cbbac555bbd3cf33ae30480a7fd8024cf70b7e2cd406c13d51d337e17e",
	},
}

// gioAppDir is the directory of the gioui.org/app this binary was built
// from.
func gioAppDir(t *testing.T) string {
	t.Helper()
	file, _ := runtime.FuncForPC(reflect.ValueOf(app.NewContext).Pointer()).FileLine(0)
	if _, err := os.Stat(file); err != nil {
		t.Skipf("Gio's source is not on this machine (%v): the model cannot be compared with it", err)
	}
	return filepath.Dir(file)
}

// declSources returns the source text of every top-level declaration of a
// Go file, without doc comments, by name ("T", "f", "T.method").
func declSources(t *testing.T, file string) map[string]string {
	t.Helper()
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	text := func(n ast.Node) string {
		return string(src[fset.Position(n.Pos()).Offset:fset.Position(n.End()).Offset])
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			name := d.Name.Name
			if d.Recv != nil && len(d.Recv.List) == 1 {
				rt := d.Recv.List[0].Type
				if st, ok := rt.(*ast.StarExpr); ok {
					rt = st.X
				}
				if id, ok := rt.(*ast.Ident); ok {
					name = id.Name + "." + name
				}
			}
			start := fset.Position(d.Type.Pos()).Offset
			out[name] = string(src[start:fset.Position(d.End()).Offset])
		case *ast.GenDecl:
			for _, sp := range d.Specs {
				if ts, ok := sp.(*ast.TypeSpec); ok {
					out[ts.Name.Name] = text(ts)
				}
			}
		}
	}
	return out
}

// The model of the platform is Gio's code, or is known to be read from
// exactly the code this module builds against.
func TestGioIsWhatTheModelWasReadFrom(t *testing.T) {
	dir := gioAppDir(t)
	theirs := declSources(t, filepath.Join(dir, "ime.go"))
	ours := declSources(t, "gio_ime_copy_test.go")
	for _, name := range gioCopied {
		if theirs[name] == "" {
			t.Errorf("Gio's app/ime.go has no %s any more", name)
		} else if theirs[name] != ours[name] {
			t.Errorf("%s in gio_ime_copy_test.go is not Gio's:\n--- Gio\n%s\n--- copy\n%s", name, theirs[name], ours[name])
		}
	}
	for file, pins := range gioPins {
		decls := declSources(t, filepath.Join(dir, file))
		for name, want := range pins {
			src, ok := decls[name]
			if !ok {
				t.Errorf("Gio's app/%s has no %s any more: the transcription in ime_gio_test.go is of something that is gone", file, name)
				continue
			}
			if got := fmt.Sprintf("%x", sha256.Sum256([]byte(src))); got != want {
				t.Errorf("Gio's %s in app/%s changed (sha256 %s): read it again, bring the transcription in ime_gio_test.go in line, then update the pin", name, file, got)
			}
		}
	}
}

// ---------------------------------------------------------------- the rig

// imeRig is an editor behind this package's frame code, a Gio router and
// the model of Gio's macOS window.
type imeRig struct {
	t   *testing.T
	ed  *view.Editor
	s   *surface
	w   *macWindow
	ops op.Ops
	buf bytes.Buffer
	now time.Time
}

var rigSize = image.Pt(800, 600)

// newIMERig opens text with carets at the given columns of consecutive
// lines; the main cursor is the last one if mainLast, else the first.
func newIMERig(t *testing.T, text string, col, cursors int, mainLast bool) *imeRig {
	t.Helper()
	g := &imeRig{t: t, now: time.Unix(1_700_000_000, 0)}
	g.ed = view.NewEditor(view.NewDocument(text, buffer.Options{}), testFont)
	g.w = &macWindow{queue: new(input.Router)}
	g.w.imeState.compose = key.Range{Start: -1, End: -1} // as app.Window does when it is made
	g.s = &surface{client: g.ed, renderer: newRenderer(false)}
	g.frame()
	g.frame() // focused now
	// the cursors: a caret, then carets on the lines below or above
	lines := strings.Split(text, "\n")
	first, cmd := 0, "select.addCursorBelow"
	if !mainLast {
		first, cmd = cursors-1, "select.addCursorAbove"
	}
	at := col
	for _, l := range lines[:first] {
		at += utf8.RuneCountInString(l) + 1
	}
	g.ed.SetSelection(at, at)
	g.frame()
	for i := 1; i < cursors; i++ {
		if _, err := g.ed.Exec(nopHost{}, cmd, view.Args{}); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(g.ed.Selections().Ranges()); n != cursors {
		t.Fatalf("%d cursors set up, want %d", n, cursors)
	}
	g.frame()
	g.s.trace = &imeTrace{w: &g.buf} // recorded from here on
	g.frame()                        // an idle frame: the report the platform starts from
	return g
}

// frame is one frame as the window runs it: this package's build, then
// what Gio does with the frame's commands (Window.processFrame).
func (g *imeRig) frame() {
	g.now = g.now.Add(16 * time.Millisecond)
	g.ops.Reset()
	gtx := layout.Context{
		Ops: &g.ops, Now: g.now, Source: g.w.queue.Source(),
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(rigSize),
	}
	g.s.build(gtx, g.now, rigSize)
	g.w.queue.Frame(&g.ops)
	g.w.updateState()
}

// The input method's calls, each followed by a frame (a key press is drawn
// before the next arrives) unless the name says otherwise.
func (g *imeRig) key(s string)     { g.w.insertText(s, noRange); g.frame() }
func (g *imeRig) compose(s string) { g.w.setMarkedText(s, noRange, noRange); g.frame() }
func (g *imeRig) commit(s string)  { g.w.insertText(s, noRange); g.frame() }

// accent is the press-and-hold popup: the letter typed last is replaced.
func (g *imeRig) accent(s string) {
	st := g.w.EditorState()
	at := st.UTF16Index(min(st.Selection.Start, st.Selection.End))
	g.w.insertText(s, nsRange{location: at - 1, length: 1})
	g.frame()
}

// ---------------------------------------------------------------- the scenarios

type imeScenario struct {
	name     string
	text     string
	col      int
	cursors  int
	mainLast bool
	run      func(g *imeRig)
	want     string // the text afterwards
	undo     string // the text after one undo; "": not asked
}

var imeScenarios = []imeScenario{
	{name: "type-one-cursor", text: "aa\nbb\ncc\n", col: 2, cursors: 1, mainLast: true,
		run: func(g *imeRig) { g.key("x"); g.key("y") }, want: "aaxy\nbb\ncc\n"},
	{name: "type-three-cursors-main-last", text: "aa\nbb\ncc\n", col: 2, cursors: 3, mainLast: true,
		run: func(g *imeRig) { g.key("x"); g.key("y") }, want: "aaxy\nbbxy\nccxy\n"},
	{name: "type-three-cursors-main-first", text: "aa\nbb\ncc\n", col: 2, cursors: 3,
		run: func(g *imeRig) { g.key("x"); g.key("y") }, want: "aaxy\nbbxy\nccxy\n"},
	{name: "type-two-keys-in-one-frame", text: "aa\nbb\ncc\n", col: 2, cursors: 3, mainLast: true,
		run: func(g *imeRig) {
			g.w.insertText("x", noRange)
			g.w.insertText("y", noRange)
			g.frame()
		}, want: "aaxy\nbbxy\nccxy\n"},
	{name: "compose-one-cursor", text: "aa\nbb\ncc\n", col: 2, cursors: 1, mainLast: true,
		run:  func(g *imeRig) { g.compose("k"); g.compose("か"); g.compose("漢"); g.commit("漢字") },
		want: "aa漢字\nbb\ncc\n", undo: "aa\nbb\ncc\n"},
	{name: "compose-three-cursors-main-last", text: "aa\nbb\ncc\n", col: 2, cursors: 3, mainLast: true,
		run:  func(g *imeRig) { g.compose("k"); g.compose("か"); g.compose("漢"); g.commit("漢字") },
		want: "aa漢字\nbb漢字\ncc漢字\n", undo: "aa\nbb\ncc\n"},
	{name: "compose-three-cursors-main-first", text: "aa\nbb\ncc\n", col: 2, cursors: 3,
		run:  func(g *imeRig) { g.compose("k"); g.compose("か"); g.compose("漢"); g.commit("漢字") },
		want: "aa漢字\nbb漢字\ncc漢字\n", undo: "aa\nbb\ncc\n"},
	{name: "compose-then-type-on", text: "aa\nbb\ncc\n", col: 2, cursors: 3, mainLast: true,
		// the commit and the next composition's first key in one frame, as
		// when a key both confirms the candidate and starts the next word
		run: func(g *imeRig) {
			g.compose("k")
			g.compose("か")
			g.w.insertText("か", noRange)
			g.w.setMarkedText("k", noRange, noRange)
			g.frame()
			g.compose("き")
			g.commit("き")
		}, want: "aaかき\nbbかき\nccかき\n"},
	{name: "cancel-three-cursors", text: "aa\nbb\ncc\n", col: 2, cursors: 3, mainLast: true,
		run:  func(g *imeRig) { g.compose("k"); g.compose("か"); g.compose("") },
		want: "aa\nbb\ncc\n"},
	{name: "unmark-three-cursors", text: "aa\nbb\ncc\n", col: 2, cursors: 3, mainLast: true,
		// the input method ends the composition and leaves its text
		run:  func(g *imeRig) { g.compose("k"); g.compose("か"); g.w.unmarkText(); g.frame() },
		want: "aaか\nbbか\nccか\n"},
	{name: "accent-popup-one-cursor", text: "aa\nbb\ncc\n", col: 2, cursors: 1, mainLast: true,
		run: func(g *imeRig) { g.key("e"); g.frame(); g.accent("é") }, want: "aaé\nbb\ncc\n"},
	{name: "accent-popup-three-cursors", text: "aa\nbb\ncc\n", col: 2, cursors: 3, mainLast: true,
		run: func(g *imeRig) { g.key("e"); g.frame(); g.accent("é"); g.key("f") }, want: "aaéf\nbbéf\nccéf\n"},
	{name: "dead-key-three-cursors", text: "aa\nbb\ncc\n", col: 2, cursors: 3,
		// option-e then e: the accent is marked text, the letter commits it
		run: func(g *imeRig) { g.compose("´"); g.commit("é") }, want: "aaé\nbbé\nccé\n"},
	{name: "compose-emoji-before-main", text: "😀a\n😀b\n😀c\n", col: 2, cursors: 3, mainLast: true,
		// text outside the basic plane before the cursors: Gio's UTF-16
		// conversions and the editor's runes must agree
		run:  func(g *imeRig) { g.compose("k"); g.compose("か"); g.commit("か") },
		want: "😀aか\n😀bか\n😀cか\n"},
}

const imeTraceDir = "../../view/testdata/imetrace"

// TestIMETraces runs every scenario against the editor through Gio's own
// state machine, checks the outcome, and checks that the trace of the
// port's calls is the one recorded in view/testdata/imetrace, which the
// editor's own tests replay. DT_UPDATE_TRACES=1 records them again.
func TestIMETraces(t *testing.T) {
	for _, sc := range imeScenarios {
		t.Run(sc.name, func(t *testing.T) {
			g := newIMERig(t, sc.text, sc.col, sc.cursors, sc.mainLast)
			sel := g.ed.Selections()
			var hdr strings.Builder
			fmt.Fprintf(&hdr, "# kaagaz input-method trace %q; format: backend/giosurface/imetrace.go.\n", sc.name)
			hdr.WriteString("# Recorded by backend/giosurface TestIMETraces (DT_UPDATE_TRACES=1 records again) from this\n")
			hdr.WriteString("# package's frame code on Gio v0.10.3's input.Router and editor state, with Gio's macOS entry\n")
			hdr.WriteString("# points transcribed and pinned (ime_gio_test.go). Not recorded from a keyboard.\n")
			fmt.Fprintf(&hdr, "doc %s\ncursors", strconv.Quote(sc.text))
			for _, r := range sel.Ranges() {
				fmt.Fprintf(&hdr, " %d", r.Head)
			}
			fmt.Fprintf(&hdr, "\nmain %d\n", sel.MainIndex())
			g.buf.Reset()
			g.frame()
			sc.run(g)
			g.frame()
			if got := g.ed.Text(); got != sc.want {
				t.Errorf("text %q, want %q", got, sc.want)
			}
			if n := len(g.ed.Selections().Ranges()); n != sc.cursors {
				t.Errorf("%d cursors afterwards, want %d", n, sc.cursors)
			}
			if g.w.discards != 0 {
				t.Errorf("Gio discarded a composition %d times: what the editor reported contradicted what Gio believed", g.w.discards)
			}
			trace := hdr.String() + g.buf.String() + fmt.Sprintf("want %s\nwantcursors %d\n", strconv.Quote(sc.want), sc.cursors)
			if sc.undo != "" {
				if _, err := g.ed.Exec(nopHost{}, "edit.undo", view.Args{}); err != nil {
					t.Fatal(err)
				}
				if got := g.ed.Text(); got != sc.undo {
					t.Errorf("after one undo %q, want %q", got, sc.undo)
				}
				trace += fmt.Sprintf("undo %s\n", strconv.Quote(sc.undo))
			}
			file := filepath.Join(imeTraceDir, sc.name+".trace")
			if os.Getenv("DT_UPDATE_TRACES") != "" {
				if t.Failed() {
					t.Fatal("not recorded: the scenario fails")
				}
				if err := os.MkdirAll(imeTraceDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(trace), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			old, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("no recorded trace (%v); record with DT_UPDATE_TRACES=1", err)
			}
			if string(old) != trace {
				t.Errorf("the calls made now are not the recorded trace %s; if the change is meant, record again with DT_UPDATE_TRACES=1.\n--- now\n%s", file, trace)
			}
		})
	}
	// no stale files
	if os.Getenv("DT_UPDATE_TRACES") == "" {
		files, _ := filepath.Glob(filepath.Join(imeTraceDir, "*.trace"))
		for _, f := range files {
			name := strings.TrimSuffix(filepath.Base(f), ".trace")
			found := strings.HasPrefix(name, "real-") // recorded from a window by hand
			for _, sc := range imeScenarios {
				found = found || sc.name == name
			}
			if !found {
				t.Errorf("%s is no scenario's trace", f)
			}
		}
	}
}

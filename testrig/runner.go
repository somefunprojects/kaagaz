package testrig

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Options of a run.
type Options struct {
	// Update rewrites the expected frames ("frame-is") from what the run
	// paints instead of comparing.
	Update bool
	// WaitFor bounds every "wait" (default 20 s): background work (a save,
	// the review's reload, the stand-in agent) runs on real goroutines.
	WaitFor time.Duration

	// The loop gate (loopgate_test.go) plays a scenario against a real
	// agent; these three are its hooks. A plain scenario sets none.
	//
	// Root, if set, is the working tree "loop" opens in place of a
	// scratch workspace written from the scenario's file sections (which
	// it must then not have): a scratch copy of a repository.
	Root string
	// Agent, if set, is the way to the agent in place of the stand-in
	// agent, made for every open of the loop ("loop", "restart") on its
	// working tree. done is called once that loop is closed.
	Agent func(root string) (p agentport.Port, done func(), err error)
	// Step, if set, is called after every line has held, with the probes
	// of the expectations ("review", "item-states", ...) to read state.
	Step func(l Line, probe func(name string, args ...string) (string, error))
	// Marks, if set, makes the review marks' store of every open of the
	// loop ("loop", "restart") from the path of its marks file (under the
	// scenario's state directory): a test that counts the store's reads
	// and writes wraps reviewdoc.NewFileStore(path).
	Marks func(path string) reviewdoc.Store
}

// Font is the font every scenario paints with. Its size makes the editor's
// rows 21 px tall (size*1.5): one cell of the text surface.
var Font = port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}

const cellW, cellH = 8, 21

// Palette is the legend's palette for the theme a scenario starts in
// (note 14's dark one, in Font).
func Palette() textsurface.Palette {
	return PaletteFor(view.Theme{Code: Font})
}

// PaletteFor is the legend's palette for a theme: the workspace's colours
// by role, and the families text is expected in (the code face's and the
// interface's).
func PaletteFor(t view.Theme) textsurface.Palette {
	t = t.Resolve()
	return textsurface.PaletteOf(ui.ColorNames(t), t.Code.Family, t.Interface.Family)
}

type run struct {
	t    testing.TB
	sc   *Scenario
	o    Options
	dir  string
	cols int
	rows int

	sf   *textsurface.Surface
	ed   *view.Editor // the editor target, or the loop's file editor
	doc  *view.Document
	loop *ui.Loop
	wrap bool

	lastOpen string
	tabMarks bool // the loop's Config.TabMarks (the "tab-marks" line)
	quit     bool // the close prompt asked the program to end (LoopOptions.Quit)
	redact   []*regexp.Regexp

	// clock is the scenario's time, every frame's: only "tick" moves it, so
	// what a frame shows never hangs on how long the steps before it took
	// (a note's 6 s, the caret's blink, which the view and ui time by the
	// frame clock alone: h6; carets are solid besides, SolidCaret).
	clock time.Time

	agentDone func()   // Options.Agent's done for the open loop
	acp       *acpRig  // the fake ACP agent behind ui/agentproc ("acp", acp.go)
	ctl       *control // the control socket on the open loop (control.go)
	ctlErr    string   // the error answer of the last "control try" ("" none)
	def       *fakeDef // the lookups behind go to the definition ("lookup", lookup.go)

	rigSaid bool // rig review self-check: said once (zz_rigreview_selfcheck.go)

	// asked: before the last frame was built, the client had asked for one
	// (an Invalidate, or a wake from off the frame path)
	asked bool
	// btn: the editor target has the comment button; commented is the
	// range it last asked to comment on, as the "sel" probe writes one
	btn       bool
	commented string

	// the theme verb (theme.go): the theme set, whether one was, the
	// legend's palette for it, and what its check reported
	theme       view.Theme
	themed      bool
	pal         *textsurface.Palette
	themeIssues []view.ContrastIssue
	roleSaid    bool

	gate *readGate // the loop's store: hold-read, release-read (readgate.go)
}

// Run plays the scenario at path. It fails t at the first line that does
// not hold, with the line, what was expected, what was there, and the
// frame at that moment.
func Run(t testing.TB, path string, o Options) {
	t.Helper()
	sc, err := Parse(path)
	if err != nil {
		t.Fatal(err)
	}
	RunScenario(t, sc, o)
}

// RunScenario plays a parsed scenario.
func RunScenario(t testing.TB, sc *Scenario, o Options) {
	t.Helper()
	if o.WaitFor == 0 {
		o.WaitFor = 20 * time.Second
	}
	if err := lint(sc); err != nil {
		t.Fatalf("%s: %v", sc.Path, err)
	}
	r := &run{t: t, sc: sc, o: o, dir: t.TempDir(), cols: 100, rows: 30, clock: time.Now(), gate: newReadGate()}
	defer r.close()
	for _, l := range sc.Lines {
		err := r.do(l)
		if err == nil && r.quit { // the close prompt answered (R85a): the program ends, as Quit does
			err = r.restart()
		}
		if err != nil {
			frame := ""
			if r.sf != nil {
				frame = "\nframe:\n" + r.dump()
			}
			t.Fatalf("%s:%d: %s\n%v%s", sc.Path, l.N, l.Raw, err, frame)
		}
		if o.Step != nil {
			o.Step(l, func(name string, args ...string) (string, error) { return r.probe(name, args) })
		}
	}
}

func (r *run) close() {
	r.selfCheckClose() // rig review self-check (zz_rigreview_selfcheck.go)
	defer r.closeACP()
	if r.loop != nil {
		if err := r.closeLoop(); err != nil {
			r.t.Errorf("closing the loop: %v", err)
		}
		return
	}
	if r.ed != nil && r.doc != nil {
		r.doc.WaitSave()
		r.ed.Close()
		r.doc.Close()
	}
}

func (r *run) now() time.Time { return r.clock }

func (r *run) frame() {
	r.asked = r.sf.Dirty() // what the step's events asked for (the "asked" probe)
	r.sf.Frame(r.now())
	r.selfCheckFrame() // rig review self-check (zz_rigreview_selfcheck.go)
	r.checkRoles()     // every colour painted is a role of the theme in use (theme.go)
}

func (r *run) client() port.Client {
	if r.loop != nil {
		return r.loop.W
	}
	return r.ed
}

// files writes the sections that name files (not "@name" texts) under dir.
func (r *run) files(dir string) (map[string]string, error) {
	files := map[string]string{}
	for _, name := range r.sc.Order {
		if strings.HasPrefix(name, "@") {
			continue
		}
		if _, err := inside(dir, name); err != nil {
			return nil, err
		}
		files[name] = r.sc.Sections[name]
	}
	return files, nil
}

func (r *run) text(name string) (string, error) {
	if !strings.HasPrefix(name, "@") {
		return name, nil
	}
	s, ok := r.sc.Sections[name]
	if !ok {
		return "", fmt.Errorf("no section -- %s --", name)
	}
	return s, nil
}

func want(n int, args []string, usage string) error {
	if len(args) != n {
		return fmt.Errorf("usage: %s", usage)
	}
	return nil
}

func (r *run) needOpen() error {
	if r.sf == nil {
		return errors.New("nothing is open: start with \"editor FILE\" or \"loop [FILE]\"")
	}
	return nil
}

func (r *run) do(l Line) error {
	cmd, args := l.Words[0], l.Words[1:]
	if r.loop != nil && r.sf != nil {
		// reads land before every step (readgate.go): the mb-fold flake's class
		if err := r.settled(); err != nil {
			return err
		}
	}
	switch cmd {
	case "size":
		if err := want(2, args, "size COLS ROWS"); err != nil {
			return err
		}
		c, err1 := strconv.Atoi(args[0])
		rw, err2 := strconv.Atoi(args[1])
		if err1 != nil || err2 != nil || c < 10 || rw < 4 {
			return errors.New("size takes two numbers, at least 10 and 4")
		}
		r.cols, r.rows = c, rw
		if r.sf != nil {
			r.sf.Resize(c, rw)
			r.frame()
		}
		return nil
	case "wrap":
		r.wrap = true
		return nil
	case "tab-marks": // the loop draws every tab (ui.Config.TabMarks, R123); before loop
		r.tabMarks = true
		return nil
	case "comment-button":
		// the editor target has the comment button (R47.7); what it asks to
		// comment on is the "commented" probe
		if err := want(0, args, "comment-button (before editor)"); err != nil {
			return err
		}
		r.btn = true
		return nil
	case "numbered":
		// numbered FILE N: a file of N lines "line 1" .. "line N", before open
		if err := want(2, args, "numbered FILE N"); err != nil {
			return err
		}
		k, err := strconv.Atoi(args[1])
		if err != nil || k < 0 {
			return fmt.Errorf("bad count %q", args[1])
		}
		var b strings.Builder
		for i := 1; i <= k; i++ {
			fmt.Fprintf(&b, "line %d\n", i)
		}
		r.sc.Sections[args[0]] = b.String()
		r.sc.Order = append(r.sc.Order, args[0])
		return nil
	case "editor":
		return r.openEditor(args)
	case "loop":
		return r.openLoop(args)
	case "acp", "question-wait", "acp-release":
		return r.acpCmd(cmd, args)
	case "generated":
		return r.generated(args)
	case "hold-read", "release-read":
		return r.readCmd(cmd, args)
	case "lookup":
		return r.lookupCmd(args)
	case "redact":
		// redact REGEXP: what it matches in a frame (ids, clock times) is
		// written as as many '*' as it has characters, before comparing
		if err := want(1, args, "redact REGEXP"); err != nil {
			return err
		}
		re, err := regexp.Compile(args[0])
		if err != nil {
			return err
		}
		r.redact = append(r.redact, re)
		return nil
	}
	if err := r.needOpen(); err != nil {
		return err
	}
	switch cmd {
	case "type":
		if err := want(1, args, "type TEXT"); err != nil {
			return err
		}
		t, err := r.text(args[0])
		if err != nil {
			return err
		}
		r.sf.Type(t)
		r.frame() // the keys are let go after the frame that took them, as a keyboard's are
		for _, c := range t {
			r.sf.Send(port.KeyRelease{Key: port.KeyRune, Rune: unicode.ToUpper(c)})
		}
	case "key":
		if len(args) < 1 {
			return errors.New("usage: key CHORD [CHORD...] [xN]")
		}
		n := 1
		if last := args[len(args)-1]; strings.HasPrefix(last, "x") {
			if k, err := strconv.Atoi(last[1:]); err == nil {
				n, args = k, args[:len(args)-1]
			}
		}
		var sts []port.Stroke
		for _, a := range args {
			st, err := parseChord(a)
			if err != nil {
				return err
			}
			sts = append(sts, st)
		}
		for range n {
			for _, st := range sts {
				r.sf.Send(st)
				r.sf.Send(port.KeyRelease{Key: st.Key, Rune: st.Rune}) // a tap: pressed and let go
			}
		}
	case "goto", "select":
		if err := want(1, args, cmd+" NEEDLE"); err != nil {
			return err
		}
		needle, err := r.text(args[0])
		if err != nil {
			return err
		}
		if err := r.goTo(needle, cmd == "select"); err != nil {
			return err
		}
	case "click", "move", "release":
		return r.pointer(cmd, args)
	case "leave":
		if err := want(0, args, "leave (the pointer leaves the view)"); err != nil {
			return err
		}
		r.sf.Send(port.PointerEvent{Kind: port.PointerLeave})
	case "button":
		return r.button(args)
	case "mark", "tray", "box", "code-goto", "code-mark", "code-removed", "code-action":
		return r.reviewCmd(cmd, args)
	case "mb-open", "mb-many", "mb-close", "mb-goto", "mb-reveal", "mb-note", "close", "mb-button", "mb-mark", "mb-head", "mb-head-double", "mb-edge":
		return r.mbCmd(cmd, args)
	case "drag":
		return r.drag(args)
	case "wheel":
		if err := want(2, args, "wheel POS ROWS (positive: the content moves up)"); err != nil {
			return err
		}
		p, err := r.pos(args[0])
		if err != nil {
			return err
		}
		dy, err := strconv.ParseFloat(args[1], 32)
		if err != nil {
			return err
		}
		r.sf.Send(port.ScrollEvent{Pos: p, Delta: port.Point{Y: float32(dy) * cellH}})
	case "paste":
		if err := want(1, args, "paste TEXT (puts TEXT on the clipboard, then cmd-V)"); err != nil {
			return err
		}
		t, err := r.text(args[0])
		if err != nil {
			return err
		}
		r.sf.SetClipboard(t)
		r.sf.Send(port.Stroke{Key: port.KeyRune, Rune: 'V', Mods: port.ModCmd})
		r.frame() // the paste is answered before the next frame
	case "agent":
		return r.agent(args)
	case "control":
		return r.control(args)
	case "disk":
		return r.disk(args)
	case "tick":
		if err := want(1, args, "tick DURATION"); err != nil {
			return err
		}
		d, err := time.ParseDuration(args[0])
		if err != nil {
			return err
		}
		r.clock = r.clock.Add(d)
	case "keyboard":
		// the surface gets or loses the keyboard: the window's focus or,
		// embedded, the host's widget taking the keys and giving them back
		if len(args) != 1 || (args[0] != "on" && args[0] != "off") {
			return usage("keyboard on|off")
		}
		r.sf.Send(port.FocusEvent{Focused: args[0] == "on"})
	case "frame":
		n := 1
		if len(args) > 1 {
			return usage("frame [N]")
		}
		if len(args) == 1 {
			k, err := count(args[0])
			if err != nil {
				return err
			}
			n = k
		}
		for range n {
			r.frame()
		}
		return nil
	case "wait":
		return r.wait(args)
	case "expect":
		return r.expect(args)
	case "frame-is":
		return r.frameIs(args)
	case "discard":
		// a click on the close modal's "Discard all" (R95), as the last
		// frame painted it
		if r.loop == nil {
			return errors.New("discard: only in a loop")
		}
		p, ok := r.loop.W.ModalButton(1)
		if !ok {
			return fmt.Errorf("discard: no close modal on screen")
		}
		r.sf.Send(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
		r.sf.Send(port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	case "restart":
		// close the loop as the window's close does, open it again on the
		// same workspace and state. The close is the person's: with
		// unsaved edits nothing closes, the close modal asks (R95), and its
		// answer restarts (Quit)
		if r.loop == nil {
			return errors.New("restart: only in a loop")
		}
		if !r.loop.W.MayClose() {
			r.sf.Invalidate() // as giosurface does: the modal is shown
			break
		}
		return r.restart()
	case "dump":
		r.t.Logf("%s frame:\n%s", r.sc.Name, r.dump())
		return nil
	case "theme":
		// theme dark|light [compact] [ROLE=RRGGBB ...]: replace the theme
		// of the running editor or workspace, as a host does
		t, err := parseTheme(args)
		if err != nil {
			return err
		}
		r.theme, r.themed = t, true
		r.setTheme()
	default:
		return fmt.Errorf("unknown command %q (see testdata/scenarios/README.md)", cmd)
	}
	r.frame()
	return nil
}

func (r *run) openEditor(args []string) error {
	if r.sf != nil {
		return errors.New("already open")
	}
	if err := want(1, args, "editor FILE"); err != nil {
		return err
	}
	files, err := r.files(r.dir)
	if err != nil {
		return err
	}
	for name, body := range files {
		p := filepath.Join(r.dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			return err
		}
	}
	path, err := inside(r.dir, args[0])
	if err != nil {
		return err
	}
	doc, err := view.OpenDocument(context.Background(), filestore.Local{Poll: time.Hour}, path, buffer.Options{})
	if err != nil {
		return err
	}
	doc.Hist.SetSession(history.NewSession()) // scenarios run side by side
	r.doc = doc
	r.ed = view.NewEditor(doc, Font)
	th := r.ed.Theme
	th.SolidCaret = true // as the loop's (LoopOptions.SolidCaret)
	r.ed.SetTheme(th)
	r.ed.NoStats = true
	r.ed.Wrap = r.wrap
	if r.btn {
		r.ed.OnComment = func(_ port.Host, tv view.TextView, from, to int) {
			a, b := tv.Text.OffsetToPoint(from), tv.Text.OffsetToPoint(to)
			r.commented = fmt.Sprintf("%d:%d-%d:%d", a.Line+1, a.Col+1, b.Line+1, b.Col+1)
		}
	}
	r.sf = textsurface.New(r.ed, textsurface.Options{Cols: r.cols, Rows: r.rows, CellW: cellW, CellH: cellH, Palette: Palette()})
	r.frame()
	return nil
}

func (r *run) openLoop(args []string) error {
	if r.sf != nil {
		return errors.New("already open")
	}
	if len(args) > 1 {
		return errors.New("usage: loop [FILE]")
	}
	files, err := r.files(r.root())
	if err != nil {
		return err
	}
	if r.o.Root != "" {
		if len(files) > 0 {
			return errors.New("loop: the run names a working tree (Options.Root), so the scenario has no file sections")
		}
	} else {
		if len(files) == 0 {
			files = ui.ScratchFiles("")
		}
		if _, err := ui.NewScratchWorkspace(r.root(), files); err != nil {
			return err
		}
	}
	open := ui.Sample
	if len(args) == 1 {
		if _, err := inside(r.root(), args[0]); err != nil {
			return err
		}
		open = args[0]
	}
	return r.reopenLoop(open)
}

// restart closes the loop as the program's close does and opens it again
// on the same workspace and state.
func (r *run) restart() error {
	r.quit = false
	r.selfCheckClose() // panics of the loop being closed count too
	if err := r.closeLoop(); err != nil {
		return err
	}
	r.loop, r.sf = nil, nil
	return r.reopenLoop(r.lastOpen)
}

func (r *run) reopenLoop(open string) error {
	root := r.root()
	r.lastOpen = open
	lo := ui.LoopOptions{Root: root, StateDir: filepath.Join(r.dir, "state"), Open: open, Font: Font, ManualAgent: true, Store: r.gate, SolidCaret: true, TabMarks: r.tabMarks,
		Quit: func() { r.quit = true }}
	if r.o.Marks != nil {
		lo.Marks = r.o.Marks(filepath.Join(lo.StateDir, "marks.json"))
	}
	if r.o.Agent != nil {
		p, done, err := r.o.Agent(root)
		if err != nil {
			return fmt.Errorf("the agent: %w", err)
		}
		lo.Port, r.agentDone = p, done
	} else if r.acp != nil && r.acp.bin != "" {
		p, done, err := r.startACP(root)
		if err != nil {
			return fmt.Errorf("the agent: %w", err)
		}
		lo.Port, r.agentDone = p, done
	}
	if r.acp != nil {
		lo.QuestionWait = r.acp.wait
	}
	l, err := ui.OpenLoop(lo)
	if err != nil {
		if r.agentDone != nil {
			r.agentDone()
			r.agentDone = nil
		}
		return err
	}
	r.loop = l
	r.ed, r.doc = l.W.FileEditor(), l.W.Document()
	r.sf = textsurface.New(l.W, textsurface.Options{Cols: r.cols, Rows: r.rows, CellW: cellW, CellH: cellH, Palette: Palette()})
	if r.themed { // a restart: the host gives its theme again
		r.setTheme()
	}
	r.frame()
	return r.waitUntil(r.idle)
}

// root is the loop's working tree.
func (r *run) root() string {
	if r.o.Root != "" {
		return r.o.Root
	}
	return filepath.Join(r.dir, "ws")
}

// closeLoop closes the open loop, its control socket and its agent.
func (r *run) closeLoop() error {
	r.stopControl()
	err := r.loop.Close()
	if r.agentDone != nil {
		r.agentDone()
		r.agentDone = nil
	}
	return err
}

// target is the editor that has the keyboard: the loop's file editor, or
// the editor target.
func (r *run) target() *view.Editor {
	if r.loop != nil {
		return r.loop.W.FileEditor()
	}
	return r.ed
}

func (r *run) goTo(needle string, sel bool) error {
	if r.loop != nil {
		d := &ui.Driver{W: r.loop.W, H: r.sf}
		if sel {
			return d.Select(needle)
		}
		return d.GoTo(needle)
	}
	text := r.ed.Text()
	i := strings.Index(text, needle)
	if i < 0 {
		return fmt.Errorf("%q is not in the text", needle)
	}
	line := strings.Count(text[:i], "\n")
	col := utf8.RuneCountInString(text[strings.LastIndexByte(text[:i], '\n')+1 : i])
	r.sf.Send(port.Stroke{Key: port.KeyUp, Mods: port.ModCmd})
	for range line {
		r.sf.Send(port.Stroke{Key: port.KeyDown})
	}
	for range col {
		r.sf.Send(port.Stroke{Key: port.KeyRight})
	}
	if sel {
		for range utf8.RuneCountInString(needle) {
			r.sf.Send(port.Stroke{Key: port.KeyRight, Mods: port.ModShift})
		}
	}
	return nil
}

// pos reads "R:C" (a cell: row and column from 0, as the frame numbers
// them; the event lands a quarter into the cell, on its character's left
// half) or "@X,Y" (logical px).
func (r *run) pos(s string) (port.Point, error) {
	if strings.HasPrefix(s, "@") {
		xs, ys, ok := strings.Cut(s[1:], ",")
		x, err1 := strconv.ParseFloat(xs, 32)
		y, err2 := strconv.ParseFloat(ys, 32)
		if !ok || err1 != nil || err2 != nil {
			return port.Point{}, fmt.Errorf("bad point %q (want @X,Y)", s)
		}
		return port.Point{X: float32(x), Y: float32(y)}, nil
	}
	rs, cs, ok := strings.Cut(s, ":")
	row, err1 := strconv.Atoi(rs)
	col, err2 := strconv.Atoi(cs)
	if !ok || err1 != nil || err2 != nil {
		return port.Point{}, fmt.Errorf("bad cell %q (want ROW:COL)", s)
	}
	// a quarter into the cell: on its character's left half, so the caret
	// goes before that character
	return port.Point{X: (float32(col) + 0.25) * cellW, Y: (float32(row) + 0.5) * cellH}, nil
}

// pointer: click POS [xN] [MODS], move POS, release POS.
func (r *run) pointer(cmd string, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: %s POS ...", cmd)
	}
	p, err := r.pos(args[0])
	if err != nil {
		return err
	}
	clicks := 1
	var mods port.Mods
	for _, a := range args[1:] {
		if strings.HasPrefix(a, "x") {
			if clicks, err = strconv.Atoi(a[1:]); err != nil {
				return fmt.Errorf("bad count %q", a)
			}
			continue
		}
		if mods, err = parseMods(a); err != nil {
			return err
		}
	}
	switch cmd {
	case "move":
		r.sf.Send(port.PointerEvent{Kind: port.PointerMove, Pos: p, Mods: mods})
	case "release":
		r.sf.Send(port.PointerEvent{Kind: port.PointerRelease, Pos: p, Mods: mods})
	default:
		// a double click is the backend's count on the second press
		for k := 1; k <= clicks; k++ {
			r.sf.Send(port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: mods, Clicks: k},
				port.PointerEvent{Kind: port.PointerRelease, Pos: p, Mods: mods})
		}
	}
	r.frame()
	return nil
}

// drag FROM TO [MODS]: a press, drags in steps of one cell, a release.
func (r *run) drag(args []string) error {
	if len(args) < 2 {
		return errors.New("usage: drag FROM TO [MODS]")
	}
	a, err := r.pos(args[0])
	if err != nil {
		return err
	}
	b, err := r.pos(args[1])
	if err != nil {
		return err
	}
	var mods port.Mods
	if len(args) > 2 {
		if mods, err = parseMods(args[2]); err != nil {
			return err
		}
	}
	r.sf.Send(port.PointerEvent{Kind: port.PointerPress, Pos: a, Mods: mods, Clicks: 1})
	n := int(max(abs(b.X-a.X)/cellW, abs(b.Y-a.Y)/cellH)) + 1
	for i := 1; i <= n; i++ {
		f := float32(i) / float32(n)
		p := port.Point{X: a.X + (b.X-a.X)*f, Y: a.Y + (b.Y-a.Y)*f}
		r.sf.Send(port.PointerEvent{Kind: port.PointerDrag, Pos: p, Mods: mods})
		r.frame()
	}
	r.sf.Send(port.PointerEvent{Kind: port.PointerRelease, Pos: b, Mods: mods})
	r.frame()
	return nil
}

func abs(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

// agent run [N] | agent edit OLD NEW | agent poke
func (r *run) agent(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: agent run [N] | agent edit OLD NEW")
	}
	switch args[0] {
	case "run":
		if r.loop == nil {
			return errors.New("agent run: only in a loop")
		}
		if len(args) > 2 {
			return usage("agent run [N]")
		}
		want := -1
		if len(args) == 2 {
			k, err := strconv.Atoi(args[1])
			if err != nil || k < 0 {
				return usage("agent run [N], N a number from 0")
			}
			want = k
		}
		n := r.loop.RunAgent()
		if want >= 0 && want != n {
			return fmt.Errorf("the agent had %d prompts, want %d", n, want)
		}
	case "edit":
		if len(args) != 3 {
			return errors.New("usage: agent edit OLD NEW (the first OLD in the text becomes NEW, as the agent)")
		}
		old, err := r.text(args[1])
		if err != nil {
			return err
		}
		nw, err := r.text(args[2])
		if err != nil {
			return err
		}
		ed := r.target()
		i := strings.Index(ed.Text(), old)
		if i < 0 {
			return fmt.Errorf("%q is not in the text", old)
		}
		if _, err := ed.AgentReplace(i, i+len(old), nw); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown agent command %q", args[0])
	}
	r.frame()
	return nil
}

// disk write FILE TEXT | disk rm FILE: a change by another program. The
// open document looks at the disk at once (what a watch event does).
func (r *run) disk(args []string) error {
	if len(args) < 2 {
		return errors.New("usage: disk write FILE TEXT | disk rm FILE")
	}
	root := r.dir
	if r.loop != nil {
		root = r.root()
	}
	p, err := inside(root, args[1])
	if err != nil {
		return err
	}
	switch args[0] {
	case "write":
		if len(args) != 3 {
			return errors.New("usage: disk write FILE TEXT")
		}
		t, err := r.text(args[2])
		if err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(t), 0o644); err != nil {
			return err
		}
	case "rm":
		if err := os.Remove(p); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown disk command %q", args[0])
	}
	if r.doc != nil {
		r.doc.CheckDisk()
		if r.loop == nil && r.doc.CanMergeDisk() { // the editor target has no workspace poll to bring it in
			r.doc.MergeDisk(view.Agent)
		}
	}
	r.frame()
	return nil
}

func (r *run) waitUntil(cond func() bool) error {
	end := time.Now().Add(r.o.WaitFor)
	for {
		r.frame()
		if cond() {
			r.frame() // the frame before may have been painted before it held
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("still not so after %v", r.o.WaitFor)
		}
		time.Sleep(time.Millisecond)
	}
}

// wait idle | wait EXPECTATION: frames until it holds.
func (r *run) wait(args []string) error {
	if len(args) == 1 && args[0] == "idle" {
		return r.waitUntil(r.idle)
	}
	var last error
	err := r.waitUntil(func() bool {
		last = r.expect(args)
		var u usageError
		return last == nil || errors.As(last, &u)
	})
	if u := (usageError{}); errors.As(last, &u) {
		return last // a step that cannot hold: no frame makes it hold
	}
	if err != nil {
		return fmt.Errorf("%v: %v", err, last)
	}
	return nil
}

// idle: no work queued or in flight. In a loop that is the workspace's
// saves, merges, review reloads, sends and the outbox's calls and events
// (ui.Loop.Busy); for the editor target, a save.
func (r *run) idle() bool {
	if r.loop != nil {
		return !r.loop.Busy()
	}
	return !r.doc.Busy() // a save until its look at the file has ended, a merge
}

// reviewCmd runs the commands of gutter marks and the code view (loop
// only). Each finds its target as the last frame painted it and goes
// through the pointer path:
//
//	mark click|hover BODY    the gutter mark of the comment that says BODY
//	mark code-click BODY     its gutter mark in the review pane's code view
//	box click BODY           its text in its open box (file pane)
//	tray click BODY          its row in the tray
//	code-goto NEEDLE         caret to NEEDLE in a live excerpt; the review pane has the keys
//	code-mark N              press the mark control of the code view's N-th item
//	code-removed NEEDLE [MODS]  press the first removed row showing NEEDLE (its gutter)
func (r *run) reviewCmd(cmd string, args []string) error {
	if r.loop == nil {
		return fmt.Errorf("%s: only in a loop", cmd)
	}
	w := r.loop.W
	at := func(p port.Point) string { return fmt.Sprintf("@%g,%g", p.X, p.Y) }
	switch cmd {
	case "mark":
		if len(args) != 2 || (args[0] != "click" && args[0] != "hover" && args[0] != "code-click") {
			return errors.New("usage: mark click|hover|code-click BODY")
		}
		id, err := r.commentID(args[1])
		if err != nil {
			return err
		}
		if args[0] == "code-click" {
			p, ok := w.CodeMarkOf(id)
			if !ok {
				return fmt.Errorf("the comment %q has no gutter mark in view in the code view", args[1])
			}
			return r.pointer("click", []string{at(p)})
		}
		p, ok := w.MarkPoint(id)
		if !ok {
			return fmt.Errorf("the comment %q has no gutter mark in view", args[1])
		}
		if args[0] == "hover" {
			return r.pointer("move", []string{at(p)})
		}
		return r.pointer("click", []string{at(p)})
	case "box":
		if len(args) != 2 || args[0] != "click" {
			return errors.New("usage: box click BODY")
		}
		id, err := r.commentID(args[1])
		if err != nil {
			return err
		}
		p, ok := w.BoxPoint(id)
		if !ok {
			return fmt.Errorf("the comment %q has no open box in view", args[1])
		}
		return r.pointer("click", []string{at(p)})
	case "tray":
		if len(args) != 2 || args[0] != "click" {
			return errors.New("usage: tray click BODY")
		}
		id, err := r.commentID(args[1])
		if err != nil {
			return err
		}
		ids, pts, _ := w.TrayRows()
		for i := range ids {
			if ids[i] == id {
				return r.pointer("click", []string{at(pts[i])})
			}
		}
		return fmt.Errorf("the tray does not list %q", args[1])
	case "code-goto":
		if len(args) != 1 {
			return errors.New("usage: code-goto NEEDLE")
		}
		needle, err := r.text(args[0])
		if err != nil {
			return err
		}
		if err := w.CodeGoTo(r.sf, needle); err != nil {
			return err
		}
	case "code-removed":
		if len(args) < 1 || len(args) > 2 {
			return errors.New("usage: code-removed NEEDLE [MODS]")
		}
		needle, err := r.text(args[0])
		if err != nil {
			return err
		}
		p, ok := w.CodeRemovedPoint(needle)
		if !ok {
			return fmt.Errorf("no removed row showing %q is in view in the code view", needle)
		}
		return r.pointer("click", append([]string{at(p)}, args[1:]...))
	case "code-action":
		// a header control of item N (its head, notes or file header), as
		// painted, through the pointer path: markGroup, markFile, markTag:,
		// markLane: (ruling R55)
		if len(args) != 2 {
			return errors.New("usage: code-action N ACTION")
		}
		k, err := strconv.Atoi(args[0])
		if err != nil {
			return errors.New("usage: code-action N ACTION")
		}
		p, ok := w.CodeActionPoint(k, args[1])
		if !ok && w.CodeReveal(k) == nil {
			r.frame() // the item to the top: its controls in view
			p, ok = w.CodeActionPoint(k, args[1])
		}
		if !ok {
			return fmt.Errorf("no control %q of item %d is in view", args[1], k)
		}
		return r.pointer("click", []string{at(p)})
	case "code-mark":
		k, err := strconv.Atoi(strings.Join(args, " "))
		if err != nil {
			return errors.New("usage: code-mark N")
		}
		if err := w.CodeReveal(k); err != nil {
			return err
		}
		r.frame()
		p, ok := w.CodeMarkPoint(k)
		if !ok {
			return fmt.Errorf("item %d's mark control is not in view", k)
		}
		return r.pointer("click", []string{at(p)})
	}
	r.frame()
	return nil
}

// button click | button drag POS: the comment button of the file pane (or of
// the editor target), as the last frame painted it (R47.7), through the
// pointer path. drag presses on it, drags cell by cell to POS and releases.
func (r *run) button(args []string) error {
	if len(args) < 1 || (args[0] != "click" && args[0] != "drag") || (args[0] == "click") != (len(args) == 1) || len(args) > 2 {
		return usage("button click | button drag POS")
	}
	var p port.Point
	var ok bool
	if r.loop != nil {
		_, p, _, ok = r.loop.W.CommentButton()
	} else {
		_, p, _, ok = r.ed.CommentButton()
	}
	if !ok {
		return errors.New("no comment button in the last frame")
	}
	at := fmt.Sprintf("@%g,%g", p.X, p.Y)
	if args[0] == "click" {
		return r.pointer("click", []string{at})
	}
	return r.drag([]string{at, args[1]})
}

package giosurface

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// h7 review: the last review of the input-method sync (design 18). Timing.
//
// The editor behind this package's frame code, Gio's own router and the
// transcribed macOS entry points (imeRig), driven at random: the input
// method's calls, frames or none between them, an agent's edits put into
// the buffer between frames (the editor hears of them only when it next
// syncs, as from another goroutine), and the person's keys and presses
// queued in Gio's router among the input method's events.
//
// What must hold after every frame (the promise of the brief):
//
//	base      the text with every input-method rune taken out is the text
//	          only the agent changed: nothing of the person's or the
//	          agent's is deleted, moved or duplicated;
//	one       of one composition, at most one of the texts the input method
//	          gave it is in the text (with several cursors, also what its
//	          first keystroke typed at the others);
//	count     and no rune of it more often than there were cursors;
//	whole     and whole (unless the agent or the person cut into it);
//	place     and only between the runes its cursors stood between when it
//	          began;
//	vanish    a composition the agent's edit cut into while it was open is
//	          gone, and stays gone, whatever is sent for it afterwards;
//	truth     with no composition open on either side, after a frame that
//	          brought nothing, Gio's selection is the editor's.

const (
	fzIME   = 0x4E00 // input-method runes: fresh ones for every call
	fzAgent = 0x0400 // the agent's: fresh ones for every edit
)

func fzIsIME(r rune) bool { return r >= fzIME && r < fzIME+0x4000 }

type fzGap [2]rune // the runes of the base text a place lies between; 0: an end

type fzGen struct {
	text string
	cut  bool // the agent or the person cut into it
}

type fzComp struct {
	gens    []*fzGen
	gaps    map[fzGap]bool
	cursors int
	vanish  bool
}

type fz struct {
	g         *imeRig
	rnd       *rand.Rand
	base      string
	nIME      rune
	nAgent    rune
	comps     []*fzComp
	cur       *fzComp // the composition the input method has open
	last      *fzComp // the one begun last, the person not having moved since
	presses   int
	ws        bool
	slotKey   bool // a key that opens a box is queued
	pressed   bool // a press is queued
	now       map[fzGap]bool
	nowIn     []*fzGen // texts a cursor stands inside
	cursors   int
	moved     bool   // the person's move is queued: nothing new begins before a frame
	quiet     bool   // nothing queued or put in since the last frame
	edComp    bool   // the editor had a composition open at the last frame
	still     bool   // the last frame brought nothing, and Gio composed nothing before it
	broke     string // the first broken promise
	brokeText string
	log       []string
	gapSets   []map[fzGap]bool
}

func (f *fz) logf(format string, a ...any) { f.log = append(f.log, fmt.Sprintf(format, a...)) }

func (f *fz) head() string { return f.g.ed.Doc.Buf.Snapshot().Text().String() }

func fzStrip(s string) string {
	var b strings.Builder
	for _, r := range s {
		if !fzIsIME(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// gapAt is the gap of base that rune index i of text lies in.
func fzGapAt(text []rune, i int) fzGap {
	var g fzGap
	for j := i - 1; j >= 0; j-- {
		if !fzIsIME(text[j]) {
			g[0] = text[j]
			break
		}
	}
	for j := i; j < len(text); j++ {
		if !fzIsIME(text[j]) {
			g[1] = text[j]
			break
		}
	}
	return g
}

func (f *fz) fresh(n int) string {
	var b strings.Builder
	for range n {
		b.WriteRune(fzIME + f.nIME)
		f.nIME++
	}
	return b.String()
}

func (f *fz) genOf(r rune) (*fzComp, *fzGen) {
	for _, c := range f.comps {
		for _, g := range c.gens {
			if strings.ContainsRune(g.text, r) {
				return c, g
			}
		}
	}
	return nil, nil
}

// peek reads the editor right after a frame, when reading changes nothing.
func (f *fz) peek() {
	text := []rune(f.g.ed.Text())
	full := string(text)
	sel := f.g.ed.Selections()
	f.now = map[fzGap]bool{}
	f.nowIn = nil
	f.gapSets = append(f.gapSets, f.now)
	f.cursors = len(sel.Ranges())
	for _, r := range sel.Ranges() {
		for _, off := range []int{r.From(), r.To()} {
			i := utf8.RuneCountInString(full[:off])
			f.now[fzGapAt(text, i)] = true
			if i > 0 && i < len(text) && fzIsIME(text[i-1]) && fzIsIME(text[i]) {
				if _, g := f.genOf(text[i-1]); g != nil {
					if _, g2 := f.genOf(text[i]); g2 == g {
						f.nowIn = append(f.nowIn, g)
					}
				}
			}
		}
	}
	f.edComp = f.g.ed.Composing()
	if f.ws && !f.g.ed.Focused() {
		// the keys are in a box: nothing typed now belongs in the file
		f.now = map[fzGap]bool{}
		f.nowIn = nil
		f.gapSets = append(f.gapSets, f.now)
	}
}

func (f *fz) frame() {
	f.still = f.quiet && f.g.w.imeState.compose.Start == -1
	f.g.frame()
	f.logf("frame")
	f.moved, f.quiet, f.slotKey, f.pressed = false, true, false, false
	if f.cur != nil && f.g.w.imeState.compose.Start == -1 {
		f.cur = nil // Gio discarded it (discardMarkedText): the input method has none
	}
	f.peek()
	f.check()
}

// begin is a composition (or a plain key) beginning where the cursors are:
// where they stood at the last frame, or where the composition before it
// left them (its commit puts the caret after its text, which an agent's
// rune put beside it may by then separate from where the caret stood).
func (f *fz) begin() *fzComp {
	c := &fzComp{gaps: map[fzGap]bool{}, cursors: f.cursors}
	for g := range f.now {
		c.gaps[g] = true
	}
	if f.last != nil {
		for g := range f.last.gaps {
			c.gaps[g] = true
		}
	}
	f.gapSets = append(f.gapSets, c.gaps)
	for _, g := range f.nowIn {
		g.cut = true
	}
	f.comps = append(f.comps, c)
	f.last = c
	return c
}

// fzOp is one step, as it was made: a run is its steps, and a failing run
// is cut down by leaving steps out (fzShrink).
type fzOp struct {
	kind    string // marked insert unmark frame agent key press
	n       int    // marked, insert: runes of fresh text
	sel     nsRange
	at, del int    // agent: runes of the head
	text    string // agent
	name    key.Name
	mods    key.Modifiers
	x, y    float32
}

func (o fzOp) String() string {
	switch o.kind {
	case "marked":
		if o.sel == noRange {
			return fmt.Sprintf("setMarkedText(%d runes)", o.n)
		}
		return fmt.Sprintf("setMarkedText(%d runes, sel %d+%d)", o.n, o.sel.location, o.sel.length)
	case "insert":
		return fmt.Sprintf("insertText(%d runes)", o.n)
	case "agent":
		return fmt.Sprintf("agent replaces runes %d..%d with %q", o.at, o.at+o.del, o.text)
	case "key":
		return fmt.Sprintf("key %q mods %v", o.name, o.mods)
	case "press":
		return fmt.Sprintf("press at %v, %v", o.x, o.y)
	}
	return o.kind
}

// gen makes the next step from the state as it is.
func (f *fz) gen() fzOp {
	switch k := f.rnd.Intn(20); {
	case k < 6:
		o := fzOp{kind: "marked", n: 1 + f.rnd.Intn(3), sel: noRange}
		if f.rnd.Intn(8) == 0 {
			o.n = 0 // the input method's own cancel
		}
		if o.n > 0 && f.rnd.Intn(3) == 0 {
			a := f.rnd.Intn(o.n + 1)
			o.sel = nsRange{location: a, length: f.rnd.Intn(o.n - a + 1)}
			if fzAvoid("clause") {
				o.sel.length = 0
			}
		}
		return o
	case k < 9:
		return fzOp{kind: "insert", n: 1 + f.rnd.Intn(2)}
	case k < 10:
		return fzOp{kind: "unmark"}
	case k < 15:
		return fzOp{kind: "frame"}
	case k < 18:
		runes := []rune(f.head())
		o := fzOp{kind: "agent", at: f.rnd.Intn(len(runes) + 1)}
		switch f.rnd.Intn(6) {
		case 0: // delete
			o.del = 1 + f.rnd.Intn(3)
		case 1: // replace
			o.del = 1 + f.rnd.Intn(2)
			fallthrough
		default:
			o.text = "+"
		}
		if f.rnd.Intn(3) == 0 { // aim at the input method's text: inside it or beside it
			var spots []int
			for i := 0; i <= len(runes); i++ {
				if i > 0 && fzIsIME(runes[i-1]) || i < len(runes) && fzIsIME(runes[i]) {
					spots = append(spots, i)
				}
			}
			if len(spots) > 0 {
				o.at = spots[f.rnd.Intn(len(spots))]
			}
		}
		if fzAvoid("cut") { // the agent takes out none of the input method's runes
			for i := o.at; i < min(o.at+o.del, len(runes)); i++ {
				if fzIsIME(runes[i]) {
					o.del = i - o.at
				}
			}
			if o.del == 0 && o.text == "" {
				o.text = "+"
			}
		}
		return o
	}
	if f.ws {
		switch f.rnd.Intn(5) {
		case 0:
			return fzOp{kind: "key", name: "G", mods: key.ModCtrl} // go to line
		case 1:
			return fzOp{kind: "key", name: "F", mods: key.ModShortcut} // find
		case 2:
			return fzOp{kind: "key", name: key.NameReturn}
		case 3:
			return fzOp{kind: "press", x: float32(150 + f.rnd.Intn(250)), y: float32(100 + f.rnd.Intn(100))}
		}
	}
	switch f.rnd.Intn(6) {
	case 0:
		return fzOp{kind: "key", name: key.NameEscape}
	case 1:
		return fzOp{kind: "key", name: "Z", mods: key.ModShortcut}
	case 2:
		return fzOp{kind: "key", name: "Z", mods: key.ModShortcut | key.ModShift}
	case 3:
		return fzOp{kind: "key", name: []key.Name{key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow}[f.rnd.Intn(4)]}
	}
	return fzOp{kind: "press", x: float32(20 + f.rnd.Intn(160)), y: float32(4 + f.rnd.Intn(70))}
}

func (f *fz) do(o fzOp) {
	switch o.kind {
	case "marked":
		f.marked(o.n, o.sel)
	case "insert":
		f.insert(o.n)
	case "unmark":
		f.unmark()
	case "frame":
		f.frame()
	case "agent":
		f.agent(o.at, o.del, o.text != "")
	case "key":
		if o.name == key.NameReturn && (f.pressed || !f.slotKey && (f.moved || f.g.ed.Focused())) {
			return // in the file it is the person's own new line, not a box's answer
		}
		f.slotKey = o.name == "G" || o.name == "F" || f.slotKey && o.name != key.NameReturn // one answer for a box
		f.g.w.processEvent(key.Event{Name: o.name, Modifiers: o.mods, State: key.Press})
		f.logf("key %q %v", o.name, o.mods)
		f.last = nil
		if o.name == "Z" {
			for _, c := range f.comps {
				c.vanish = false
			}
		}
		f.moved, f.quiet = true, false
	case "press":
		f.pressed = true
		f.presses++ // seconds apart: never a double click, which selects a word to type over
		at := time.Duration(f.presses) * 5 * time.Second
		f.g.w.processEvent(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(o.x, o.y), Time: at})
		f.g.w.processEvent(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(o.x, o.y), Time: at + time.Millisecond})
		f.last = nil
		f.logf("press %v %v", o.x, o.y)
		f.moved, f.quiet = true, false
	}
}

func (f *fz) marked(n int, sel nsRange) {
	if f.cur == nil && (f.moved || n == 0) {
		return
	}
	text := f.fresh(n)
	if f.cur == nil {
		f.cur = f.begin()
	}
	f.cur.gens = append(f.cur.gens, &fzGen{text: text})
	f.g.w.setMarkedText(text, sel, noRange)
	f.logf("setMarkedText %q sel %v", text, sel)
	if n == 0 {
		f.cur = nil
	}
	f.quiet = false
}

func (f *fz) insert(n int) {
	if f.cur == nil && f.moved {
		return
	}
	text := f.fresh(n)
	c := f.cur
	if c == nil {
		c = f.begin()
	}
	c.gens = append(c.gens, &fzGen{text: text})
	f.g.w.insertText(text, noRange)
	f.logf("insertText %q", text)
	f.cur = nil
	f.quiet = false
}

func (f *fz) unmark() {
	if f.cur == nil {
		return
	}
	f.g.w.unmarkText()
	f.logf("unmarkText")
	f.cur = nil
	f.quiet = false
}

// agent puts one edit into the buffer as the agent: del runes at rune at
// of the head go, and a fresh rune of the agent's comes if put. The editor
// is not told.
func (f *fz) agent(at, del int, put bool) {
	head := f.head()
	runes := []rune(head)
	at = min(at, len(runes))
	del = min(del, len(runes)-at)
	text := ""
	for i := at; i < at+del; i++ {
		if runes[i] == '\n' { // lines stay: the cursors' lines are the test's own
			del = i - at
		}
	}
	if del == 0 && !put {
		return
	}
	if put {
		text = string(rune(fzAgent) + f.nAgent)
		f.nAgent++
	}
	// what it cuts into
	touched := map[*fzGen]*fzComp{}
	for i := at; i < at+del; i++ {
		if c, g := f.genOf(runes[i]); g != nil {
			touched[g] = c
		}
	}
	if del == 0 && at > 0 && at < len(runes) {
		if c, g := f.genOf(runes[at-1]); g != nil {
			if _, g2 := f.genOf(runes[at]); g2 == g {
				touched[g] = c
			}
		}
	}
	for g, c := range touched {
		g.cut = true
		if f.quiet && f.edComp && f.cur == c && len(c.gens) > 0 && c.gens[len(c.gens)-1] == g {
			c.vanish = true
		}
	}
	// the gaps: a rune put into a gap makes two of it, a rune taken out one of two
	if del == 0 {
		gap := fzGapAt(runes, at)
		z := []rune(text)[0]
		for _, s := range f.gapSets {
			if s[gap] {
				s[fzGap{gap[0], z}], s[fzGap{z, gap[1]}] = true, true
			}
		}
	} else {
		after := append(append(append([]rune{}, runes[:at]...), []rune(text)...), runes[at+del:]...)
		gone := map[rune]bool{}
		for _, r := range runes[at : at+del] {
			gone[r] = true
		}
		for _, s := range f.gapSets {
			hit := false
			for gp := range s {
				if gone[gp[0]] || gone[gp[1]] || gp == fzGapAt(runes, at) || gp == fzGapAt(runes, at+del) {
					hit = true
				}
			}
			if hit {
				s[fzGapAt(after, at)] = true
				if put {
					s[fzGapAt(after, at+1)] = true
				}
			}
		}
	}
	b := f.g.ed.Doc.Buf
	snap := b.Snapshot()
	bs := len(string(runes[:at]))
	be := len(string(runes[:at+del]))
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: bs, End: be, Text: text})
	if err != nil {
		f.g.t.Fatal(err)
	}
	turn := b.BeginTurn(view.Agent)
	if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs, Turn: turn}); err != nil {
		f.g.t.Fatal(err)
	}
	b.EndTurn(turn)
	f.base = fzStrip(f.head())
	f.logf("agent %d..%d %q", at, at+del, text)
	f.quiet = false
	if len(touched) > 0 && fzAvoid("burst") {
		f.frame() // the editor hears of each cut by itself
	}
}

// fail records the first broken promise; the run stops at it.
func (f *fz) fail(format string, a ...any) {
	if f.broke == "" {
		f.broke = fmt.Sprintf(format, a...)
		f.brokeText = f.g.ed.Text()
	}
	panic(fzStop{})
}

type fzStop struct{}

func (f *fz) check() {
	full := f.g.ed.Text()
	text := []rune(full)
	if got := fzStrip(full); got != f.base {
		f.fail("base: the text without the input method's runes is %q, want %q", got, f.base)
	}
	count := map[rune]int{}
	for i, r := range text {
		if !fzIsIME(r) {
			continue
		}
		count[r]++
		c, _ := f.genOf(r)
		if c == nil {
			f.fail("a rune %q nobody typed", r)
		}
		if gp := fzGapAt(text, i); !c.gaps[gp] {
			f.fail("place: %q lies between %q and %q, where no cursor of its composition stood (%v)", r, gp[0], gp[1], fzGaps(c.gaps))
		}
	}
	for _, c := range f.comps {
		present := 0
		for _, g := range c.gens {
			n, any := -1, false
			for _, r := range g.text {
				k := count[r]
				any = any || k > 0
				if k > c.cursors {
					f.fail("count: %q of %q is in the text %d times, with %d cursors", r, g.text, k, c.cursors)
				}
				if n >= 0 && k != n && !g.cut {
					f.fail("whole: %q is in the text in parts", g.text)
				}
				n = k
			}
			if any {
				present++
				if !g.cut && strings.Count(full, g.text) != n {
					f.fail("whole: %q is in the text %d times whole, its runes %d times", g.text, strings.Count(full, g.text), n)
				}
				if c.vanish {
					f.fail("vanish: %q is in the text, of a composition the agent cut into while it was open", g.text)
				}
			}
		}
		// With several cursors the others hold what the first keystroke
		// typed while the main one composes, and keep it if the person's
		// move ends the composition as typed (R7).
		if c.cursors > 1 && present == 2 && len(c.gens) > 0 {
			first, at := false, 0
			for _, r := range c.gens[0].text {
				first = first || count[r] > 0
				at = max(at, count[r])
			}
			if first && at < c.cursors {
				present = 1
			}
		}
		if present > 1 {
			var ts []string
			for _, g := range c.gens {
				ts = append(ts, g.text)
			}
			f.fail("one: %d texts of one composition are in the text (%q)", present, ts)
		}
	}
	if st := f.g.w.imeState; !f.ws && f.still && !f.edComp && st.compose.Start == -1 && f.cur == nil {
		m := f.g.ed.Selections().Main()
		a, h := utf8.RuneCountInString(full[:m.Anchor]), utf8.RuneCountInString(full[:m.Head])
		if st.Selection.Start != a || st.Selection.End != h {
			f.fail("truth: Gio holds the selection %d..%d, the editor's is %d..%d", st.Selection.Start, st.Selection.End, a, h)
		}
	}
}

func fzGaps(m map[fzGap]bool) string {
	var s []string
	for g := range m {
		s = append(s, fmt.Sprintf("%q|%q", g[0], g[1]))
	}
	return strings.Join(s, " ")
}

// fzAvoid: FABLEH7_AVOID names kinds of steps the run leaves out, to look
// past a finding that is known (not set in a normal run).
func fzAvoid(what string) bool { return strings.Contains(os.Getenv("FABLEH7_AVOID"), what) }

const fzText = "abcdefgh\nijklmnop\nqrstuvwx\n"

type fzSetup struct {
	col, cursors int
	mainLast     bool
	// ws: the whole workspace is the client (the go-to and find boxes
	// open over the file); the promise is watched in the file's text
	ws bool
}

// fzPlay runs the steps given, or steps made at random when ops is nil,
// and returns the steps it ran and what broke ("": nothing; the first word
// is the promise's name).
func fzPlay(t *testing.T, su fzSetup, rnd *rand.Rand, steps int, ops []fzOp) (ran []fzOp, broke string, log []string) {
	var g *imeRig
	if su.ws {
		gr := newGotoRig(t, fzText)
		g = gr.imeRig
		g.ed = gr.l.W.FileEditor()
		g.ed.SelectRange(nopHost{}, su.col, su.col)
		g.frame()
		defer gr.l.Close()
	} else {
		g = newIMERig(t, fzText, su.col, su.cursors, su.mainLast)
	}
	f := &fz{g: g, rnd: rnd, base: fzText, ws: su.ws}
	defer func() {
		if p := recover(); p != nil {
			if _, ok := p.(fzStop); ok {
				broke = f.broke + "\ntext " + strconv.Quote(f.brokeText)
			} else {
				broke = fmt.Sprintf("panic: %v\nhead %q", p, f.head())
			}
			log = f.log
		}
	}()
	f.frame()
	if ops == nil {
		for range steps {
			o := f.gen()
			ran = append(ran, o)
			f.do(o)
		}
	} else {
		for _, o := range ops {
			ran = append(ran, o)
			f.do(o)
		}
	}
	f.frame()
	f.frame()
	f.frame()
	return ran, "", f.log
}

func fzKind(broke string) string {
	if i := strings.IndexAny(broke, ": "); i > 0 {
		return broke[:i]
	}
	return broke
}

// fzShrink leaves out steps while the same promise stays broken.
func fzShrink(t *testing.T, su fzSetup, ops []fzOp, kind string) []fzOp {
	for again := true; again; {
		again = false
		for i := len(ops) - 1; i >= 0; i-- {
			try := append(append([]fzOp{}, ops[:i]...), ops[i+1:]...)
			if _, b, _ := fzPlay(t, su, nil, 0, try); b != "" && fzKind(b) == kind {
				ops, again = try, true
			}
		}
	}
	return ops
}

// TestFableH7Timing: random orders of the input method's calls, frames,
// the agent's edits and the person's moves keep the promise.
func TestFableH7Timing(t *testing.T) {
	seeds, steps := 250, 60 // FABLEH7_SEEDS=4000 for a longer look
	if s := os.Getenv("FABLEH7_SEEDS"); s != "" {
		seeds, _ = strconv.Atoi(s)
	}
	fzSeeds(t, seeds, steps, false)
}

// TestFableH7TimingWorkspace is the same run with the whole workspace as
// the client: the keys also go to the go-to-line and find boxes and back,
// by a key or a press, among the input method's events. What is typed
// while a box has the keys is never in the file.
func TestFableH7TimingWorkspace(t *testing.T) {
	seeds, steps := 40, 50 // FABLEH7_SEEDS=400 for a longer look
	if s := os.Getenv("FABLEH7_SEEDS"); s != "" {
		seeds, _ = strconv.Atoi(s)
	}
	fzSeeds(t, seeds, steps, true)
}

func fzSeeds(t *testing.T, seeds, steps int, ws bool) {
	seen := map[string]bool{}
	for seed := range seeds {
		rnd := rand.New(rand.NewSource(int64(seed)))
		su := fzSetup{col: 1 + rnd.Intn(6), cursors: 1 + rnd.Intn(3), mainLast: rnd.Intn(2) == 0, ws: ws}
		if ws {
			su.cursors = 1
		}
		ops, broke, _ := fzPlay(t, su, rnd, steps, nil)
		if broke == "" {
			continue
		}
		kind := fzKind(broke)
		if seen[kind] && os.Getenv("FABLEH7_ALL") == "" {
			t.Errorf("seed %d: %s again", seed, kind)
			continue
		}
		seen[kind] = true
		ops = fzShrink(t, su, ops, kind)
		_, broke, log := fzPlay(t, su, nil, 0, ops)
		t.Errorf("seed %d, %d cursors at column %d (main last: %v), cut down to %d steps:\n%s\nsteps:\n  %s",
			seed, su.cursors, su.col, su.mainLast, len(ops), broke, strings.Join(log, "\n  "))
	}
}

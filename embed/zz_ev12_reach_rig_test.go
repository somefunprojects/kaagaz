package embed

// Evidence for "a comment on code reaches the harness's Deliver" (fl12, R80
// as withdrawn to reach only). These tests drive the embedded editor as a
// person does: they find text on what the last frame painted, press or drag
// there, use the keys, type, and read what Deliver was given.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// ---------------------------------------------------------------- the screen

type ev12Cell struct {
	x, w float32
	s    string
}

type ev12Row struct {
	y     float32 // the baseline
	cells []ev12Cell
	text  string
	at    []int // byte of text -> cell
}

// ev12Canvas records the glyphs painted inside the clip, in view points.
type ev12Canvas struct {
	testCanvas
	tr    port.Affine
	clip  port.Rect
	stack []ev12Layer
	rows  map[float32][]ev12Cell
}

type ev12Layer struct {
	tr   port.Affine
	clip port.Rect
}

func (c *ev12Canvas) PushClip(r port.Rect) {
	c.stack = append(c.stack, ev12Layer{c.tr, c.clip})
	a, b := c.tr.Apply(r.Min), c.tr.Apply(r.Max)
	c.clip = port.R(max(a.X, c.clip.Min.X), max(a.Y, c.clip.Min.Y), min(b.X, c.clip.Max.X), min(b.Y, c.clip.Max.Y))
}

func (c *ev12Canvas) PushTransform(a port.Affine) {
	c.stack = append(c.stack, ev12Layer{c.tr, c.clip})
	c.tr = c.tr.Mul(a)
}

func (c *ev12Canvas) Pop() {
	top := c.stack[len(c.stack)-1]
	c.tr, c.clip, c.stack = top.tr, top.clip, c.stack[:len(c.stack)-1]
}

func (c *ev12Canvas) Glyphs(l *port.ShapedLine, from, to int, o port.Point, _ port.Color) {
	for _, g := range l.Clusters {
		b := int(g.Byte)
		if b < from || b >= to {
			continue
		}
		p := c.tr.Apply(port.Point{X: o.X + g.X, Y: o.Y})
		if p.X < c.clip.Min.X || p.X >= c.clip.Max.X || p.Y-4 < c.clip.Min.Y || p.Y-4 >= c.clip.Max.Y {
			continue
		}
		c.rows[p.Y] = append(c.rows[p.Y], ev12Cell{p.X, g.Adv, l.Text[b : b+int(g.Len)]})
	}
}

// ev12Screen is the person's eyes and the window's size. It stands between
// the fake surface and the editor's client.
type ev12Screen struct {
	port.Client

	mu    sync.Mutex
	size  port.Point
	n     int
	rows  map[float32][]ev12Cell
	clips []string
}

func (s *ev12Screen) SetWake(fn func()) {
	if w, ok := s.Client.(port.Wakeable); ok {
		w.SetWake(fn)
	}
}

type ev12Clipboard struct {
	port.Host
	s *ev12Screen
}

// WriteClipboard keeps the text in memory: never the real clipboard.
func (h ev12Clipboard) WriteClipboard(text string) {
	h.s.mu.Lock()
	h.s.clips = append(h.s.clips, text)
	h.s.mu.Unlock()
}

func (s *ev12Screen) Event(h port.Host, e port.Event) { s.Client.Event(ev12Clipboard{h, s}, e) }

func (s *ev12Screen) Frame(h port.Host, f port.FrameInfo, _ port.Canvas, sh port.Shaper) {
	s.mu.Lock()
	f.Size = s.size
	s.mu.Unlock()
	c := &ev12Canvas{tr: port.Identity, clip: port.R(0, 0, f.Size.X, f.Size.Y), rows: map[float32][]ev12Cell{}}
	s.Client.Frame(ev12Clipboard{h, s}, f, c, sh)
	s.mu.Lock()
	s.n++
	s.rows = c.rows
	s.mu.Unlock()
}

func (s *ev12Screen) frames() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

func (s *ev12Screen) read() []ev12Row {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []ev12Row
	for y, cells := range s.rows {
		r := ev12Row{y: y, cells: slices.Clone(cells)}
		sort.SliceStable(r.cells, func(i, j int) bool { return r.cells[i].x < r.cells[j].x })
		var b strings.Builder
		for i, c := range r.cells {
			b.WriteString(c.s)
			for range len(c.s) {
				r.at = append(r.at, i)
			}
		}
		r.text = b.String()
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].y < out[j].y })
	return out
}

func (s *ev12Screen) String() string {
	var b strings.Builder
	for _, r := range s.read() {
		b.WriteString(r.text + "\n")
	}
	return b.String()
}

// ---------------------------------------------------------------- the repository

// ev12Repo commits base, then makes the working tree be now (a name that
// now lacks is deleted). It returns the root and the base commit.
func ev12Repo(t *testing.T, base, now map[string]string) (root, head string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	baseGit(t, root, "init", "-q", "-b", "main")
	baseGit(t, root, "config", "core.autocrlf", "false")
	baseWrite(t, root, "other.go", ev12Other)
	for name, text := range base {
		baseWrite(t, root, name, text)
	}
	baseGit(t, root, "add", "-A")
	baseGit(t, root, "commit", "-q", "-m", "base")
	head = baseGit(t, root, "rev-parse", "HEAD")
	for name := range base {
		if _, ok := now[name]; !ok {
			if err := os.Remove(filepath.Join(root, filepath.FromSlash(name))); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, text := range now {
		baseWrite(t, root, name, text)
	}
	return root, head
}

// ev12Other is the file the file pane shows while another surface is used:
// a comment that lands there is on another file.
const ev12Other = "package other\n\nvar unrelated = true\n"

// ---------------------------------------------------------------- the person

type ev12Surface string

const (
	ev12File    ev12Surface = "file pane"
	ev12Multi   ev12Surface = "multibuffer"
	ev12Review  ev12Surface = "review code"
	ev12Removed ev12Surface = "review removed"
)

// ev12Got is one call of Deliver, and the files on disk as they were then:
// what the agent reads.
type ev12Got struct {
	Batch
	disk map[string]string
}

type ev12 struct {
	*rig
	root, head string
	scr        *ev12Screen

	mu     sync.Mutex
	got    []ev12Got
	answer func(n int, b Batch) (Reach, error)
}

type ev12Opt func(o *Options, size *port.Point)

func ev12Size(w, h float32) ev12Opt {
	return func(_ *Options, p *port.Point) { *p = port.Point{X: w, Y: h} }
}

func ev12With(fn func(o *Options)) ev12Opt {
	return func(o *Options, _ *port.Point) { fn(o) }
}

func ev12New(t *testing.T, root, head, open string, opts ...ev12Opt) *ev12 {
	t.Helper()
	p := &ev12{root: root, head: head, rig: &rig{t: t, h: &host{t: t}, m: &fakeMaker{}}}
	o := Options{Root: root} // Base "": HEAD as named at New
	size := port.Point{X: 900, Y: 700}
	o.Deliver = p.deliver
	for _, fn := range opts {
		fn(&o, &size)
	}
	o.OnEvent = p.h.onEvent
	p.scr = &ev12Screen{size: size}
	ed, err := newEditor(o, func(c port.Client, so surfaceOptions) (surface, error) {
		p.scr.Client = c
		return p.m.make(p.scr, so)
	})
	if err != nil {
		t.Fatal(err)
	}
	p.ed = ed
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	p.sf = p.m.last()
	t.Cleanup(func() {
		r95Close(ed) // R95: Close refuses while files are not clean
		select {
		case <-ed.Done():
		case <-time.After(20 * time.Second):
			t.Error("Close did not finish")
		}
	})
	if open == "" {
		open = "other.go"
	}
	p.open(open, Lines{})
	p.ed.Focus()
	p.settle()
	return p
}

func (p *ev12) deliver(_ context.Context, b Batch) (Reach, error) {
	g := ev12Got{Batch: b, disk: map[string]string{}}
	for _, it := range b.Items {
		if d, err := os.ReadFile(filepath.Join(p.root, filepath.FromSlash(it.Path))); err == nil {
			g.disk[it.Path] = string(d)
		}
	}
	p.mu.Lock()
	p.got = append(p.got, g)
	n, ans := len(p.got), p.answer
	p.mu.Unlock()
	if ans == nil {
		return HandedOver, nil
	}
	return ans(n, b)
}

func (p *ev12) answers(fn func(n int, b Batch) (Reach, error)) {
	p.mu.Lock()
	p.answer = fn
	p.mu.Unlock()
}

func (p *ev12) deliveries() []ev12Got {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.got)
}

func (p *ev12) ui(fn func(ws *ui.Workspace)) {
	p.sf.on(func(port.Client, port.Host) { fn(p.ed.cl.ws.Load()) })
}

// frame waits until what is on the screen was painted after now.
func (p *ev12) frame() {
	p.t.Helper()
	n := p.scr.frames()
	waitFor(p.t, "a frame", func() bool { return p.scr.frames() >= n+2 })
}

// settle waits until nothing is being loaded, saved or handed over, and that
// is on the screen.
func (p *ev12) settle() {
	p.t.Helper()
	for range 2 {
		p.frame()
		// (edited, flake pair) the work it waits for is a chain (a review
		// reload, the tabs' change marks again, the look at the tree) whose
		// length grows with the machine's load (9.6 s seen): a hang guard of
		// 45 s, well inside the package's 10 minutes
		deadline := time.Now().Add(45 * time.Second)
		for ; ; time.Sleep(3 * time.Millisecond) {
			busy := true
			p.ui(func(ws *ui.Workspace) { busy = ws.Busy() })
			if !busy {
				break
			}
			if time.Now().After(deadline) {
				p.t.Fatalf("waited in vain 45 s for the editor at rest; the editor says %q", p.note())
			}
		}
	}
	p.frame()
}

func (p *ev12) note() string {
	var s string
	p.ui(func(ws *ui.Workspace) { s = ws.Message() })
	return s
}

func (p *ev12) resize(w, h float32) {
	p.scr.mu.Lock()
	p.scr.size = port.Point{X: w, Y: h}
	p.scr.mu.Unlock()
	p.settle()
}

// see finds the nth (from 0) place on the screen that says text, scrolling
// with the wheel as a person would: the point before its first character
// and the one after its last.
func (p *ev12) see(text string, nth int) (from, to port.Point) {
	p.t.Helper()
	return p.find(text, nth, func(ev12Row) bool { return true })
}

// seeLine is see on a row of code numbered line.
func (p *ev12) seeLine(line int, text string) (from, to port.Point) {
	p.t.Helper()
	live, copied := ev12Numbered(line), ev12CopyRow('+')
	return p.find(text, 0, func(r ev12Row) bool { return live(r) || copied(r) })
}

// seeRemoved is see on a row of removed code.
func (p *ev12) seeRemoved(text string, nth int) (from, to port.Point) {
	p.t.Helper()
	copied := ev12CopyRow('-')
	return p.find(text, nth, func(r ev12Row) bool { return strings.HasPrefix(r.text, "−") || copied(r) })
}

// ev12CopyRow is a row of the review's read-only copy: its number, then the
// sign of the side it is of.
func ev12CopyRow(sign byte) func(ev12Row) bool {
	return func(r ev12Row) bool {
		rest := strings.TrimLeft(r.text, "0123456789")
		return len(rest) < len(r.text) && rest != "" && rest[0] == sign
	}
}

func ev12Numbered(line int) func(ev12Row) bool {
	n := strconv.Itoa(line)
	return func(r ev12Row) bool {
		// the gutter's last unbroken run of digits: a mark's count may stand left of it
		num := ""
		var end float32
		for _, c := range r.cells {
			if len(c.s) != 1 || c.s[0] < '0' || c.s[0] > '9' {
				break
			}
			if num != "" && c.x > end+1 {
				if c.x > 80 {
					break // the code's own digits
				}
				num = ""
			}
			num += c.s
			end = c.x + c.w
		}
		return num == n
	}
}

func (p *ev12) find(text string, nth int, on func(ev12Row) bool) (from, to port.Point) {
	p.t.Helper()
	look := func() bool {
		k := 0
		for _, r := range p.scr.read() {
			if !on(r) {
				continue
			}
			for off := 0; ; {
				i := strings.Index(r.text[off:], text)
				if i < 0 {
					break
				}
				i += off
				if k == nth {
					from, to = r.span(i, len(text))
					return true
				}
				k++
				off = i + len(text)
			}
		}
		return false
	}
	for range 100 { // the pane may still be reading
		if look() {
			return from, to
		}
		time.Sleep(10 * time.Millisecond)
	}
	was := p.scr.String()
	for i := range 80 {
		p.scr.mu.Lock()
		at := port.Point{X: p.scr.size.X * 0.8, Y: p.scr.size.Y / 2}
		p.scr.mu.Unlock()
		by := float32(40)
		if i == 0 {
			by = -100000 // from the top
		}
		p.sf.event(port.ScrollEvent{Pos: at, Delta: port.Point{Y: by}})
		p.frame()
		if look() {
			return from, to
		}
	}
	p.t.Fatalf("%q (occurrence %d) is not on the screen to press; note %q; the screen:\n%s", text, nth, p.note(), was)
	return from, to
}

// span is the points before and after n bytes of the row from i.
func (r ev12Row) span(i, n int) (from, to port.Point) {
	a, z := r.cells[r.at[i]], r.cells[r.at[i+n-1]]
	return port.Point{X: a.x + 0.5, Y: r.y - 4}, port.Point{X: z.x + z.w - 0.5, Y: r.y - 4}
}

// seeRange is a drag's two ends on one excerpt: the row of line last, and
// the nearest row of line first above it.
func (p *ev12) seeRange(first int, a string, last int, z string) (from, to port.Point) {
	p.t.Helper()
	_, to = p.seeLine(last, z)
	found, copied := false, ev12CopyRow('+')
	for _, r := range p.scr.read() {
		if r.y-4 >= to.Y || !(ev12Numbered(first)(r) || copied(r)) {
			continue
		}
		if i := strings.Index(r.text, a); i >= 0 {
			from, _ = r.span(i, len(a))
			found = true
		}
	}
	if !found {
		p.t.Fatalf("line %d %q is not on the screen above line %d; the screen:\n%s", first, a, last, p.scr)
	}
	return from, to
}

func (p *ev12) press(at port.Point, clicks int, mods port.Mods) {
	p.sf.event(port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: clicks, Mods: mods})
	p.sf.event(port.PointerEvent{Kind: port.PointerRelease, Pos: at, Mods: mods})
	p.frame()
}

func (p *ev12) drag(a, b port.Point) {
	p.sf.event(port.PointerEvent{Kind: port.PointerPress, Pos: a, Clicks: 1})
	p.sf.event(port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: (a.X + b.X) / 2, Y: (a.Y + b.Y) / 2}})
	p.sf.event(port.PointerEvent{Kind: port.PointerDrag, Pos: b})
	p.sf.event(port.PointerEvent{Kind: port.PointerRelease, Pos: b})
	p.frame()
}

// into puts surface s on the screen showing path.
func (p *ev12) into(s ev12Surface, path string) {
	p.t.Helper()
	switch s {
	case ev12File:
		p.open(path, Lines{})
	case ev12Multi:
		data, err := os.ReadFile(filepath.Join(p.root, filepath.FromSlash(path)))
		if err != nil {
			p.t.Fatal(err)
		}
		spec := path + ":1-" + strconv.Itoa(max(1, strings.Count(strings.TrimSuffix(string(data), "\n"), "\n")+1))
		p.sf.on(func(_ port.Client, h port.Host) {
			if err := p.ed.cl.ws.Load().OpenMultibuffer(h, []string{spec}); err != nil {
				p.t.Error(err)
			}
		})
	case ev12Review, ev12Removed:
		p.reviewKey()
	}
	p.settle()
}

// reviewKey is cmd-alt-R, the embedded keymap's way to the review (R86; was cmd-shift-G).
func (p *ev12) reviewKey() {
	p.sf.chord('R', port.ModAlt)
	p.settle()
}

// commentKey is the comment command's key in the embedded keymap.
func (p *ev12) commentKey() {
	p.sf.spec("ctrl-alt-C")
	p.frame()
}

// cmdK is cmd-K with the editor's keys captured, as miniharness's check does.
func (p *ev12) cmdK() {
	p.ed.SetCapture(true)
	p.frame()
	p.sf.chord('K', 0)
	p.frame()
	p.ed.SetCapture(false)
	p.frame()
}

func (p *ev12) composing() bool {
	var ok bool
	p.ui(func(ws *ui.Workspace) { ok = ws.Composing() })
	return ok
}

func (p *ev12) needBox() {
	p.t.Helper()
	if !p.composing() {
		p.t.Fatalf("no comment box opened; the editor says %q; the screen:\n%s", p.note(), p.scr)
	}
}

// say types body in the box and presses enter.
func (p *ev12) say(body string) {
	p.t.Helper()
	p.needBox()
	p.typeOK(body)
	p.sf.key(port.KeyEnter, 0)
	p.frame()
	if p.composing() {
		p.t.Fatalf("enter did not take the comment; the editor says %q", p.note())
	}
}

// send is cmd-enter.
func (p *ev12) send() {
	p.sendKey()
	p.settle()
}

// sendKey is batch.send's key, ctrl-alt-enter (keys-fix; cmd-enter
// before): in the comment box it adds the comment and sends.
func (p *ev12) sendKey() {
	p.sf.spec("ctrl-alt-enter")
}

// quiet is long enough for a second delivery to have shown itself.
func (p *ev12) quiet() {
	time.Sleep(60 * time.Millisecond)
	p.settle()
}

// agent writes a file as an agent does and waits until the editor, polling,
// has taken the change in.
func (p *ev12) agent(name, text string) {
	p.t.Helper()
	baseWrite(p.t, p.root, name, text)
	waitFor(p.t, "the agent's edit in the editor", func() bool {
		ok := false
		p.ui(func(ws *ui.Workspace) {
			d := ws.DocumentOf(name)
			ok = d == nil || d.Buf.Snapshot().Text().String() == text
		})
		return ok
	})
	p.settle()
}

// ---------------------------------------------------------------- the promise

type ev12Want struct {
	path        string
	first, last int
	quote, body string
	removed     bool
}

// wantOne: exactly one delivery, of exactly want.
func (p *ev12) wantOne(want ...ev12Want) ev12Got {
	p.t.Helper()
	for end := time.Now().Add(3 * time.Second); len(p.deliveries()) == 0; {
		if time.Now().After(end) {
			p.t.Fatalf("REACH: nothing reached Deliver (drafts %d); the editor says %q", p.ed.State().Drafts, p.note())
		}
		time.Sleep(5 * time.Millisecond)
	}
	p.quiet()
	ds := p.deliveries()
	if len(ds) != 1 {
		p.t.Fatalf("REACH: %d calls of Deliver, want 1", len(ds))
	}
	p.check(ds[0], want...)
	return ds[0]
}

// check holds a delivery against want, in Items and in Text.
func (p *ev12) check(g ev12Got, want ...ev12Want) {
	p.t.Helper()
	if len(g.Items) != len(want) {
		p.t.Fatalf("REACH: %d items, want %d: %+v", len(g.Items), len(want), g.Items)
	}
	if n := strings.Count(g.Text, "<comment id=\""); n != len(want) {
		p.t.Errorf("REACH: Batch.Text holds %d comments, want %d", n, len(want))
	}
	blocks := strings.Split(g.Text, "\n<comment id=\"")[1:]
	for i, w := range want {
		it := g.Items[i]
		if it.Path != w.path {
			p.t.Errorf("FILE: item %d is on %q, want %q", i, it.Path, w.path)
		}
		if it.Lines != (Lines{w.first, w.last}) {
			p.t.Errorf("LINES: item %d is on %v, want %d-%d", i, it.Lines, w.first, w.last)
		}
		if it.Quote != w.quote {
			p.t.Errorf("QUOTE: item %d quotes %q, want %q", i, it.Quote, w.quote)
		}
		if it.Body != w.body {
			p.t.Errorf("WORDS: item %d says %q, want %q", i, it.Body, w.body)
		}
		if i >= len(blocks) {
			continue
		}
		b := blocks[i]
		tag, rest, _ := strings.Cut(b, ">\n")
		lines := strconv.Itoa(w.first)
		if w.last != w.first {
			lines += "-" + strconv.Itoa(w.last)
		}
		if !strings.Contains(tag, ` file="`+w.path+`"`) {
			p.t.Errorf("TEXT FILE: %q does not name %q", tag, w.path)
		}
		if !strings.Contains(tag, ` lines="`+lines+`"`) {
			p.t.Errorf("TEXT LINES: %q does not say lines %s", tag, lines)
		}
		if w.quote != "" && !strings.Contains(rest, strings.ReplaceAll(w.quote, "\r\n", "\n")) {
			p.t.Errorf("TEXT QUOTE: no %q in\n%s", w.quote, b)
		}
		if !strings.Contains(rest, "<ask>"+w.body+"</ask>") {
			p.t.Errorf("TEXT WORDS: no %q in\n%s", w.body, b)
		}
		side := strings.Contains(tag, ` side="removed"`)
		if side != w.removed {
			p.t.Errorf("TEXT SIDE: marked removed %v, want %v: %q", side, w.removed, tag)
		}
		if w.removed {
			_, label, _ := strings.Cut(tag, ` base="`)
			label, _, _ = strings.Cut(label, `"`)
			if !strings.Contains(label, p.head[:12]) {
				p.t.Errorf("TEXT BASE: base=%q does not name commit %.12s", label, p.head)
			}
			continue
		}
		p.onDisk(g, it)
	}
}

// onDisk: the lines named, in the file the agent reads, hold the quote.
func (p *ev12) onDisk(g ev12Got, it Item) {
	p.t.Helper()
	d, ok := g.disk[it.Path]
	if !ok {
		p.t.Errorf("POINTS ELSEWHERE: %s:%v was not on disk when Deliver ran", it.Path, it.Lines)
		return
	}
	ls := strings.SplitAfter(strings.ReplaceAll(d, "\r\n", "\n"), "\n")
	if it.Lines.From < 1 || it.Lines.To > len(ls) || it.Lines.From > it.Lines.To {
		p.t.Errorf("POINTS ELSEWHERE: %s has %d lines, the item names %v", it.Path, len(ls), it.Lines)
		return
	}
	at := strings.Join(ls[it.Lines.From-1:it.Lines.To], "")
	if !strings.Contains(at, strings.ReplaceAll(it.Quote, "\r\n", "\n")) {
		p.t.Errorf("POINTS ELSEWHERE: %s:%v held %q when Deliver ran, the quote is %q", it.Path, it.Lines, at, it.Quote)
	}
}

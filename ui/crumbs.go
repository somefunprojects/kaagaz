package ui

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/posixpath"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// ---------------------------------------------------------------- crumbs (R71)
//
// The file header's path is crumbs from the git root (view.LayoutHeader).
// A press on a directory's drops a list of what it holds at that moment;
// a file in the list opens in the file pane.

// dirList is the dropdown: a directory, the rows read for it (nil until
// they land) and how far the list is scrolled. A closed one has no
// directory; it stays until the next click, whose first press forgets it,
// so that the other presses of the click that closed it reach nothing.
type dirList struct {
	dir     string // outlineKey: the file's outline (outline.go)
	rows    []dirRow
	scroll  float32
	shown   []dirRow     // the outline's rows as last painted: what a press means
	reading bool         // the outline's: its parse runs elsewhere, the rows say so
	side    paneID       // the side whose header/view opened it (overSides, renumbered in roles)
	ed      *view.Editor // the file view it was opened on (overSides)

	// the right-click menu (menu.go): its rows are commands
	menu  bool
	at    port.Point // where it was opened, in the window
	size  port.Point // the window's size then: another closes it
	armed int        // the row a press is on, run at its release there; -1 none
}

func (d *dirList) open() bool { return d != nil && (d.dir != "" || d.menu) }

// shapeMax is how many of a list's names are measured for its width.
const shapeMax = 1000

// dirRow is one row of a dropdown. One with no name is words only.
type dirRow struct {
	name string
	dir  bool
	text string // as painted
	nth  int    // an outline row's: how many rows above it have its name
	here bool   // an outline row's: it holds the caret (marked)
	key  string // a command's key, at the right (menu.go)
}

// crumbDirs is the directory of each crumb, from the root down to the
// shown file's, and the file's name.
func (w *Workspace) crumbDirs() (dirs []string, name string) { return w.crumbDirsOf(w.cur.path) }

// crumbDirsOf is crumbDirs of the file name (a view with no role: sides.go).
func (w *Workspace) crumbDirsOf(rel string) (dirs []string, name string) {
	if w.isLib(rel) { // an outside file: no directory of the workspace (its crumb says where it is from: libCrumbs)
		return nil, filepath.Base(rel)
	}
	if w.ids == nil {
		d := w.crumbRoot
		dirs = []string{d}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		for _, part := range parts[:len(parts)-1] {
			if part == "" || part == "." {
				continue
			}
			d = posixpath.Join(d, part)
			dirs = append(dirs, d)
		}
		return dirs, parts[len(parts)-1]
	}
	file := filepath.Join(w.cfg.Root, filepath.FromSlash(rel))
	d := w.crumbRoot
	dirs = []string{d}
	if rel, err := filepath.Rel(d, filepath.Dir(file)); err == nil && rel != "." {
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			d = filepath.Join(d, part)
			dirs = append(dirs, d)
		}
	}
	return dirs, filepath.Base(file)
}

// libCrumbs is the header's path of an outside file: one crumb saying
// where it is from ("net/http · go1.25.1"), which opens no list; nil for
// a workspace file.
func (w *Workspace) libCrumbs(name string) []string {
	if where, ok := w.lib(name); ok {
		return []string{display.SafeLine(where)}
	}
	return nil
}

func crumbNames(dirs []string) []string {
	out := make([]string, len(dirs))
	for i, d := range dirs {
		out[i] = display.SafeLine(filepath.Base(d))
	}
	return out
}

// pressCrumbs is a press in side's file header, as the last frame painted it.
func (w *Workspace) pressCrumbs(h port.Host, side paneID, at port.Point) {
	if side != paneLeft && side != paneRight || w.sides[side].cur == nil || w.sides[side].cur != w.lay.headTab[side] {
		return
	}
	l, x := &w.lay.fileHeads[side], at.X-w.lay.head[side].Min.X
	on := func(p view.Piece) bool { return x >= p.X && x < p.X+p.W }
	last := len(w.lay.sideDirs[side]) // the name's index
	first := last                     // the leftmost crumb's
	if len(l.Crumbs) > 0 {
		first = l.Crumbs[0].Of
	}
	switch {
	case l.Prev.On && on(l.Prev.Piece):
		w.sides[side].crumbBack = last - first + 1
	case l.Next.On && on(l.Next.Piece):
		w.sides[side].crumbBack = last - first - 1
	}
	if dir := w.crumbAt(at); dir != "" {
		w.openDrop(h, dir)
	}
	h.Invalidate()
}

// crumbAt is the directory of the crumb at a point on any file side's header,
// or "".
func (w *Workspace) crumbAt(at port.Point) string {
	hp := w.headAt(at)
	if hp == noSide || w.sides[hp].cur == nil || w.sides[hp].cur != w.lay.headTab[hp] || w.sides[hp].cur.kind != kindFile {
		return ""
	}
	l, dirs := &w.lay.fileHeads[hp], w.lay.sideDirs[hp]
	x, pad := at.X-w.lay.head[hp].Min.X, w.th.Space.Unit // a crumb is pressed up to its chevrons
	if p := l.Decl; p.W > 0 && x >= p.X-pad && x < p.X+p.W+pad {
		return outlineKey
	}
	if p := l.Name; w.sides[hp].cur == w.emptyTab && len(dirs) > 0 && p.W > 0 && x >= p.X-pad && x < p.X+p.W+pad {
		return dirs[0] // the empty state's one crumb: the root (empty.go)
	}
	for _, p := range l.Crumbs {
		if p.Of < len(dirs) && x >= p.X-pad && x < p.X+p.W+pad {
			return dirs[p.Of]
		}
	}
	return ""
}

// openDrop shows dir's list in the dropdown. The directory is read now,
// once, off the UI goroutine; an answer for a list no longer open is
// dropped.
func (w *Workspace) openDrop(h port.Host, dir string) {
	if dir == outlineKey {
		w.openOutline(h)
		return
	}
	d := &dirList{dir: dir, side: w.fileSide()}
	if w.cur != nil {
		d.ed = w.cur.ed
	}
	w.dropdown = d
	w.spawn("directory read", func() {
		rows := w.readRows(dir)
		w.post(func(h port.Host) {
			if w.dropdown == d {
				d.rows = rows
				h.Invalidate()
			}
		})
	})
	h.Invalidate()
}

func (w *Workspace) readRows(dir string) []dirRow {
	if w.cfg.ReadDir != nil {
		return readRowsFrom(w.life, w.cfg.ReadDir, dir)
	}
	if w.cfg.Remote {
		return []dirRow{{text: "Directory unreadable"}}
	}
	return readRows(dir)
}

func readRowsFrom(ctx context.Context, fn func(context.Context, string) ([]DirEntry, error), dir string) []dirRow {
	if ctx == nil {
		ctx = context.Background()
	}
	es, err := fn(ctx, dir)
	if err != nil {
		return []dirRow{{text: "Directory unreadable"}}
	}
	rows := make([]dirRow, 0, len(es))
	for _, e := range es {
		if e.Name == ".git" {
			continue
		}
		r := dirRow{name: e.Name, dir: e.Dir, text: display.SafeLine(e.Name)}
		if r.dir {
			r.text += "/"
		}
		rows = append(rows, r)
	}
	slices.SortStableFunc(rows, func(a, b dirRow) int {
		switch {
		case a.dir == b.dir:
			return strings.Compare(a.name, b.name)
		case a.dir:
			return -1
		}
		return 1
	})
	return rows
}

// readRows is what dir holds: directories first, then files, by name,
// .git left out; or one row saying it cannot be read.
func readRows(dir string) []dirRow {
	es, err := diskguard.ReadDir(dir) // by name
	if err != nil {
		return []dirRow{{text: "Directory unreadable"}}
	}
	rows := []dirRow{}
	for _, e := range es {
		r := dirRow{name: e.Name(), dir: e.IsDir()}
		if r.name == ".git" {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			fi, err := diskguard.Stat(filepath.Join(dir, r.name))
			r.dir = err == nil && fi.IsDir()
		}
		r.text = display.SafeLine(r.name)
		if r.dir {
			r.text += "/"
		}
		rows = append(rows, r)
	}
	slices.SortStableFunc(rows, func(a, b dirRow) int {
		switch {
		case a.dir == b.dir:
			return 0
		case a.dir:
			return -1
		}
		return 1
	})
	return rows
}

func (w *Workspace) closeDrop(h port.Host) {
	if w.dropdown != nil {
		wasMenu := w.dropdown.isMenu()
		w.dropdown = &dirList{}
		if wasMenu {
			w.syncFocus(h)
		}
		h.Invalidate()
	}
}

// pressDrop is a click's first press while the dropdown is open, unless it
// is a primary press on another directory's crumb: a primary press on a
// row takes the row; any other press, any button, anywhere, closes the
// list and does nothing more (as the right-click menu's, R87).
func (w *Workspace) pressDrop(h port.Host, e port.PointerEvent) {
	d, r := w.dropdown, w.lay.dropRows
	rows := d.rows
	if d.dir == outlineKey {
		rows = d.shown // a press is on what was painted (R84), not on rows read since
	}
	if e.Button != port.ButtonPrimary || !in(w.lay.dropR, e.Pos) {
		w.closeDrop(h)
		return
	}
	if !in(r, e.Pos) {
		return
	}
	i := int((e.Pos.Y - r.Min.Y + d.scroll) / w.th.Space.NoticeRow)
	if i >= len(rows) || rows[i].name == "" {
		return
	}
	if d.dir == outlineKey {
		w.jumpOutline(h, rows[i])
		return
	}
	row := d.rows[i]
	p := filepath.Join(d.dir, row.name)
	if w.ids == nil {
		p = posixpath.Join(d.dir, row.name)
	}
	if row.dir {
		w.openDrop(h, p)
		return
	}
	w.closeDrop(h)
	w.parkComposer(h)
	name, err := w.rel(p)
	if err != nil {
		// openThen's error, without the two absolute paths: the header
		// drops a message it has no room for
		w.say("%s is not inside the workspace", row.text)
		return
	}
	w.opened(name)
	w.openFile(h, p, row.text, false)
}

// openFile opens path in the file pane as one of the person's tabs, with
// the keys, a step back to where they were first; name says it in the
// error. listed (quick open): a file the stale list named that is gone
// from the disk is refused, not shown as an empty new file; every other
// route opens a missing path as a new file, as before. The crumbs' and
// quick open's one way to open a file.
func (w *Workspace) openFile(h port.Host, path, name string, listed bool) {
	rel, _ := w.rel(path)
	was := w.tabs[rel]
	p := w.openThen(h, path, func(h port.Host, t *tab, err error) {
		if err == nil && listed && (was == nil || w.fileTab(was) == nil) && !t.doc.OnDisk() {
			if t != w.cur {
				w.closeTab(h, t.path) // the read made it a tab
			}
			err = errors.New("file no longer exists on disk")
		}
		if err != nil {
			w.say("Failed to open %s: %s", name, display.SafeLine(err.Error()))
			return
		}
		w.show(t) // another file: the place left is recorded (nav.go)
		w.setFocus(h, paneLeft)
	})
	if p != nil {
		w.dropFor = &opening{p, name} // until its place ends (opening.go)
	}
}

func (w *Workspace) scrollDrop(h port.Host, dy float32) {
	w.dropdown.scroll += dy
	w.clampDrop()
	h.Invalidate()
}

func (w *Workspace) clampDrop() {
	all := float32(len(w.dropdown.rows)) * w.th.Space.NoticeRow
	w.dropdown.scroll = max(0, min(w.dropdown.scroll, all-w.lay.dropRows.Dy()))
}

// paintDrop paints the dropdown under the path, at least as wide as it, so
// that it stays put from one directory's list to the next; as tall as its
// rows or as the window has room for.
func (w *Workspace) paintDrop(c port.Canvas) {
	w.fillOutline(w.host)
	fs := w.fileSide()
	d, title, body, fh := w.dropdown, w.headOf(fs), w.bodyOf(fs), &w.lay.fileHead
	if d != nil && (d.side == paneLeft || d.side == paneRight) {
		title, body, fh = w.lay.head[d.side], w.lay.body[d.side], &w.lay.fileHeads[d.side]
	}
	if !d.open() {
		w.lay.dropR, w.lay.dropRows = port.Rect{}, port.Rect{} // painted no more: presses there are the text's again
		return
	}
	// the menu, too, when the window's size changed or a box took its place
	if !visible(body) || w.shaper == nil || w.modal != nil || d.menu && (d.size != w.size || w.inp != nil || w.comp != nil) || w.menuLost(d) {
		w.closeDrop(w.host) // no file pane to hang it in; or the close modal, which takes the pointer, over it (R95)
		w.lay.dropR, w.lay.dropRows = port.Rect{}, port.Rect{}
		return
	}
	th, sp := &w.th, &w.th.Space
	face := th.UI(view.StepUI, 400)
	longest, widest := "", float32(0)
	if len(d.rows) > 0 {
		// past shapeMax a name is judged by its bytes: one is shaped, not every one
		longest = slices.MaxFunc(d.rows, func(a, b dirRow) int { return cmp.Compare(len(a.text), len(b.text)) }).text
	}
	for _, row := range d.rows[:min(len(d.rows), shapeMax)] {
		widest = max(widest, w.cache.Get(w.shaper, row.text, face).Width)
	}
	next := fh.Next
	wide := max(max(widest, w.cache.Get(w.shaper, longest, face).Width)+2*sp.Pad+sp.Lane, next.X+next.W-sp.Side, 8*sp.Side)
	wide = min(wide, title.Dx()-2*sp.Unit)
	x := min(title.Min.X+sp.Side, title.Max.X-sp.Unit-wide)
	top, rowH, line := title.Max.Y, sp.NoticeRow, sp.Divider
	bot := min(top+float32(max(1, len(d.rows)))*rowH+2*line, w.lay.hint.Min.Y)
	d.shown = d.rows
	box := port.R(x, top, x+wide, bot)
	if d.menu {
		box = w.menuBox(face) // at its point, not under the path
	}
	r := port.R(box.Min.X+line, box.Min.Y+line, box.Max.X-line, box.Max.Y-line)
	w.lay.dropR, w.lay.dropRows = box, r
	w.clampDrop()
	c.Fill(box, th.ControlBorder)
	c.Fill(r, th.Floating)
	c.PushClip(r)
	defer c.Pop()
	for i := int(d.scroll / rowH); i < len(d.rows); i++ {
		y := r.Min.Y + float32(i)*rowH - d.scroll
		if y >= r.Max.Y {
			break
		}
		col, room := th.Text, r.Dx()-sp.Pad-sp.Lane
		if d.rows[i].here {
			c.Fill(port.R(r.Min.X, y, r.Max.X, y+rowH), th.ListRowColor())
		}
		if d.rows[i].name == "" {
			col = th.Secondary
		}
		if k := d.rows[i].key; k != "" {
			kw := w.cache.Get(w.shaper, k, face).Width
			w.labelIn(c, k, face, r.Max.X-sp.Pad-kw, y, rowH, kw, th.Secondary)
			room = r.Dx() - 2*sp.Pad - kw - 3*sp.Gap
		}
		w.labelIn(c, d.rows[i].text, face, r.Min.X+sp.Pad, y, rowH, room, col)
	}
	h, all := r.Dy(), float64(float32(len(d.rows))*rowH)
	if l := view.LayoutScroll(h, sp.Lane, 0, float64(d.scroll), float64(h), all, nil); l.Thumb {
		view.ScrollThumb(c, th, r.Max.X, r.Min.Y, r.Max.Y, l.From/h, l.To/h, false)
	}
}

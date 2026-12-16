package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
)

// ---------------------------------------------------------------- quick open
//
// cmd-P: the input slot (find.go) as kind open over the file pane, a list
// of the workspace's files under it (DECISIONS, "quick open"). The files
// are the index's (SetPaths) as of its last refresh, asked again at every
// open; open tabs and this session's recent files are listed too.

const inputOpen inputKind = 2

// PathsFunc lists the workspace's files as the index has them: names
// relative to the root, slash-separated, sorted. Not fresh: the last list
// at once, if there is one. Fresh: a newer one, or nil if the last is new
// enough. Off the UI goroutine. A name ending in "/" is a collapsed folder
// (ListShort.Folders): one row, whose files are listed once it is opened.
type PathsFunc func(ctx context.Context, fresh bool) ([]string, error)

// ListShort is returned with a list by a PathsFunc whose list is not the
// whole workspace (a folder's walk cut by a cap, untracked folders
// collapsed): the list is taken, and Why is the list's last line.
// Folders: the collapsed folders listed (their names without the "/"), to
// the untracked files in each; choosing one calls Open (off the UI
// goroutine), which makes the next list hold its files.
type ListShort struct {
	Why     string
	Folders map[string]int
	Open    func(ctx context.Context, dir string) error
}

func (e *ListShort) Error() string { return e.Why }

// SetPaths gives the window the file list its quick open asks
// (lookup/serve); nil: none. Any goroutine.
func (w *Workspace) SetPaths(fn PathsFunc) { w.pathsFn.Store(&fn) }

// SetPaths is Workspace.SetPaths.
func (c *Control) SetPaths(fn PathsFunc) { c.w.SetPaths(fn) }

const (
	openRows  = 200 // the most rows built; past it the list says "N more"
	recentCap = 50
)

var errNoIndex = errors.New("No file index — open and recent files only")

// fileIndex is the last file list the index gave (nil: none yet), its
// names folded for matching, and whether a refresh is on its way.
type fileIndex struct {
	paths, lower []string
	err          error
	short        string                                      // why paths is not the whole workspace (ListShort), "" it is
	folders      map[string]int                              // collapsed folders listed (ListShort.Folders)
	openFolder   func(ctx context.Context, dir string) error // ListShort.Open
	asking       bool
	again        bool // asked again while asking: ask once more when the answer lands
	gen          int  // raised by every list or error taken in
}

// quick is one open quick open: the rows for its query, best first.
type quick struct {
	query    string
	gen      int
	rows     []string
	more     int // matches past openRows
	sel, top int // the selected row; the first painted
}

// openQuick is cmd-P: the box over the file pane (the review pane where
// only it is shown) holding the last text, selected; again while open:
// its text selected.
func (w *Workspace) openQuick(h port.Host) {
	if w.inp != nil && w.inp.kind == inputOpen {
		w.inp.ed.SelectRange(paneHost{h}, 0, len(w.inp.ed.Text()))
		return
	}
	w.closeDrop(h)
	pane := paneLeft // where the file will open; the review pane where it alone is shown
	if !visible(w.bodyOf(w.fileSide())) && visible(w.bodyOf(w.listSide())) {
		pane = paneRight
	}
	in := w.openInput(h, inputOpen, pane, w.lastOpen)
	in.open = &quick{gen: -1}
	w.askFiles()
	w.openSync()
	w.syncFocus(h)
}

// askFiles asks the index for its files, unless an answer is on its way.
func (w *Workspace) askFiles() {
	fi := &w.files
	p := w.pathsFn.Load()
	if p == nil || *p == nil {
		fi.paths, fi.lower, fi.err, fi.short = nil, nil, errNoIndex, ""
		fi.gen++
		return
	}
	if fi.asking {
		fi.again = true
		return
	}
	fi.asking, fi.again = true, false
	fn := *p
	w.loader("file list", func() {
		for _, fresh := range []bool{false, true} { // the last list at once, then a newer one
			ps, err := fn(w.life, fresh)
			short := ""
			var folders map[string]int
			var openFolder func(context.Context, string) error
			if ls := (*ListShort)(nil); errors.As(err, &ls) && ps != nil {
				short, folders, openFolder, err = ls.Why, ls.Folders, ls.Open, nil
			}
			var low []string
			if err == nil {
				low = make([]string, len(ps))
				for i, s := range ps {
					low[i] = strings.ToLower(s)
				}
			}
			last := fresh || err != nil // no answer follows this one
			w.post(func(h port.Host) {
				fi.asking = fi.asking && !last
				h.Invalidate() // "refreshing…" goes with asking, whatever the answer
				if last && fi.again {
					defer w.askFiles()
				}
				switch {
				case err != nil:
					fi.err = err // the last list, if any, is still shown
				case ps == nil && fresh:
					return // the last list is new enough
				default:
					fi.paths, fi.lower, fi.err, fi.short = ps, low, nil, short
					fi.folders, fi.openFolder = folders, openFolder
				}
				fi.gen++
				w.openSync()
			})
			if err != nil {
				return
			}
		}
	})
}

// openSync brings the open list to the box's text and the file list. A
// new list for the same text keeps the selected path selected while it is
// listed; new text selects the best row.
func (w *Workspace) openSync() {
	in := w.inp
	if in == nil || in.open == nil {
		return
	}
	o, q := in.open, in.ed.Text()
	if q == o.query && o.gen == w.files.gen {
		return
	}
	keep := ""
	if q == o.query && o.sel < len(o.rows) {
		keep = o.rows[o.sel]
	}
	o.rows, o.more = w.rankFiles(q)
	o.query, o.gen, o.sel = q, w.files.gen, 0
	if i := slices.Index(o.rows, keep); i >= 0 {
		o.sel = i
	}
}

// rankFiles is the files matching q, best first, at most openRows, and
// how many more match. Open tabs first (in strip order), then recent
// files (most recent first), then the rest; in each group a match in the
// base name, then fewer runs, then that order, then shorter, then by name.
func (w *Workspace) rankFiles(q string) ([]string, int) {
	fi := &w.files
	n := len(fi.paths)
	type mark struct{ i, v int } // a tab's or recent file's index in the list; v: tabs 0.. their place, recent 1<<16 + place
	var marks []mark
	var extra []string // tabs and recent files the list lacks
	seen := map[string]bool{}
	add := func(p string, v int) {
		if seen[p] || w.isLib(p) { // an outside file is never listed (libfiles.go)
			return
		}
		seen[p] = true
		i, ok := slices.BinarySearch(fi.paths, p)
		if !ok {
			i = n + len(extra)
			extra = append(extra, p)
		}
		marks = append(marks, mark{i, v})
	}
	for i, t := range w.strip() {
		add(t.path, i)
	}
	for i, p := range w.recent {
		add(p, 1<<16+i)
	}
	slices.SortFunc(marks, func(a, b mark) int { return a.i - b.i })
	fold := strings.IndexFunc(q, unicode.IsUpper) < 0
	if fold {
		q = strings.ToLower(q)
	}
	var keys []uint64
	c := 0 // the next mark: indices are tried in order
	try := func(i int, p, s string) {
		ok, base, runs := subseq(s, q)
		if !ok {
			return
		}
		for c < len(marks) && marks[c].i < i {
			c++
		}
		g, ord := uint64(2), uint64(0)
		if c < len(marks) && marks[c].i == i {
			g, ord = uint64(marks[c].v>>16), uint64(marks[c].v&0xffff)
		}
		// group 2 | not base 1 | runs 6 | order 16 | length 12 | index 21
		k := g<<56 | uint64(1-base)<<55 | uint64(min(runs, 63))<<49 | min(ord, 0xffff)<<33 | uint64(min(len(p), 0xfff))<<21 | uint64(i)
		keys = append(keys, k)
	}
	for i := 0; i < n && i < 1<<21-len(extra); i++ {
		s := fi.paths[i]
		if fold {
			s = fi.lower[i]
		}
		try(i, fi.paths[i], s)
	}
	for j, p := range extra {
		s := p
		if fold {
			s = strings.ToLower(p)
		}
		try(n+j, p, s)
	}
	slices.Sort(keys)
	rows := make([]string, 0, min(len(keys), openRows))
	for _, k := range keys[:min(len(keys), openRows)] {
		i := int(k & (1<<21 - 1))
		if i < n {
			rows = append(rows, fi.paths[i])
		} else {
			rows = append(rows, extra[i-n])
		}
	}
	return rows, len(keys) - len(rows)
}

// subseq reports whether q's runes appear in s in order: base is 1 if
// they do within the base name (after the last slash), and runs counts
// the stretches of consecutive runes of the leftmost match there (else in
// the whole path); 1 if q is there whole. A rune is looked for as its
// whole encoding, so a match always starts at a rune of s.
func subseq(s, q string) (ok bool, base, runs int) {
	if q == "" {
		return true, 1, 0
	}
	runs, from, ok := leftmost(s, q)
	if !ok {
		return false, 0, 0
	}
	slash := strings.LastIndexByte(s, '/')
	if from > slash {
		base, s = 1, s[slash+1:]
	} else if r, _, in := leftmost(s[slash+1:], q); in {
		base, s, runs = 1, s[slash+1:], r
	}
	if runs > 1 && strings.Contains(s, q) {
		runs = 1
	}
	return true, base, runs
}

// leftmost matches q's runes in s, each at its first place after the
// last, and counts the runs; start is where the match begins.
func leftmost(s, q string) (runs, start int, ok bool) {
	i, prev := 0, -1
	for k := 0; k < len(q); {
		if c := q[k]; c < utf8.RuneSelf { // paths are short: a plain loop beats a call per rune
			for i < len(s) && s[i] != c {
				i++
			}
			if i == len(s) {
				return 0, 0, false
			}
			k++
		} else {
			_, sz := utf8.DecodeRuneInString(q[k:])
			j := strings.Index(s[i:], q[k:k+sz])
			if j < 0 {
				return 0, 0, false
			}
			i += j
			k += sz
		}
		if prev < 0 {
			start = i
		}
		if i != prev {
			runs++
		}
		for i++; i < len(s) && !utf8.RuneStart(s[i]); i++ {
		}
		prev = i
	}
	return runs, start, true
}

// openKey is a stroke while quick open has the box: true if it was the
// list's (or a command), false if it goes to the box's text.
func (w *Workspace) openKey(h port.Host, s port.Stroke, id string) bool {
	o := w.inp.open
	ctl := s.Mods == port.ModCtrl && s.Key == port.KeyRune
	switch {
	case s.Key == port.KeyEnter && s.Mods == 0:
		w.openSync()
		if s.Repeat || len(o.rows) == 0 {
			return true // a held enter opens one file; nothing listed opens nothing
		}
		p := o.rows[o.sel]
		if w.openFolderRow(h, p) {
			return true
		}
		w.closeInput(h, false) // the held enter's repeats are ignored until it is let go (find.go, keys down)
		w.openListed(h, p)     // until it shows, typing into the file left is dropped (opening.go)
	case s.Key == port.KeyEscape && s.Mods == 0:
		w.closeInput(h, false)
	case s.Key == port.KeyUp && s.Mods == 0, ctl && s.Rune == 'P':
		w.moveSel(-1)
	case s.Key == port.KeyDown && s.Mods == 0, ctl && s.Rune == 'N':
		w.moveSel(1)
	case id != "" && w.slotKeeps(id):
		w.run(h, id) // the box stays (cmd-P selects its text)
	case id != "":
		w.closeInput(h, false) // as esc, then the command
		w.run(h, id)
	case s.Key == port.KeyTab, s.Key.FNumber() != 0:
	default:
		return false
	}
	return true
}

func (w *Workspace) moveSel(d int) {
	w.openSync()
	if o := w.inp.open; len(o.rows) > 0 {
		o.sel = max(0, min(len(o.rows)-1, o.sel+d))
	}
}

// folderRow: the collapsed folder row p names, without its "/" (ok false:
// p is a file).
func (w *Workspace) folderRow(p string) (dir string, files int, ok bool) {
	dir, ok = strings.CutSuffix(p, "/")
	if !ok {
		return "", 0, false
	}
	files, ok = w.files.folders[dir]
	return dir, files, ok
}

// openFolderRow opens the collapsed folder row p, if it is one: quick open
// stays, its text the folder's name and a slash, and the folder is opened
// off the UI goroutine; its files are listed when that is done. false: p
// is not a folder row.
func (w *Workspace) openFolderRow(h port.Host, p string) bool {
	dir, _, ok := w.folderRow(p)
	if !ok {
		return false
	}
	fi := &w.files
	open := fi.openFolder
	in := w.openInput(h, inputOpen, w.inp.pane, p)
	in.open = &quick{gen: -1}
	in.ed.SelectRange(paneHost{h}, len(p), len(p)) // typing narrows within it
	w.openSync()
	w.syncFocus(h)
	if open == nil {
		return true
	}
	fi.asking = true // "refreshing…" until its files are listed
	w.loader("open folder", func() {
		err := open(w.life, dir)
		w.post(func(h port.Host) {
			fi.asking = false
			h.Invalidate()
			if err != nil {
				fi.err = err
				fi.gen++
				w.openSync()
				return
			}
			w.askFiles()
		})
	})
	return true
}

// openListed opens p, a name under the root, as crumbs open a file.
func (w *Workspace) openListed(h port.Host, p string) {
	w.opened(p)
	w.openFile(h, w.storePath(p), display.SafeLine(p), true)
}

// noteRecent puts name first in the session's recent files: every file
// shown in the file pane (show).
func (w *Workspace) noteRecent(name string) {
	w.recent = slices.DeleteFunc(w.recent, func(p string) bool { return p == name })
	w.recent = slices.Insert(w.recent, 0, name)
	w.recent = w.recent[:min(len(w.recent), recentCap)]
}

// openSay is what quick open's row says on its right.
func (w *Workspace) openSay() (string, port.Color) {
	if w.files.asking && w.files.paths != nil {
		return "refreshing…", w.th.Secondary
	}
	return "", 0
}

// openNote is the list's last line: why it is short, or "" for none.
func (w *Workspace) openNote(o *quick) string {
	fi := &w.files
	switch {
	case o.more > 0 && fi.short != "": // the cut first: a narrow pane cuts the line's end
		return fmt.Sprintf("%s · %d more — type to filter", display.SafeLine(fi.short), o.more)
	case o.more > 0:
		return fmt.Sprintf("%d more — type to filter", o.more)
	case fi.paths == nil && fi.err != nil:
		if fi.err == errNoIndex {
			return fi.err.Error()
		}
		return "no file index: " + display.SafeLine(fi.err.Error())
	case fi.paths == nil && fi.asking:
		return "Indexing workspace files…"
	case len(o.rows) == 0 && fi.short != "":
		return display.SafeLine(fi.short) + " · no file matches"
	case len(o.rows) == 0:
		return "no file matches"
	case fi.short != "":
		return display.SafeLine(fi.short)
	}
	return ""
}

// layQuick lays the list out for the text in the box now (synced first):
// its rect under the box, as many rows as it has and the pane holds, at
// least one; how many file rows it paints (the note, when there is one,
// keeps the last row); and the first, so that the selected row is in
// view. Painting, a press and the wheel all read this one layout.
func (w *Workspace) layQuick() {
	w.lay.quick, w.lay.quickRows = port.Rect{}, 0
	in, box := w.inp, w.lay.inputBox
	if in == nil || in.open == nil || box.Dy() <= 0 {
		return
	}
	w.openSync()
	o, rowH := in.open, w.th.Space.NoticeRow
	note := w.openNote(o) != ""
	n := len(o.rows)
	if note {
		n++
	}
	bottom := w.bodyOf(w.fileSide()).Max.Y
	if in.pane == paneRight {
		bottom = w.bodyOf(w.listSide()).Max.Y
	}
	n = max(1, min(n, int((bottom-box.Max.Y-w.th.Space.Divider)/rowH)))
	w.lay.quick = port.R(box.Min.X, box.Max.Y, box.Max.X, box.Max.Y+float32(n)*rowH+w.th.Space.Divider)
	vis := min(n, len(o.rows))
	if note && vis == n {
		vis = max(0, n-1)
	}
	w.lay.quickRows = vis
	o.top = max(0, min(o.top, o.sel, len(o.rows)-vis), o.sel-vis+1)
}

// paintQuick paints the list over the file pane: each row the base name,
// then its directory, dimmer, which is cut first; the selected row tinted.
func (w *Workspace) paintQuick(c port.Canvas) {
	w.layQuick()
	r := w.lay.quick
	if r.Dy() <= 0 {
		return
	}
	o, th, sp := w.inp.open, &w.th, &w.th.Space
	rowH := sp.NoticeRow
	c.Fill(r, th.Floating)
	c.Fill(port.R(r.Min.X, r.Max.Y-sp.Divider, r.Max.X, r.Max.Y), th.Hairline)
	y, room := r.Min.Y, r.Dx()-2*sp.Pad
	for i := o.top; i < o.top+w.lay.quickRows; i++ {
		if i == o.sel {
			c.Fill(port.R(r.Min.X, y, r.Max.X, y+rowH), th.ListRowColor())
		}
		p := display.SafeLine(o.rows[i])
		folder, files, isFolder := w.folderRow(o.rows[i])
		if isFolder {
			p = display.SafeLine(folder)
		}
		name, dir := p, ""
		if k := strings.LastIndexByte(p, '/'); k >= 0 {
			name, dir = p[k+1:], p[:k]
		}
		if isFolder {
			name = fmt.Sprintf("%s/ (%d files, untracked)", name, files)
		}
		x := r.Min.X + sp.Pad
		x += w.label(c, name, x, y, rowH, room, th.Text) + sp.Gap
		w.label(c, dir, x, y, rowH, r.Max.X-sp.Pad-x, th.Secondary)
		y += rowH
	}
	if note := w.openNote(o); note != "" && y < r.Max.Y-sp.Divider {
		w.label(c, note, r.Min.X+sp.Pad, y, rowH, room, th.Secondary)
	}
}

// pressQuick is a press in the list: a file row painted in the last
// frame opens its file; the note, padding and anything else do nothing.
func (w *Workspace) pressQuick(h port.Host, e port.PointerEvent) {
	o := w.inp.open
	k := int((e.Pos.Y - w.lay.quick.Min.Y) / w.th.Space.NoticeRow)
	if e.Clicks > 1 || e.Pos.Y < w.lay.quick.Min.Y || k >= w.lay.quickRows || o.top+k >= len(o.rows) {
		return
	}
	p := o.rows[o.top+k]
	w.jumped = true // the rest of the click does nothing
	if w.openFolderRow(h, p) {
		return
	}
	w.closeInput(h, false)
	w.openListed(h, p)
}

// scrollQuick moves the list's view by a wheel's rows, within the rows
// the last frame painted (a list that fits whole does not move); the
// selection stays where it is unless it would leave the view.
func (w *Workspace) scrollQuick(dy float32) {
	o, vis := w.inp.open, w.lay.quickRows
	if vis <= 0 {
		return
	}
	o.top = max(0, min(o.top+int(dy/w.th.Space.NoticeRow), len(o.rows)-vis))
	o.sel = max(o.top, min(o.sel, o.top+vis-1))
}

// QuickRows is the open quick open's rows and the selected one (nil, -1:
// none open), brought up to date first (tests and scripts).
func (w *Workspace) QuickRows() ([]string, int) {
	if w.openSync(); w.inp == nil || w.inp.open == nil {
		return nil, -1
	}
	return w.inp.open.rows, w.inp.open.sel
}

// firstLine is the first line of pasted text s that is not empty, without
// its line break (\n, \r\n or a lone \r): what a one-line box (quick
// open, go to line) takes from a paste. A path copied from a terminal or a
// list ends in a line break, or starts with one; a second line is another
// path or a line number, never part of this one, so it is left out rather
// than run on into the first.
func firstLine(s string) string {
	for s != "" {
		i := strings.IndexAny(s, "\r\n")
		if i < 0 {
			return s
		}
		if i > 0 {
			return s[:i]
		}
		s = s[1:]
	}
	return ""
}

package embed

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui"
)

// What Options.StateDir keeps (DECISIONS.md, "Session state"): session.json
// (the tabs, below), marks.json (reviewdoc.FileStore's format) and, with
// the Editor's own Book, comments/<hash>-<name>/comments.jsonl (the
// comments journal), as dt keeps them; lock is held while an Editor has
// them.

// sessionVersion is session.json's format. A later format that only adds
// fields keeps it (a reader ignores what it does not know); one this
// version cannot read raises it.
const sessionVersion = 1

type sessionFile struct {
	Version int            `json:"version"`
	Sides   []ui.SideState `json:"sides"` // the file side's tabs and the one shown (tabs-a: results are not kept)
	// Added by tabs-a, version 1 still (an older file has neither: the
	// keys in the file side; an older build ignores them).
	// Read leniently (raw): a wrong type drops that field, never the tabs.
	Focus  json.RawMessage `json:"focus,omitempty"`  // the side with the keys: 0 the first, 1 the second
	Review json.RawMessage `json:"review,omitempty"` // the review tab was open; not relied on
	// Added by tabs-d, version 1 still (sides[1] is the second side's
	// files; an older build reads sides[0] only and ignores these).
	Bottom      json.RawMessage `json:"bottom,omitempty"`      // the second side below the first
	Share       json.RawMessage `json:"share,omitempty"`       // the first side's share of the width (height, bottom)
	ReviewSide  json.RawMessage `json:"reviewSide,omitempty"`  // the side the review's tab is in (or was, closed)
	ReviewIndex json.RawMessage `json:"reviewIndex,omitempty"` // open: the number of kept tabs before it in its side
}

const (
	saveAfter      = time.Second // a change is written at most this long after it
	maxSessionSize = 4 << 20
)

// session is an Editor's kept state; nil: memory only.
type session struct {
	dir    string
	unlock func()
	tk     *holder // our ticket on StateDir's owner (owner.go): every write is a job on its queue

	finalKept atomic.Bool // Close's last capture is in session.json

	pending atomic.Bool // a save is due (poke)

	wmu   sync.Mutex // writes, one at a time (never held by the UI goroutine)
	wrote uint64     // the newest capture written (wmu)

	mu      sync.Mutex
	gen     uint64          // captures taken
	stopped bool            // the last capture was taken (close)
	ferr    error           // the last write's failure, nil once one lands
	told    bool            // ferr was said
	saved   []ui.TabState   // the tabs read at New, in order
	active  string          // the tab shown then
	focus   int             // the side with the keys then (0, 1)
	focused bool            // the reopen has put focus back (or yielded): from now the view's side is kept
	unput   map[string]bool // read at New, caret not put back yet: kept as read
	// second: the second side's tabs read at New and the one shown, and
	// the layout then; kept as read until put back (sidesPut).
	second   ui.SideState
	layout   ui.SidesLayout
	sidesPut bool
}

// stateDir checks o.StateDir and makes it: "" keeps nothing. One that
// cannot be made gives "" and says why in notes; one inside the
// workspace is the host's error.
func stateDir(o Options, root string, local bool) (string, []string, error) {
	if o.StateDir == "" {
		return "", nil, nil
	}
	dir := filepath.Clean(o.StateDir)
	if !filepath.IsAbs(dir) {
		return "", nil, fmt.Errorf("embed: Options.StateDir must be an absolute path, not %q", o.StateDir)
	}
	inside := func(d string) bool {
		for _, r := range []string{filepath.Clean(o.Root), root} {
			if _, in := under(r, d); in || d == r {
				return true
			}
		}
		return false
	}
	real := ""
	if local {
		// Refused before anything is made inside the tree: by its text,
		// then by what it names (StateOutside, by identity at each level:
		// another case, a link; where it would be made if it is not there
		// yet; no directory is listed, which a wide one above the root
		// would make slow on the host's thread). The path it resolves is
		// the one every later read and write uses (R23).
		if inside(dir) {
			return "", nil, fmt.Errorf("embed: Options.StateDir %s is inside the workspace, which the agent writes", dir)
		}
		d, err := changeset.StateOutside(root, dir)
		switch {
		case errors.Is(err, changeset.ErrStateInTree):
			return "", nil, fmt.Errorf("embed: Options.StateDir: %w", err)
		case err == nil:
			real = d
		} // the disk's errors: MkdirAll says them as a note
	}
	if err := diskguard.MkdirAll(dir, 0o700); err != nil {
		return "", []string{fmt.Sprintf("state not kept (%v)", err)}, nil
	}
	if !local {
		// Files elsewhere (Options.Store), state on this disk all the
		// same: resolved as the local case does (RealPath, one name at a
		// time, nothing listed), so a link and its target are one
		// StateDir (its lock, its marks writer) in every mode.
		if d, err := changeset.RealPath(dir); err == nil {
			real = d
		}
	}
	if local && real == "" { // the disk refused it before it was made
		d, err := changeset.StateOutside(root, dir)
		if err != nil {
			return "", nil, fmt.Errorf("embed: Options.StateDir: %w", err)
		}
		real = d
	}
	if real != "" {
		dir = real
	}
	return dir, nil, nil
}

// The Editors of this process that hold a StateDir, by its identity
// (stateKey: any spelling of the folder is one StateDir): the newest
// ticket on its owner (owner.go) not sealed yet. One that is closing
// (Close, Sleep) hands the state on: a New made meanwhile waits for its
// seal (Done) or release (handWait at most, off the host's thread), so
// waking right after Sleep returns gets the whole state.
var holders = struct {
	sync.Mutex
	m map[string]*holder
}{m: map[string]*holder{}}

// holder is a hold on a host's Book (bookhold.go) or a ticket on a
// StateDir's owner (o set; owner.go).
type holder struct {
	closing  bool
	released chan struct{}

	o      *stateOwner // StateDir's owner; nil for a host's Book
	key    string
	dir    string         // StateDir as this Editor spells it (the journal's names are under it)
	sealed bool           // Done or the release: none of its jobs runs from now (holders' lock)
	past   map[string]int // writes past their last look (land), by file (holders' lock)
	left   bool
	report func(what string, r any, stack []byte) // a panic in one of its jobs (R100)
}

const (
	handNow  = time.Second      // New waits this long on the host's thread for an Editor closing
	handWait = 30 * time.Second // then this long off it
)

// errHanding: an Editor of this process was still letting go of StateDir
// when take gave up waiting, or the disk had not finished its last write.
var errHanding = errors.New("the previous editor did not let go of the state in time")

// letGo marks e's hold on its StateDir as closing (Close, Sleep).
func (e *Editor) letGo() {
	holders.Lock()
	if e.hold != nil {
		e.hold.closing = true
	}
	holders.Unlock()
}

// sweep removes what a write of the session left when it did not finish
// (a crash): loadBook, off the host's thread (it lists StateDir), before
// ready; the session is written only after it.
// On the owner's queue (loadBook's job): no write of the session is
// under way meanwhile.
func (s *session) sweep() {
	if s == nil {
		return
	}
	s.tk.o.sweepSession()
}

// openState reads the tabs kept in dir, which take took for e (or did
// not: err; then nil, memory only, said in notes).
func (e *Editor) openState(dir string, unlock func(), err error) (*session, []ui.TabState, int, []string) {
	switch {
	case errors.Is(err, comments.ErrLocked):
		return nil, nil, -1, []string{"state open in another editor: memory only"}
	case err != nil:
		return nil, nil, -1, []string{fmt.Sprintf("state not kept (%v)", err)}
	}
	holders.Lock()
	tk := e.hold // take's ticket
	holders.Unlock()
	s := &session{dir: dir, unlock: unlock, tk: tk, unput: map[string]bool{}, second: ui.SideState{Active: -1}, layout: ui.SidesLayout{Share: 0.5, ReviewSide: 1}, sidesPut: true}
	name := filepath.Join(dir, "session.json")
	var notes []string
	var f sessionFile
	data, err := gitobj.ReadRegular(nil, name, maxSessionSize, false)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return s, nil, -1, nil
	case err != nil:
		notes = append(notes, fmt.Sprintf("the tabs could not be read (%v)", err))
	case json.Unmarshal(data, &f) != nil || f.Version < 1:
		notes = append(notes, "tabs file damaged: none reopened")
	case f.Version > sessionVersion:
		notes = append(notes, "tabs file from newer kaagaz: none reopened")
	case len(f.Sides) > 0:
		s.sidesPut = false
		var fo int
		if json.Unmarshal(f.Focus, &fo) == nil && fo == 1 {
			s.focus = 1 // anything else, a wrong type too: the file side
		}
		s.second = secondSide(f)
		_ = json.Unmarshal(f.Bottom, &s.layout.Bottom) // each read alone: a wrong type drops that field only
		_ = json.Unmarshal(f.Share, &s.layout.Share)
		_ = json.Unmarshal(f.ReviewSide, &s.layout.ReviewSide)
		_ = json.Unmarshal(f.ReviewIndex, &s.layout.ReviewIndex)
		var open bool // "review": false is a closed tab; anything else (absent: an older file) open
		s.layout.ReviewClosed = json.Unmarshal(f.Review, &open) == nil && !open
		side := f.Sides[0]
		seen := map[string]bool{}
		for i, t := range side.Tabs {
			if seen[t.Path] || !filepath.IsLocal(filepath.FromSlash(t.Path)) || path.Clean(t.Path) != t.Path {
				continue // a tab is a workspace name
			}
			seen[t.Path] = true
			s.saved = append(s.saved, t)
			s.unput[t.Path] = true
			if i == side.Active {
				s.active = t.Path
			}
		}
	}
	act := slices.IndexFunc(s.saved, func(t ui.TabState) bool { return t.Path == s.active })
	tabs := slices.Clone(s.saved)
	for _, t := range s.second.Tabs { // the second side's files are read too: PutSides places them
		if !slices.ContainsFunc(tabs, func(u ui.TabState) bool { return u.Path == t.Path }) {
			tabs = append(tabs, t)
			s.unput[t.Path] = true // not put back yet (a waiter on the reopen waits for these too)
		}
	}
	return s, tabs, act, notes
}

// secondSide is f's second side, its tabs workspace names each once.
func secondSide(f sessionFile) ui.SideState {
	out := ui.SideState{Active: -1}
	if len(f.Sides) < 2 {
		return out
	}
	seen := map[string]bool{}
	for i, t := range f.Sides[1].Tabs {
		if seen[t.Path] || !filepath.IsLocal(filepath.FromSlash(t.Path)) || path.Clean(t.Path) != t.Path {
			continue
		}
		seen[t.Path] = true
		if i == f.Sides[1].Active {
			out.Active = len(out.Tabs)
		}
		out.Tabs = append(out.Tabs, t)
	}
	return out
}

// say puts the line in State.Note now and in the view's strip once there
// is a workspace.
func (e *Editor) say(notes []string) {
	if len(notes) == 0 {
		return
	}
	e.sayLine("session: " + strings.Join(notes, "; "))
}

// sayLine shows line as the editor's one-line note (State.Note, EvNote,
// the workspace's strip).
func (e *Editor) sayLine(line string) {
	line = display.SafeLine(line)
	e.cl.mu.Lock()
	e.cl.cur.Note = line
	e.cl.mu.Unlock()
	e.post(Event{Kind: EvNote})
	e.cl.do(func(_ port.Host, ws *ui.Workspace) { ws.Say(line) })
}

// reopen reopens the tabs read at New: the one shown first (it makes the
// workspace, unless a host's Open made it already), then the others, each
// at its place in the strip (ui.Config.Reserve). It takes no request to
// show a file: a host's Open made meanwhile is shown, and nothing takes
// the keyboard.
func (e *Editor) reopen(tabs []ui.TabState, active int) {
	type outcome struct {
		i   int
		err error
	}
	var (
		mu     sync.Mutex
		missed []string
		loaded []int
	)
	miss := func(i int, why string) {
		mu.Lock()
		missed = append(missed, fmt.Sprintf("%s (%s)", tabs[i].Path, why))
		mu.Unlock()
		e.state.put(tabs[i].Path)
	}
	order := make([]int, 0, len(tabs))
	if active >= 0 {
		order = append(order, active)
	}
	for i := range tabs {
		if i != active {
			order = append(order, i)
		}
	}
	ws, err := e.workspace() // made by New's load (makeWorkspace), with no file open
	if ws == nil {
		if err != nil {
			for _, i := range order {
				miss(i, err.Error())
			}
		}
		return // closed: the tabs not put back are kept as read
	}
	// The tab shown last time first, alone: it lands in the empty
	// workspace's place and is shown (a host's Open shown meanwhile keeps
	// the screen: it was asked later). Then the others, as tabs only.
	rest := order
	for len(rest) > 0 {
		i := rest[0]
		rest = rest[1:]
		if why := e.gone(tabs[i].Path); why != "" {
			miss(i, why)
			continue
		}
		err := ws.Load(e.ctx, tabs[i].Path)
		if e.ctx.Err() != nil {
			return // closed: the tabs not put back are kept as read
		}
		if err != nil {
			miss(i, err.Error())
			continue
		}
		mu.Lock()
		loaded = append(loaded, i)
		mu.Unlock()
		break
	}
	e.reopening.Store(false) // the workspace is made, or none of the tabs could be
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, i := range rest {
		wg.Add(1)
		safego.Go("embed: reopening a tab", e.panicked, func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if why := e.gone(tabs[i].Path); why != "" {
				miss(i, why)
				return
			}
			if err := ws.Load(e.ctx, tabs[i].Path); err != nil {
				if e.ctx.Err() == nil {
					miss(i, err.Error())
				}
				return
			}
			mu.Lock()
			loaded = append(loaded, i)
			mu.Unlock()
		})
	}
	wg.Wait()
	if e.ctx.Err() != nil {
		return
	}
	slices.Sort(loaded)
	if len(missed) > 0 {
		n := len(missed)
		if n > 3 {
			missed = append(missed[:3], fmt.Sprintf("and %d more", n-3))
		}
		e.say([]string{fmt.Sprintf("%d not reopened: %s", n, strings.Join(missed, ", "))})
	}
	e.cl.do(func(_ port.Host, ws *ui.Workspace) {
		for _, i := range loaded {
			ws.PutBack(tabs[i])
			e.state.put(tabs[i].Path)
		}
		e.state.putSides(ws)
		if !e.cl.early { // the person acted before the view had a workspace: his wins
			ws.PutKeysSide(e.state.keysSide())
		}
		e.state.focusPut()
		ws.EndReserve() // a tab not reopened frees its place
		e.poke()
	})
}

// gone is why the file named rel cannot be reopened, "" if it can. A name
// whose real path is outside the workspace (through a symlink) is not
// reopened. (Open does not check this: DECISIONS.md.)
func (e *Editor) gone(rel string) string {
	p := e.storePath(rel)
	if e.local {
		if c, err := canonicalPath(p); err == nil {
			if _, in := under(e.real, c); !in { // reopen runs after loadBook found it
				return "outside the workspace"
			}
		}
	}
	id, err := e.store.Stat(e.ctx, p)
	switch {
	case err != nil:
		return err.Error()
	case !id.Exists:
		return "gone"
	}
	return ""
}

// putSides puts the second side and the layout back (UI goroutine).
func (s *session) putSides(ws *ui.Workspace) {
	if s == nil {
		return
	}
	s.mu.Lock()
	first := make([]string, 0, len(s.saved))
	for _, t := range s.saved {
		first = append(first, t.Path)
	}
	second, l := s.second, s.layout
	s.sidesPut = true
	s.mu.Unlock()
	ws.PutSides(first, second, l)
}

// keysSide is the side with the keys as read at New (0 with no session).
func (s *session) keysSide() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.focus
}

// focusPut marks the side with the keys as put back (or yielded): from now
// on the view's side is what is kept.
func (s *session) focusPut() {
	s.mu.Lock()
	s.focused = true
	s.mu.Unlock()
}

// put marks a tab read at New as reopened (or not to be): from now on its
// place is what the view has.
func (s *session) put(path string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	delete(s.unput, path)
	s.mu.Unlock()
}

// poke says the tabs may have moved: they are written within saveAfter.
// UI goroutine.
func (e *Editor) poke() {
	s := e.state
	if s == nil || !s.pending.CompareAndSwap(false, true) {
		return
	}
	time.AfterFunc(saveAfter, func() { // the timer's goroutine: guarded as safego.Go's are
		defer safego.Catch("embed: the session's timer", e.panicked)
		e.cl.do(func(_ port.Host, ws *ui.Workspace) {
			s.pending.Store(false)
			data, gen, ok := s.capture(ws.TabsState(), ws.KeysSide(), ws.LayoutState(), false)
			if ok { // off the UI goroutine; final's write waits for it (wmu)
				safego.Go("embed: writing the session", e.panicked, func() {
					if s.write(data, gen) != nil && s.failNew() {
						e.say([]string{fmt.Sprintf("the tabs could not be saved (%v)", s.failed())})
					}
				})
			}
		})
	})
}

// capture is the file for the view's tabs: those read at New and not put
// back yet keep their place and caret as read. last: the final capture
// (close); none is taken after it.
func (s *session) capture(sides []ui.SideState, focus int, l ui.SidesLayout, last bool) ([]byte, uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return nil, 0, false
	}
	s.stopped = last
	now := ui.SideState{Active: -1}
	if len(sides) > 0 {
		now = sides[0]
	}
	second := ui.SideState{Active: -1}
	if len(sides) > 1 {
		second = sides[1]
	}
	if len(sides) == 0 || !s.sidesPut { // the second side and the review not put back yet: as read, and its files not the first's
		second, l = s.second, s.layout
		first := map[string]bool{}
		for _, t := range s.saved {
			first[t.Path] = true
		}
		var keep []ui.TabState
		for _, t := range now.Tabs {
			if first[t.Path] || !slices.ContainsFunc(second.Tabs, func(u ui.TabState) bool { return u.Path == t.Path }) {
				keep = append(keep, t)
			}
		}
		if now.Active >= 0 && now.Active < len(now.Tabs) {
			act := now.Tabs[now.Active].Path
			now.Active = slices.IndexFunc(keep, func(t ui.TabState) bool { return t.Path == act })
		}
		now.Tabs = keep
	}
	shownNow := ""
	if now.Active >= 0 && now.Active < len(now.Tabs) {
		shownNow = now.Tabs[now.Active].Path
	}
	side := ui.SideState{Active: -1}
	add := func(t ui.TabState) {
		if t.Path == shownNow || shownNow == "" && t.Path == s.active {
			side.Active = len(side.Tabs)
		}
		side.Tabs = append(side.Tabs, t)
	}
	// The strip's order as it is; a tab read at New not in it yet (its
	// file still being read) goes where its reserved place puts it:
	// before the first tab that is not one read at New, or read after it.
	at := map[string]int{}
	for i, t := range s.saved {
		at[t.Path] = i
	}
	inStrip := map[string]bool{}
	for _, t := range now.Tabs {
		inStrip[t.Path] = true
	}
	var waiting []ui.TabState
	for _, t := range s.saved {
		if s.unput[t.Path] && !inStrip[t.Path] {
			waiting = append(waiting, t)
		}
	}
	for _, t := range now.Tabs {
		i, read := at[t.Path]
		for len(waiting) > 0 && (!read || at[waiting[0].Path] < i) {
			add(waiting[0])
			waiting = waiting[1:]
		}
		if s.unput[t.Path] && read {
			t = s.saved[i] // its caret not put back yet: as read
		}
		add(t)
	}
	for _, t := range waiting {
		add(t)
	}
	if !s.focused {
		focus = s.focus // the reopen has not put it back yet: as read, like the tabs not put back
	}
	raw := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	f := sessionFile{Version: sessionVersion, Sides: []ui.SideState{side}, Focus: json.RawMessage(strconv.Itoa(focus)), Review: raw(!l.ReviewClosed)}
	if len(second.Tabs) > 0 || l.Bottom || l.ReviewSide == 0 || l.ReviewIndex != 0 || l.Share != 0.5 && l.Share != 0 { // a default layout adds nothing (job A's file)
		if len(second.Tabs) > 0 {
			f.Sides = append(f.Sides, second)
		}
		f.Bottom, f.Share, f.ReviewSide, f.ReviewIndex = raw(l.Bottom), raw(l.Share), raw(l.ReviewSide), raw(l.ReviewIndex)
	}
	data, err := json.Marshal(f)
	if err != nil {
		return nil, 0, false
	}
	s.gen++
	return data, s.gen, true
}

// write replaces session.json with data atomically (a temporary file,
// synced, renamed, the directory synced), unless a newer capture was
// written already.
func (s *session) write(data []byte, gen uint64) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if gen <= s.wrote {
		return nil
	}
	s.wrote = gen
	err := s.replace(data)
	s.mu.Lock()
	s.ferr = err
	if err == nil {
		s.told = false
	}
	s.mu.Unlock()
	return err
}

// replace is a job on the owner's queue (owner.go): dropped once Done has
// sealed our ticket, which is looked at again just before the rename.
func (s *session) replace(data []byte) error {
	return s.tk.do("session.json", func(func() bool) error {
		return s.tk.o.replaceSession(s.tk, data)
	})
}

// final writes the last capture (close): the view is gone, so ws is this
// goroutine's alone. ws nil or with no file: the tabs read stay.
func (s *session) final(ws *ui.Workspace) error {
	if s == nil {
		return nil
	}
	var sides []ui.SideState
	focus := s.keysSide() // no workspace: as read
	s.mu.Lock()
	l, put := s.layout, s.sidesPut
	s.mu.Unlock()
	if ws != nil && (ws.HasFile() || put) { // no file yet while reopening: the tabs and sides as read
		sides, focus, l = ws.TabsState(), ws.KeysSide(), ws.LayoutState()
	}
	if data, gen, ok := s.capture(sides, focus, l, true); ok {
		if s.write(data, gen) == nil {
			s.finalKept.Store(true)
		}
	}
	return s.failed()
}

// failed is the last write's failure, nil if it landed (or none ran).
func (s *session) failed() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ferr
}

// failNew reports whether the last failure is yet to be said (once until
// a write lands again).
func (s *session) failNew() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.told
	s.told = s.ferr != nil
	return s.ferr != nil && !was
}

// release lets another Editor have the state.
func (s *session) release() {
	if s != nil {
		s.unlock()
	}
}

// ---------------------------------------------------------------- marks

// openMarks is marks.json under StateDir (reviewdoc.FileStore). A file
// that cannot be read (damaged, newer, unreadable) does not stop the
// editor: it is moved aside first (marks.json.unread-TIME, never read as
// "no marks" and overwritten) and the editor starts with none, saying so.
// If it cannot be moved, the marks are kept in memory only.
func openMarks(path string) (reviewdoc.Store, string) { return openMarksIn(path, nil) }

// openMarksIn is openMarks through root, the owner's folder (taken), when
// not nil.
func openMarksIn(path string, root *os.Root) (reviewdoc.Store, string) {
	if root != nil {
		// through the owner's folder handle (os.Root): the marks' writer
		// writes into this folder only, never one made later at its path
		m := reviewdoc.OpenRootFileStore(root, path)
		_, err := m.Marks("")
		if err == nil {
			return m, ""
		}
		to := fmt.Sprintf("%s.unread-%s", filepath.Base(path), time.Now().UTC().Format("20060102T150405.000000000"))
		if rerr := m.MoveAside(to); rerr != nil {
			return reviewdoc.NewMemStore(), fmt.Sprintf("review marks not read (%v): memory only", err)
		}
		return m, fmt.Sprintf("review marks not read (%v): none loaded, file moved to %s", err, to)
	}
	// StateDir is made and resolved already (stateDir: StateOutside, no
	// directory listed): the store is opened on that path as it is, on
	// New's thread with nothing listed (R102).
	// The folder is StateDir (stateDir made it); made again if missing,
	// which lists nothing: a folder that cannot be made keeps the marks in
	// memory, said in one line.
	if err := diskguard.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return reviewdoc.NewMemStore(), fmt.Sprintf("review marks kept in memory only (%v)", err)
	}
	m := reviewdoc.OpenResolvedFileStore(path)
	_, err := m.Marks("")
	if err == nil {
		return m, ""
	}
	to := fmt.Sprintf("%s.unread-%s", path, time.Now().UTC().Format("20060102T150405.000000000"))
	if rerr := diskguard.Rename(path, to); rerr != nil {
		return reviewdoc.NewMemStore(), fmt.Sprintf("review marks not read (%v): memory only", err)
	}
	return m, fmt.Sprintf("review marks not read (%v): none loaded, file moved to %s", err, filepath.Base(to))
}

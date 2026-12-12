package embed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui"
)

// ---------------------------------------------------------------- helpers

// tabs is the view's tabs (ui.TabsState's one side), read on the UI
// goroutine.
func (r *rig) tabs() ui.SideState {
	var s []ui.SideState
	r.sf.on(func(port.Client, port.Host) {
		if ws := r.ed.cl.ws.Load(); ws != nil {
			s = ws.TabsState()
		}
	})
	if len(s) == 0 {
		return ui.SideState{Active: -1}
	}
	return s[0]
}

func tabPaths(s ui.SideState) []string {
	var out []string
	for _, t := range s.Tabs {
		out = append(out, t.Path)
	}
	return out
}

// reopened waits until every tab read at New is put back (or given up).
func (r *rig) reopened() ui.SideState {
	r.t.Helper()
	// A hang guard, not a budget: putting n tabs back lists each one's
	// directory, so 200 in one directory took 0.25 s alone and over 15 s
	// beside a dozen busy test processes (TestStateDirManyAndOddPaths).
	waitForUpTo(r.t, "the tabs put back", 2*time.Minute, func() bool {
		if r.ed.ctx.Err() != nil {
			return true
		}
		select {
		case <-r.ed.ready:
		default:
			return false
		}
		if r.ed.reopening.Load() {
			return false
		}
		s := r.ed.state
		if s == nil {
			return true
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.unput) == 0 && s.sidesPut && s.focused
	})
	r.settle()
	return r.tabs()
}

func (r *rig) tab(path string) ui.TabState {
	r.t.Helper()
	for _, t := range r.tabs().Tabs {
		if t.Path == path {
			return t
		}
	}
	r.t.Fatalf("no tab %s in %v", path, tabPaths(r.tabs()))
	return ui.TabState{}
}

func lines(n int, f string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, f+"\n", i+1)
	}
	return b.String()
}

func writeFile(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// sessionOf reads session.json.
func sessionOf(t *testing.T, dir string) ui.SideState {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f sessionFile
	if err := json.Unmarshal(data, &f); err != nil || f.Version != sessionVersion || len(f.Sides) != 1 {
		t.Fatalf("session.json %q: %v", data, err)
	}
	return f.Sides[0]
}

func putSession(t *testing.T, dir string, side ui.SideState) {
	t.Helper()
	data, _ := json.Marshal(sessionFile{Version: sessionVersion, Sides: []ui.SideState{side}})
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Best-effort StateDir cleanup (embed/DECISIONS.md, cd1fd1c8a): a write
// may still land after Done, so t.TempDir fails RemoveAll cleanup races.
func stateTempDir(t *testing.T) string {
	t.Helper()
	base, err := os.MkdirTemp("", "kgzstate")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	return filepath.Join(base, "state")
}

func stateRoot(t *testing.T) (root, dir string) {
	root = localRoot(t)
	writeFile(t, root, "c.go", lines(300, "var c%d = 0"))
	return root, stateTempDir(t)
}

// ---------------------------------------------------------------- promise 1

// The same StateDir and worktree give the same tabs, the one shown, each
// caret and scroll, the comments and (marks: TestMarks*) back.
func TestStateDirPutsTheSessionBack(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	r.open("c.go", Lines{From: 200, To: 200})
	r.comment("a.go", Lines{From: 3, To: 3}, "keep me")
	r.open("b.go", Lines{From: 2, To: 2})
	r.settle()
	before := r.tabs()
	c := before.Tabs[slices.Index(tabPaths(before), "c.go")]
	if c.Line != 199 || c.Top == 0 {
		t.Fatalf("c.go before: %+v", c)
	}
	r.closeNow()

	r2 := newRig(t, Options{Root: root, StateDir: dir})
	after := r2.reopened()
	if !slices.Equal(tabPaths(after), []string{"a.go", "c.go", "b.go"}) || after.Tabs[after.Active].Path != "b.go" {
		t.Fatalf("tabs after %v (shown %d), before %v", tabPaths(after), after.Active, tabPaths(before))
	}
	for i := range before.Tabs {
		if b, a := before.Tabs[i], after.Tabs[i]; b.Line != a.Line || b.Col != a.Col || b.Top != a.Top {
			t.Errorf("tab %s: before %+v after %+v", b.Path, b, a)
		}
	}
	if s := r2.state("the draft", func(s State) bool { return s.Drafts == 1 }); s.Path != "b.go" {
		t.Fatalf("shown %q", s.Path)
	}
	if r2.ed.State().Note != "" {
		t.Fatalf("a note on a clean reopen: %q", r2.ed.State().Note)
	}
	r2.closeNow()
	if err := r2.ed.Err(); err != nil {
		t.Fatalf("Err with the comments kept in StateDir: %v", err)
	}
}

// ---------------------------------------------------------------- promise 2

func TestStateDirFilesChangedOrGone(t *testing.T) {
	root, dir := stateRoot(t)
	writeFile(t, root, "d.go", lines(50, "var d%d = 0"))
	writeFile(t, root, "e.go", lines(50, "var e%d = 0"))
	writeFile(t, root, "f.go", lines(50, "var f%d = 0"))
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("b.go", Lines{})
	r.open("c.go", Lines{From: 100, To: 100}) // lines inserted above
	r.open("d.go", Lines{From: 40, To: 40})   // shortened to 3 lines
	r.open("e.go", Lines{})                   // deleted
	r.open("f.go", Lines{})                   // renamed
	r.open("a.go", Lines{From: 3, To: 3})
	r.closeNow()

	writeFile(t, root, "c.go", lines(7, "// new %d")+lines(300, "var c%d = 0"))
	writeFile(t, root, "d.go", lines(3, "var d%d = 0"))
	os.Remove(filepath.Join(root, "e.go"))
	os.Rename(filepath.Join(root, "f.go"), filepath.Join(root, "g.go"))

	r2 := newRig(t, Options{Root: root, StateDir: dir})
	after := r2.reopened()
	if !slices.Equal(tabPaths(after), []string{"b.go", "c.go", "d.go", "a.go"}) {
		t.Fatalf("tabs %v", tabPaths(after))
	}
	if c := r2.tab("c.go"); c.Line != 99+7 || c.Text != "var c100 = 0" {
		t.Errorf("c.go: the caret's line moved down 7, caret at %+v", c)
	}
	if d := r2.tab("d.go"); d.Line != 3 { // the last line
		t.Errorf("d.go shortened to 3 lines: caret %+v", d)
	}
	note := r2.state("the note", func(s State) bool { return s.Note != "" }).Note
	if !strings.Contains(note, "e.go (gone)") || !strings.Contains(note, "f.go (gone)") || strings.Count(note, "\n") > 0 {
		t.Fatalf("note %q", note)
	}
}

// A file that became binary, or too large, since: what an Open of it
// would do, and nothing else stops.
func TestStateDirFileBinaryOrHuge(t *testing.T) {
	root, dir := stateRoot(t)
	putSession(t, dir, ui.SideState{Tabs: []ui.TabState{{Path: "bin.dat", Line: 3}, {Path: "huge.txt", Line: 2}, {Path: "a.go", Line: 2, Text: "func One() int {"}}, Active: 0})
	writeFile(t, root, "bin.dat", "\x00\x01\x02\xff\xfe"+strings.Repeat("\x00", 4096))
	writeFile(t, root, "huge.txt", strings.Repeat("x\n", 9<<20))
	r := newRig(t, Options{Root: root, StateDir: dir})
	after := r.reopened()
	if !slices.Contains(tabPaths(after), "a.go") {
		t.Fatalf("tabs %v", tabPaths(after))
	}
	if r.tab("a.go").Line != 2 {
		t.Fatalf("a.go %+v", r.tab("a.go"))
	}
	t.Logf("tabs %v note %q", tabPaths(after), r.ed.State().Note)
}

// ---------------------------------------------------------------- promise 3

// Every damage of session.json opens the editor, empty where unreadable,
// with one line: truncation at every byte, and the rest.
func TestStateDirDamagedSessionFile(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{From: 3, To: 3})
	r.open("b.go", Lines{})
	r.closeNow()
	good, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	canon, _ := filepath.EvalSymlinks(root)
	for n := 0; n < len(good); n++ { // openState alone: every cut
		os.WriteFile(filepath.Join(dir, "session.json"), good[:n], 0o600)
		d, _, err := stateDir(Options{Root: root, StateDir: dir}, canon, true)
		e := &Editor{ctx: context.Background()}
		unlock, err2 := e.take(d, 0)
		s, tabs, _, notes := e.openState(d, unlock, err2)
		if err != nil || s == nil {
			t.Fatalf("cut at %d: %v", n, err)
		}
		if len(tabs) > 0 || n > 0 && len(notes) != 1 {
			t.Fatalf("cut at %d: tabs %v notes %q", n, tabs, notes)
		}
		s.release()
	}
	cases := map[string]func(p string){
		"zero bytes": func(p string) { os.WriteFile(p, nil, 0o600) },
		"garbage":    func(p string) { os.WriteFile(p, []byte("\x00\xff{{not json"), 0o600) },
		"version 99": func(p string) {
			os.WriteFile(p, []byte(`{"version":99,"sides":[{"tabs":[{"path":"a.go"}],"active":0}]}`), 0o600)
		},
		"version 0": func(p string) { os.WriteFile(p, []byte(`{"sides":[]}`), 0o600) },
		"bad shapes": func(p string) {
			os.WriteFile(p, []byte(`{"version":1,"sides":[{"tabs":[{"path":"../x.go"},{"path":"/etc/hosts"},{"path":"a//b"},{"path":""},{"path":"a.go","line":-5,"col":-3,"top":-9}],"active":77}]}`), 0o600)
		},
		"a directory": func(p string) { os.MkdirAll(filepath.Join(p, "x"), 0o700) },
		"a fifo":      func(p string) { syscall.Mkfifo(p, 0o600) },
		"unreadable":  func(p string) { os.WriteFile(p, good, 0o000) },
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(dir, "session.json")
			os.Chmod(p, 0o700)
			os.RemoveAll(p)
			t.Cleanup(func() { os.Chmod(p, 0o700) })
			damage(p)
			r := newRig(t, Options{Root: root, StateDir: dir})
			after := r.reopened()
			note := r.ed.State().Note
			if name == "bad shapes" {
				if !slices.Equal(tabPaths(after), []string{"a.go"}) || r.tab("a.go").Line != 0 {
					t.Fatalf("tabs %+v", after)
				}
			} else if len(after.Tabs) > 0 || (name != "zero bytes" || note != "") && !strings.HasPrefix(note, "session: ") {
				t.Fatalf("tabs %v note %q", tabPaths(after), note)
			}
			r.open("b.go", Lines{}) // and it works
			r.closeNow()
			os.Chmod(p, 0o700)
			os.RemoveAll(p)
		})
	}
}

// StateDir missing is made; one that cannot be made, or used, is memory
// only with a line.
func TestStateDirNotUsable(t *testing.T) {
	root := localRoot(t)
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o600)
	ro := filepath.Join(t.TempDir(), "ro")
	os.MkdirAll(ro, 0o500)
	t.Cleanup(func() { os.Chmod(ro, 0o700) })
	for _, dir := range []string{filepath.Join(file, "state"), filepath.Join(ro, "state")} {
		r := newRig(t, Options{Root: root, StateDir: dir})
		if r.ed.state != nil || !strings.Contains(r.ed.State().Note, "state not kept") {
			t.Fatalf("%s: state %v note %q", dir, r.ed.state, r.ed.State().Note)
		}
		r.open("a.go", Lines{})
		r.closeNow()
	}
	if _, err := New(Options{Root: root, StateDir: filepath.Join(root, "inside")}); err == nil {
		t.Fatal("a StateDir inside Root was taken")
	}
	if _, err := New(Options{Root: root, StateDir: "relative"}); err == nil {
		t.Fatal("a relative StateDir was taken")
	}
}

// The comments journal with a torn tail and a bad record in the middle:
// every readable draft is kept and shown.
func TestStateDirCommentsJournalDamaged(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.comment("a.go", Lines{From: 3, To: 3}, "one")
	r.comment("a.go", Lines{From: 4, To: 4}, "two")
	r.comment("b.go", Lines{From: 3, To: 3}, "three")
	r.closeNow()
	js, _ := filepath.Glob(filepath.Join(dir, "comments", "*", "comments.jsonl"))
	if len(js) != 1 {
		t.Fatalf("journals %v", js)
	}
	data, _ := os.ReadFile(js[0])
	recs := strings.SplitAfter(string(data), "\n")
	mid := len(recs) / 2
	bad := strings.Join(recs[:mid], "") + "{\"v\":1,\"ev\":\"nonsense\"\n" + "\x00garbage\n" + strings.Join(recs[mid:], "") + `{"v":1,"ev":"comm`
	os.WriteFile(js[0], []byte(bad), 0o600)
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	r2.state("three drafts", func(s State) bool { return s.Drafts == 3 })
	if n := r2.state("the note", func(s State) bool { return s.Note != "" }).Note; !strings.Contains(n, "comments file damaged") {
		t.Fatalf("note %q", n)
	}
}

// ---------------------------------------------------------------- promise 4

func TestNoStateDirKeepsNothing(t *testing.T) {
	root := localRoot(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	r := newRig(t, Options{Root: root})
	r.open("a.go", Lines{From: 2, To: 2})
	r.comment("a.go", Lines{From: 3, To: 3}, "gone with it")
	r.closeNow()
	if r.ed.state != nil || r.ed.keptBook {
		t.Fatal("state kept without a StateDir")
	}
	if !errors.Is(r.ed.Err(), ErrUnsent) {
		t.Fatalf("Err %v: the memory Book's drafts are said to be gone", r.ed.Err())
	}
	var found []string
	filepath.Walk(home, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			found = append(found, p)
		}
		return nil
	})
	entries, _ := os.ReadDir(root)
	if len(found) > 0 || len(entries) != 2 {
		t.Fatalf("files written: %v, root %v", found, entries)
	}
}

// ---------------------------------------------------------------- promise 5: Sleep

func TestSleep(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	r.open("c.go", Lines{From: 30, To: 30})
	r.open("b.go", Lines{From: 3, To: 3})
	r.typeOK("x")
	r.state("dirty", func(s State) bool { return s.Dirty })
	err := r.ed.Sleep()
	if !errors.Is(err, ErrNotAsleep) || !strings.Contains(err.Error(), "b.go") {
		t.Fatalf("Sleep with b.go unsaved: %v", err)
	}
	if r.ed.isClosed() {
		t.Fatal("refused Sleep closed the editor")
	}
	r.open("a.go", Lines{}) // still awake
	disk, _ := os.ReadFile(filepath.Join(root, "b.go"))
	if strings.Contains(string(disk), "x") {
		t.Fatal("refused Sleep saved b.go")
	}
	if u := r.ed.Unsaved(); !slices.Equal(u, []string{"b.go"}) {
		t.Fatalf("Unsaved %v", u)
	}
	// the host saves, then sleeps
	r.open("b.go", Lines{})
	r.sf.chord('S', port.ModCmd)
	r.state("saved", func(s State) bool { return !s.Dirty })
	if err := r.ed.Sleep(); err != nil {
		t.Fatal(err)
	}
	if err := r.ed.Sleep(); err != nil {
		t.Fatalf("Sleep twice: %v", err)
	}
	if err := r.ed.Open("a.go", Lines{}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Open after Sleep: %v", err)
	}
	select {
	case <-r.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Sleep did not finish")
	}
	if err := r.ed.Err(); err != nil {
		t.Fatal(err)
	}
	// wake: New with the same Options, a host Open right away
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	after := r2.reopened()
	if !slices.Equal(tabPaths(after), []string{"a.go", "c.go", "b.go"}) || after.Tabs[after.Active].Path != "b.go" || r2.tab("c.go").Line != 29 {
		t.Fatalf("woke to %+v", after)
	}
}

// Sleep right after waking, before the tabs are back: they stay as read.
func TestSleepWhileReopening(t *testing.T) {
	root, dir := stateRoot(t)
	putSession(t, dir, ui.SideState{Tabs: []ui.TabState{{Path: "a.go", Line: 3}, {Path: "c.go", Line: 100, Top: 90}, {Path: "b.go"}}, Active: 1})
	for range 5 {
		ed, err := newEditor(Options{Root: root, StateDir: dir}, (&fakeMaker{}).make)
		if err != nil {
			t.Fatal(err)
		}
		if err := ed.Sleep(); err != nil { // no view attached: nothing lands
			t.Fatal(err)
		}
		<-ed.Done()
		s := sessionOf(t, dir)
		if !slices.Equal(tabPaths(s), []string{"a.go", "c.go", "b.go"}) || s.Active != 1 || s.Tabs[1].Line != 100 || s.Tabs[1].Top != 90 {
			t.Fatalf("after a quick sleep: %+v", s)
		}
	}
}

// ---------------------------------------------------------------- saves

// A change is written within about a second, without Close (a kill loses
// at most that); Close during the wait writes the newest.
func TestStateDirSavesWhileOpen(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	r.open("c.go", Lines{From: 50, To: 50})
	waitFor(t, "session.json written", func() bool {
		data, err := os.ReadFile(filepath.Join(dir, "session.json"))
		return err == nil && strings.Contains(string(data), `"line":49`)
	})
	if s := sessionOf(t, dir); !slices.Equal(tabPaths(s), []string{"a.go", "c.go"}) || s.Active != 1 {
		t.Fatalf("saved %+v", s)
	}
	r.open("c.go", Lines{From: 120, To: 120})
	r.closeNow() // within the second
	if c := sessionOf(t, dir).Tabs[1]; c.Line != 119 {
		t.Fatalf("Close during the wait wrote %+v", c)
	}
	if tmp, _ := filepath.Glob(filepath.Join(dir, "*.tmp*")); len(tmp) > 0 {
		t.Fatalf("left %v", tmp)
	}
}

// ---------------------------------------------------------------- promise 6

func TestStateDirTwoEditors(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{From: 3, To: 3}, "first's")
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	if r2.ed.state != nil || !strings.Contains(r2.ed.State().Note, "another editor") {
		t.Fatalf("second: state %v note %q", r2.ed.state, r2.ed.State().Note)
	}
	r2.open("b.go", Lines{})
	r2.comment("b.go", Lines{From: 3, To: 3}, "second's")
	r2.closeNow()
	r.closeNow()
	s := sessionOf(t, dir)
	if !slices.Equal(tabPaths(s), []string{"a.go"}) {
		t.Fatalf("the second wrote: %+v", s)
	}
	r3 := newRig(t, Options{Root: root, StateDir: dir})
	r3.reopened()
	r3.state("the first's draft only", func(s State) bool { return s.Drafts == 1 })
	if r3.ed.state == nil {
		t.Fatal("reopen after the first closed has no state")
	}
}

// ---------------------------------------------------------------- order and focus

// A host's Open right after New is shown, with its lines and the keyboard;
// the tabs put back keep their places and take neither.
func TestStateDirHostOpenRightAfterNew(t *testing.T) {
	root, dir := stateRoot(t)
	for range 10 {
		putSession(t, dir, ui.SideState{Tabs: []ui.TabState{{Path: "a.go", Line: 3, Text: "\treturn 1"}, {Path: "c.go", Line: 100, Top: 90, Text: "var c101 = 0"}, {Path: "b.go", Line: 1}}, Active: 1})
		r := newRig(t, Options{Root: root, StateDir: dir})
		if err := r.ed.Reveal("b.go", Lines{From: 3, To: 3}); err != nil {
			t.Fatal(err)
		}
		r.saw(EvOpened)
		after := r.reopened()
		if r.shown() != "b.go" || !slices.Equal(tabPaths(after), []string{"a.go", "c.go", "b.go"}) {
			t.Fatalf("shown %s tabs %v", r.shown(), tabPaths(after))
		}
		if b := r.tab("b.go"); b.Line != 2 {
			t.Fatalf("b.go caret %+v: the host's lines lost", b)
		}
		if r.tab("c.go").Line != 100 || r.sf.asked.Load() > 0 || r.ed.Focused() {
			t.Fatalf("c.go %+v, focus asked %d", r.tab("c.go"), r.sf.asked.Load())
		}
		r.closeNow()
	}
}

// Paths with spaces and non-ASCII, a new file the host opens, 200 tabs.
func TestStateDirManyAndOddPaths(t *testing.T) {
	root, dir := stateRoot(t)
	var tabs []ui.TabState
	for i := range 200 {
		p := fmt.Sprintf("dir with space/ü%03d 名.go", i)
		writeFile(t, root, p, lines(20, "// %d"))
		tabs = append(tabs, ui.TabState{Path: p, Line: i % 20, Text: fmt.Sprintf("// %d", i%20+1)})
	}
	putSession(t, dir, ui.SideState{Tabs: tabs, Active: 150})
	r := newRig(t, Options{Root: root, StateDir: dir})
	after := r.reopened()
	if len(after.Tabs) != 200 || after.Active != 150 || r.shown() != tabs[150].Path {
		t.Fatalf("%d tabs, shown %d %q", len(after.Tabs), after.Active, r.shown())
	}
	for i, tb := range after.Tabs {
		if tb.Path != tabs[i].Path || tb.Line != tabs[i].Line {
			t.Fatalf("tab %d: %+v want %+v", i, tb, tabs[i])
		}
	}
}

// An empty worktree: nothing to reopen, one line, and the editor works.
func TestStateDirEmptyWorktree(t *testing.T) {
	root := t.TempDir()
	dir := stateTempDir(t)
	putSession(t, dir, ui.SideState{Tabs: []ui.TabState{{Path: "a.go"}, {Path: "b.go"}}, Active: 0})
	r := newRig(t, Options{Root: root, StateDir: dir})
	if n := r.state("the note", func(s State) bool { return s.Note != "" }).Note; !strings.Contains(n, "2 not reopened") {
		t.Fatalf("note %q", n)
	}
	writeFile(t, root, "new.go", "package x\n")
	r.open("new.go", Lines{})
	r.closeNow()
	if s := sessionOf(t, dir); !slices.Equal(tabPaths(s), []string{"new.go"}) {
		t.Fatalf("saved %+v", s)
	}
}

// ---------------------------------------------------------------- marks

func TestMarksFileUnreadable(t *testing.T) {
	for name, damage := range map[string]func(p string){
		"garbage": func(p string) { os.WriteFile(p, []byte("{not"), 0o600) },
		"newer": func(p string) {
			os.WriteFile(p, []byte(`{"format":"kaagaz-review-marks","version":9,"marks":[]}`), 0o600)
		},
		"a dir": func(p string) { os.MkdirAll(p, 0o700) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "marks.json")
			damage(p)
			before, _ := os.ReadFile(p)
			m, note := openMarks(p)
			flushMarksAtCleanup(t, m)
			aside, _ := filepath.Glob(p + ".unread-*")
			if note == "" || len(aside) != 1 {
				t.Fatalf("note %q aside %v", note, aside)
			}
			if kept, _ := os.ReadFile(aside[0]); string(kept) != string(before) {
				t.Fatal("the unread file was changed")
			}
			if got, err := m.Marks("s"); err != nil || len(got) > 0 {
				t.Fatalf("Marks: %v %v", got, err)
			}
			mk := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{1}, At: time.Now()}
			if err := m.Put(mk); err != nil {
				t.Fatal(err)
			}
			m2, note := openMarks(p)
			flushMarksAtCleanup(t, m2)
			if note != "" {
				t.Fatalf("reopen: %q", note)
			} else if got, _ := m2.Marks("s"); len(got) != 1 {
				t.Fatalf("reopen marks %v", got)
			}
		})
	}
}

// The editor opens over a damaged marks file and says so.
func TestStateDirMarksDamagedOpens(t *testing.T) {
	root, dir := stateRoot(t)
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "marks.json"), []byte("\x00"), 0o600)
	r := newRig(t, Options{Root: root, StateDir: dir})
	if n := r.ed.State().Note; !strings.Contains(n, "review marks not read") {
		t.Fatalf("note %q", n)
	}
	r.open("a.go", Lines{})
}

// Marks kept in StateDir are read back by the next Editor.
func TestStateDirMarksKept(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	mk := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{7}, At: time.Now()}
	if err := r.ed.marks.Put(mk); err != nil {
		t.Fatal(err)
	}
	r.closeNow()
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	if got, err := r2.ed.marks.Marks("s"); err != nil || len(got) != 1 {
		t.Fatalf("marks %v %v", got, err)
	}
}

// Sleep while the person's save is in flight: refused, naming the file,
// until it lands; then asleep, the save kept. Files through a host's Store.
func TestSleepWhileSaving(t *testing.T) {
	st := &hungStore{newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package b\n"}), make(chan struct{})}
	dir := stateTempDir(t)
	r := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: dir})
	r.open("b.go", Lines{})
	r.open("a.go", Lines{})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// mine\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	r.sf.chord('S', port.ModCmd)
	r.settle()
	if err := r.ed.Sleep(); !errors.Is(err, ErrNotAsleep) || !strings.Contains(err.Error(), "a.go") {
		t.Fatalf("Sleep during the save: %v", err)
	}
	close(st.release)
	r.state("saved", func(s State) bool { return !s.Dirty })
	if err := r.ed.Sleep(); err != nil {
		t.Fatal(err)
	}
	<-r.ed.Done()
	if got := st.get("/mem/ws/a.go"); got != "// mine\n"+sample {
		t.Fatalf("a.go %q", got)
	}
	r2 := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: dir})
	if after := r2.reopened(); !slices.Equal(tabPaths(after), []string{"b.go", "a.go"}) || after.Active != 1 {
		t.Fatalf("woke to %+v", after)
	}
}

// ---------------------------------------------------------------- fix round (rev-h2-state)

// Sleep while keys are being typed: refused with every key kept (the ones
// held while Sleep looked are given back, in order), or asleep with
// nothing saved on its own.
func TestSleepWhileTyping(t *testing.T) {
	root, dir := stateRoot(t)
	for round := range 10 {
		writeFile(t, root, "b.go", "package a\n\nvar B = 2\n")
		r := newRig(t, Options{Root: root, StateDir: dir})
		r.open("b.go", Lines{From: 1, To: 1})
		const n = 60
		done := make(chan struct{})
		go func() {
			defer close(done)
			for range n {
				r.sf.typeText("q")
			}
		}()
		time.Sleep(time.Duration(round) * time.Millisecond)
		err := r.ed.Sleep()
		<-done
		t.Logf("round %d: %v", round, err)
		if err == nil {
			<-r.ed.Done()
			if disk, _ := os.ReadFile(filepath.Join(root, "b.go")); strings.Contains(string(disk), "q") {
				t.Fatalf("round %d: Sleep saved typing on its own: %q", round, disk)
			}
			continue
		}
		if !errors.Is(err, ErrNotAsleep) {
			t.Fatal(err)
		}
		waitFor(t, "every key", func() bool { return strings.Count(r.text(), "q") == n })
		r.ed.CloseDiscard()
		<-r.ed.Done()
	}
}

// Sleep and wake ten times at once, with drafts and tabs: nothing lost.
func TestSleepWakeLoop(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	r.open("c.go", Lines{From: 40, To: 40})
	for i := range 10 {
		r.comment("c.go", Lines{From: 100 + i, To: 100 + i}, fmt.Sprintf("draft %d", i)) // a line of its own: one on a draft's line edits it
		r.open("c.go", Lines{From: 40 + i, To: 40 + i})
		r.settle()
		if err := r.ed.Sleep(); err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
		r = newRig(t, Options{Root: root, StateDir: dir})
		after := r.reopened()
		if r.ed.state == nil || !slices.Equal(tabPaths(after), []string{"a.go", "c.go"}) || r.tab("c.go").Line != 39+i {
			t.Fatalf("round %d: state %v tabs %+v", i, r.ed.state != nil, after)
		}
		r.state("the drafts", func(s State) bool { return s.Drafts == i+1 })
	}
}

// Close, then New at once (Done not waited for): the state is handed on.
func TestCloseThenNewAtOnce(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("b.go", Lines{})
	r.comment("a.go", Lines{From: 3, To: 3}, "kept")
	closeOK(t, r.ed)
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	if r2.ed.state == nil {
		t.Fatalf("note %q", r2.ed.State().Note)
	}
	r2.reopened()
	r2.state("the draft", func(s State) bool { return s.Drafts == 1 })
}

// A second editor is memory only and stays so when the first sleeps; its
// drafts keep it from sleeping; the next New owns the state.
func TestSecondEditorAfterTheFirstSleeps(t *testing.T) {
	root, dir := stateRoot(t)
	a := newRig(t, Options{Root: root, StateDir: dir})
	a.open("c.go", Lines{})
	b := newRig(t, Options{Root: root, StateDir: dir})
	b.comment("a.go", Lines{From: 3, To: 3}, "only in b")
	if err := a.ed.Sleep(); err != nil {
		t.Fatal(err)
	}
	if err := b.ed.Sleep(); !errors.Is(err, ErrNotAsleep) || !strings.Contains(err.Error(), "memory only") {
		t.Fatalf("b's Sleep: %v", err)
	}
	c := newRig(t, Options{Root: root, StateDir: dir})
	if c.ed.state == nil || b.ed.state != nil {
		t.Fatal("the owner after a's Sleep")
	}
	if got := tabPaths(c.reopened()); !slices.Equal(got, []string{"c.go"}) {
		t.Fatalf("c woke to %v", got)
	}
}

// A host's Book: Sleep refuses while one in memory holds drafts, not when
// it is durable.
func TestSleepWithHostBook(t *testing.T) {
	root := localRoot(t)
	mem, _ := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	r := newRig(t, Options{Root: root, Book: mem})
	r.comment("a.go", Lines{From: 3, To: 3}, "host's memory")
	if err := r.ed.Sleep(); !errors.Is(err, ErrNotAsleep) {
		t.Fatalf("memory host Book: %v", err)
	}
	r.closeNow()
	file, err := comments.OpenWorkspace(root, comments.PerUser{Dir: t.TempDir()}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	r2 := newRig(t, Options{Root: root, Book: file})
	r2.comment("a.go", Lines{From: 3, To: 3}, "host's file")
	if err := r2.ed.Sleep(); err != nil {
		t.Fatalf("durable host Book: %v", err)
	}
}

// The StateDir becomes unwritable while the editor is open: one line, and
// Sleep does not claim the state was kept; once writable, Sleep goes.
func TestStateDirBecomesUnwritable(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	r.settle()
	os.Chmod(dir, 0o500)
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	r.open("c.go", Lines{From: 20, To: 20})
	r.state("the line", func(s State) bool { return strings.Contains(s.Note, "could not be saved") })
	if err := r.ed.Sleep(); !errors.Is(err, ErrNotAsleep) || !strings.Contains(err.Error(), "could not be written") {
		t.Fatalf("Sleep: %v", err)
	}
	os.Chmod(dir, 0o700)
	waitFor(t, "asleep once writable", func() bool { return r.ed.Sleep() == nil })
	<-r.ed.Done()
	if err := r.ed.Err(); err != nil {
		t.Fatal(err)
	}
	if s := sessionOf(t, dir); s.Tabs[1].Line != 19 {
		t.Fatalf("saved %+v", s)
	}
}

// The input gate, step by step: Sleep while an input is under way on the
// view's goroutine is refused; input let in during Sleep's look is applied
// and makes it refuse; after Sleep decides, input is dropped.
func TestSleepInputGate(t *testing.T) {
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("b.go", Lines{From: 1, To: 1})
	r.sf.on(func(c port.Client, _ port.Host) {
		cl := c.(*client)
		if !cl.enter() {
			t.Error("the gate was shut")
		}
		// R105: Sleep waits for input under way; from inside that input
		// it waits for itself until the bound, and says so.
		was := inputWait.Swap(int64(100 * time.Millisecond))
		err := r.ed.Sleep()
		inputWait.Store(was)
		if !errors.Is(err, ErrNotAsleep) || !errors.Is(err, ErrInputStuck) {
			t.Errorf("Sleep during input: %v", err)
		}
		if _, ok := cl.look(); ok { // input from before the look, ending before shut, would be missed
			t.Error("a look began with input under way")
		}
		cl.leave()
	})
	cl := r.ed.cl
	before := r.text()
	n, ok := cl.look()
	if !ok {
		t.Fatal("input under way")
	}
	r.typeOK("1")
	if r.text() == before {
		t.Fatal("input during the look was not applied")
	}
	if cl.shut(n) {
		t.Fatal("the look ended clean although input came in")
	}
	n, _ = cl.look() // the look itself watches input only
	if !cl.shut(n) {
		t.Fatal("a quiet look did not end clean")
	}
	mid := r.text()
	r.typeOK("2")
	if r.text() != mid {
		t.Fatal("input after the decision was applied")
	}
	cl.gate.Store(0)
}

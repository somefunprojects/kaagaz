package ui

import (
	"context"
	"crypto/sha256"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// The hooks a host calls (hooks.go), each over files that are not on this
// machine's disk: a store in memory, no git, no window.

const memRoot = "/nowhere/ws"

func newMemWorkspace(t *testing.T, files map[string]string, open string, edit func(*Config)) (*Workspace, *memStore, *surface) {
	t.Helper()
	m := newMemStore(map[string]string{})
	for k, v := range files {
		m.files[memRoot+"/"+k] = []byte(v)
		m.n++
		m.ver[memRoot+"/"+k] = m.n
	}
	m.noWatch = true
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	cfg := Config{Root: memRoot, Store: m, Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true}
	if edit != nil {
		edit(&cfg)
	}
	w, err := New(cfg, open)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); book.Close() })
	return w, m, newSurface(t, w)
}

func TestHookOpenReadsThroughTheStore(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n", "pkg/b.go": "one\ntwo\nthree\n"}, "a.go", nil)
	s.load("pkg/b.go")
	if err := w.Open(s.h, "pkg/b.go", &wire.LineRange{From: 2, To: 2}); err != nil {
		t.Fatal(err)
	}
	if f := w.Summary().File; f != "pkg/b.go" || w.Text() != "one\ntwo\nthree\n" || w.Focus() != "file" {
		t.Fatalf("shown %q, text %q, focus %q", f, w.Text(), w.Focus())
	}
	if r := w.FileEditor().Selections().Main(); r.From() != 4 || r.To() != 7 {
		t.Fatalf("selection %d-%d, want line 2 (4-7)", r.From(), r.To())
	}
	if err := w.Open(s.h, "../outside.go", nil); err == nil {
		t.Fatal("a path outside the workspace opened")
	}
}

func TestHookOnChangeAndDirtyOverAllTabs(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "aaa\n", "b.go": "bbb\n"}, "a.go", nil)
	calls := 0
	w.SetOnChange(func() { calls++ })
	s.frame()
	if calls != 1 {
		t.Fatalf("%d calls after the first frame, want 1 (the first state)", calls)
	}
	s.frame()
	if calls != 1 {
		t.Fatalf("a frame that changed nothing called OnChange (%d)", calls)
	}
	w.TextInput().ReplaceText(0, 0, "x")
	s.frame()
	if calls != 2 || !reflect.DeepEqual(w.Dirty(), []string{"a.go"}) {
		t.Fatalf("after typing in a.go: %d calls, dirty %v", calls, w.Dirty())
	}
	s.load("b.go") // read first, as embed does: Open then shows it at once
	calls = 2      // the new tab was a change
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("Open did not report the change (%d calls)", calls)
	}
	s.driver().Type("y") // at b.go's caret, which is at its start
	s.frame()
	if !reflect.DeepEqual(w.Dirty(), []string{"a.go", "b.go"}) {
		t.Fatalf("dirty %v, want both: a.go is no longer shown but still unsaved", w.Dirty())
	}
	w.SetOnChange(nil)
	s.driver().Type("z")
	s.frame()
	if calls != 4 {
		t.Fatalf("%d calls; want none after SetOnChange(nil)", calls)
	}
}

func TestHookSendSealsAsCmdEnterDoes(t *testing.T) {
	w, m, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n\nfunc A() {}\n"}, "a.go", nil)
	w.TextInput().ReplaceText(0, 0, "// x\n") // unsaved: Send saves it first
	w.FileEditor().SelectRange(s.h, 16, 27)
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd})
	if !w.Composing() {
		t.Fatal("cmd-K opened no comment box")
	}
	s.driver().Type("rename this")
	w.Send() // the open box is added first, as with cmd-enter
	s.until("the batch being sealed", func() bool { return len(w.cfg.Book.Batches()) == 1 })
	if w.Composing() {
		t.Fatal("the comment box is still open")
	}
	if b := w.cfg.Book.Batches()[0]; len(b.Items) != 1 {
		t.Fatalf("batch of %d comments", len(b.Items))
	}
	if got := m.get(memRoot + "/a.go"); got != "// x\npackage a\n\nfunc A() {}\n" || len(w.Dirty()) != 0 {
		t.Fatalf("the file was not saved before sending: %q, dirty %v", got, w.Dirty())
	}
	w.Send()
	if !strings.Contains(w.Message(), "No drafts to send") {
		t.Fatalf("second Send: %q", w.Message())
	}
}

func TestHookCheckDiskReachesATabNotShown(t *testing.T) {
	w, m, s := newMemWorkspace(t, map[string]string{"a.go": "aaa\n", "b.go": "bbb\n"}, "a.go", nil)
	s.load("b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	m.set(memRoot+"/b.go", "BBB changed by the agent\n") // the store cannot watch: nobody looks
	s.frame()
	time.Sleep(20 * time.Millisecond)
	s.frame()
	if got := w.tabs["b.go"].ed.Text(); got != "bbb\n" {
		t.Fatalf("b.go changed with no notice: %q", got)
	}
	w.CheckDisk("b.go")
	s.until("b.go read again", func() bool { return w.tabs["b.go"].ed.Text() == "BBB changed by the agent\n" })
	if w.Summary().File != "a.go" {
		t.Fatal("CheckDisk changed the file shown")
	}
	w.CheckDisk("not-open.go") // ignored
}

func TestHookFollowOpensHereOrElsewhere(t *testing.T) {
	var got []wire.Ref
	w, _, s := newMemWorkspace(t, map[string]string{
		"a.go": "see other/x.go:3 and b.go:2-3\n",
		"b.go": "one\ntwo\nthree\n",
	}, "a.go", func(c *Config) { c.OpenElsewhere = func(r wire.Ref) { got = append(got, r) } })
	alt := port.Stroke{Key: port.KeyEnter, Mods: port.ModAlt}

	w.FileEditor().SelectRange(s.h, 6, 6) // in other/x.go:3, not a file here
	w.Event(s.h, alt)
	s.landed() // the store is asked off the UI goroutine
	if len(got) != 1 || got[0].Path != "other/x.go" || got[0].Lines == nil || got[0].Lines.From != 3 {
		t.Fatalf("elsewhere got %+v", got)
	}
	if w.Summary().File != "a.go" || w.Text() != "see other/x.go:3 and b.go:2-3\n" {
		t.Fatal("following a reference changed the file")
	}

	w.FileEditor().SelectRange(s.h, 22, 22) // in b.go:2-3, a file of this workspace
	w.Event(s.h, port.Stroke{Key: port.KeyEnter, Mods: port.ModAlt | port.ModShift})
	s.landed()
	if len(got) != 2 || got[1].Path != "b.go" || got[1].Lines.To != 3 {
		t.Fatalf("asked for elsewhere, got %+v", got)
	}
	w.Event(s.h, alt)
	s.landed() // b.go is read off the UI goroutine
	if w.Summary().File != "b.go" || len(got) != 2 {
		t.Fatalf("shown %q after alt-enter on b.go:2-3 (elsewhere %d)", w.Summary().File, len(got))
	}
	if r := w.FileEditor().Selections().Main(); r.From() != 4 || r.To() != 13 {
		t.Fatalf("selection %d-%d, want lines 2-3", r.From(), r.To())
	}
}

func TestHookFileLayoutWithoutReview(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "aaa\n"}, "a.go", func(c *Config) { c.Layout = LayoutFile })
	s.size = port.Point{X: 360, Y: 700}
	s.settle()
	if w.fileRect().Dx() != 360 || visible(w.reviewRect()) || w.lay.divider.Dx() != 0 {
		t.Fatalf("file %v review %v divider %v: want the file alone", w.fileRect(), w.reviewRect(), w.lay.divider)
	}
	why := w.ReviewUnavailable()
	if why == "" || !strings.Contains(w.ReviewText(), why) {
		t.Fatalf("review unavailable %q, text %q", why, w.ReviewText())
	}
	if cov, _ := w.Coverage(); cov != "unavailable" || w.Message() != "" {
		t.Fatalf("coverage %q, message %q: an unavailable review is not an error", cov, w.Message())
	}
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'R', Mods: port.ModCmd | port.ModAlt})
	s.frame()
	if w.reviewRect().Dx() != 360 || visible(w.fileRect()) {
		t.Fatalf("asked for the review: file %v review %v", w.fileRect(), w.reviewRect())
	}
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	s.frame()
	if w.fileRect().Dx() != 360 {
		t.Fatal("esc did not bring the file back")
	}
}

// SetTheme (R32): the theme is resolved for this workspace (the code face
// it was opened with where the theme names none), checked as it is applied
// with the issues handed back and kept, never repaired, handed to every
// view, and a frame is asked for. (That every pixel then comes from the new
// theme is the scenario theme-switch's to show, frame by frame.)
func TestSetThemeResolvesChecksAndAsksForAFrame(t *testing.T) {
	w, _, _ := newMemWorkspace(t, map[string]string{"a.go": "aaa\n"}, "a.go", nil)
	got, want := w.Theme(), view.DefaultTheme(true)
	at := want // the lengths scale with the workspace's code face
	at.Code.Size = w.cfg.Font.Size
	if got.Canvas != want.Canvas || got.Syntax != want.Syntax || got.Tints != want.Tints || got.Space != at.Resolve().Space {
		t.Fatal("no theme set: want note 14's dark theme, pastel syntax")
	}
	if got.Code.Family != w.cfg.Font.Family || got.Code.Size != w.cfg.Font.Size || got.Resolve() != got {
		t.Fatalf("the code face %+v is not the one the workspace was opened with (%+v), or the theme is not resolved", got.Code, w.cfg.Font)
	}
	if len(w.ThemeIssues()) != 0 {
		t.Fatalf("the default theme has issues: %v", w.ThemeIssues())
	}
	// The wake is called from any goroutine (the syntax service's too).
	var woken atomic.Int32
	w.SetWake(func() { woken.Add(1) })
	if is := w.SetTheme(view.Theme{Light: true, You: 0x0000FFFF}); len(is) != 0 {
		t.Fatalf("issues of a sound theme: %v", is)
	}
	got = w.Theme()
	if got.You != 0x0000FFFF || got.Canvas != view.DefaultTheme(false).Canvas || woken.Load() == 0 {
		t.Fatalf("theme %+v, woken %d", got, woken.Load())
	}
	if got.Code.Family != w.cfg.Font.Family || got.Code.Size != w.cfg.Font.Size {
		t.Errorf("a theme without a code face changed it to %+v", got.Code)
	}
	if ed := w.FileEditor(); ed.Theme != got || ed.Font != got.Code {
		t.Error("the file's editor was not handed the theme")
	}
	if l := w.ReviewList(); l != nil && l.Theme != got {
		t.Error("the review's list was not handed the theme")
	}

	// a theme nobody can read: reported with the pair and the ratio, kept
	// for whoever asks later, and applied as it is
	bad := view.Theme{Canvas: 0x202020FF, Text: 0x303030FF, Code: port.FontSpec{Size: 18}}
	is := w.SetTheme(bad)
	found := false
	for _, i := range is {
		found = found || (i.Pair == "text on canvas" && i.Ratio < i.Need)
	}
	if !found || len(w.ThemeIssues()) != len(is) {
		t.Errorf("text on canvas not reported: %v (kept: %d)", is, len(w.ThemeIssues()))
	}
	if got := w.Theme(); got.Text != 0x303030FF || got.Canvas != 0x202020FF {
		t.Errorf("the theme was repaired: text %08x on %08x", uint32(got.Text), uint32(got.Canvas))
	}
	if got := w.Theme().Code; got.Size != 18 || got.Family != w.cfg.Font.Family {
		t.Errorf("a theme that sets the code size only: %+v", got)
	}
	if w.FileEditor().Font.Size != 18 {
		t.Error("the file's editor did not take the theme's code size")
	}
}

// ColorNames follows the theme: the same names for the same roles,
// whatever their colours, so a text frame reads the same in any theme.
func TestColorNamesFollowTheTheme(t *testing.T) {
	d, l := view.DefaultTheme(true), view.DefaultTheme(false)
	dn, ln := ColorNames(d), ColorNames(l)
	for _, c := range []struct {
		name   string
		dc, lc port.Color
	}{
		{"bg", d.Canvas, l.Canvas}, {"accent", d.You, l.You}, {"warn", d.NeedsYou, l.NeedsYou},
		{"sel", d.Tints.Selection, l.Tints.Selection}, {"draft", d.Tints.Draft, l.Tints.Draft},
		{"draft-quiet", d.Tints.DraftQuiet, l.Tints.DraftQuiet}, {"sent-quiet", d.Tints.SentQuiet, l.Tints.SentQuiet},
		{"done-quiet", d.Tints.DoneQuiet, l.Tints.DoneQuiet}, {"add", d.Tints.AddedTint, l.Tints.AddedTint},
	} {
		if dn[c.dc] != c.name || ln[c.lc] != c.name {
			t.Errorf("%s: dark %08x is %q, light %08x is %q", c.name, uint32(c.dc), dn[c.dc], uint32(c.lc), ln[c.lc])
		}
	}
	if len(dn) != len(ln) || len(dn) < 20 {
		t.Errorf("%d names in the dark theme, %d in the light", len(dn), len(ln))
	}
}

func TestReviewOffOnALocalFolderOutsideGit(t *testing.T) {
	dir := t.TempDir()
	if why := reviewOff(Config{Root: dir, Store: filestore.Local{}}); why == "" {
		t.Skip("the temporary directory is inside a git work tree")
	} else if !strings.Contains(why, "git") {
		t.Fatalf("why %q", why)
	}
}

// ---------------------------------------------------------------- a store in memory

// memStore is a filestore.Store over a map (embed's test store).
type memStore struct {
	mu      sync.Mutex
	files   map[string][]byte
	ver     map[string]int64
	n       int64
	noWatch bool
	watch   map[string][]func(filestore.Identity)
}

func newMemStore(files map[string]string) *memStore {
	m := &memStore{files: map[string][]byte{}, ver: map[string]int64{}, watch: map[string][]func(filestore.Identity){}}
	for k, v := range files {
		m.files[k] = []byte(v)
		m.n++
		m.ver[k] = m.n
	}
	return m
}

func (m *memStore) id(name string, hashed bool) filestore.Identity {
	b, ok := m.files[name]
	if !ok {
		return filestore.Identity{}
	}
	id := filestore.Identity{Exists: true, Size: int64(len(b)), ModTime: time.Unix(0, m.ver[name]), Mode: 0o644,
		Kind: filestore.Regular, Ino: uint64(m.ver[name]), Nlink: 1}
	if hashed {
		id.Hash, id.Hashed = sha256.Sum256(b), true
	}
	return id
}

func (m *memStore) Read(_ context.Context, name string) ([]byte, filestore.Identity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]byte(nil), m.files[name]...), m.id(name, true), nil
}

func (m *memStore) Stat(_ context.Context, name string) (filestore.Identity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.id(name, false), nil
}

func (m *memStore) Replace(_ context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, _ filestore.Options) (filestore.Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.files[name]
	if (expect.Absent && ok) || (!expect.Absent && (!ok || sha256.Sum256(cur) != expect.Hash)) {
		return filestore.Result{}, &filestore.ChangedError{Name: name, Now: m.id(name, true)}
	}
	if sha256.Sum256(content) != h {
		return filestore.Result{}, &filestore.RefusedError{Name: name, Kind: filestore.ErrContentMismatch}
	}
	m.files[name] = append([]byte(nil), content...)
	m.n++
	m.ver[name] = m.n
	return filestore.Result{Now: m.id(name, true), How: filestore.Renamed, Durable: true}, nil
}

func (m *memStore) set(name, text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[name] = []byte(text)
	m.n++
	m.ver[name] = m.n
}

func (m *memStore) get(name string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return string(m.files[name])
}

func (m *memStore) RemoveLeftovers(context.Context, string) error { return nil }

func (m *memStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, filestore.ErrNoWatch
}

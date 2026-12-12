package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// emptyWorkspace is NewEmpty over files (a memStore), with no frame run.
func emptyWorkspace(t *testing.T, files map[string]string, edit func(*Config)) *Workspace {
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
	w, err := NewEmpty(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); book.Close() })
	w.SetWake(func() {})
	return w
}

// Mailbox #1 (design §5, attack 7): the first frame with no file and a tab
// on its way (a session's, Config.Reserve) is the canvas alone (one fill,
// nothing shaped or drawn), and no key, press or paste reaches anything:
// no file, no edit, no dirty tab. (With nothing on its way the empty state
// is painted: emptystate_test.go.)
func TestNewEmptyPaintsTheCanvasAndTakesNoInput(t *testing.T) {
	w := emptyWorkspace(t, map[string]string{"a.go": "package a\n"}, func(c *Config) { c.Reserve = []string{"a.go"} })
	s := &surface{t: t, w: w, h: &testHost{}, c: &testCanvas{}, size: port.Point{X: 1100, Y: 1400}, sidesOff: true}
	work.Start()
	s.frame()
	ops := work.Stop()
	if s.c.fills != 1 || s.c.glyphs != 0 || ops != (work.Counts{}) {
		t.Fatalf("first frame with no file: %d fills, %d glyphs, work %v (want the canvas alone)", s.c.fills, s.c.glyphs, ops)
	}
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.typ("typed into nothing")
	s.press(port.KeyEnter, 0)
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 300, Y: 300}, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 300, Y: 300}})
	s.frame()
	if w.HasFile() || len(w.Dirty()) != 0 || w.Summary().File != "" {
		t.Fatalf("the placeholder took input: HasFile %v, dirty %v, file %q", w.HasFile(), w.Dirty(), w.Summary().File)
	}
	if txt := w.noFile.file.doc.Buf.Snapshot().Text().String(); txt != "" {
		t.Fatalf("the placeholder holds %q", txt)
	}
}

// Attack 9: the keys the view gave before any file (a FocusEvent the
// placeholder got) are the first file's when it lands: its editor has
// them, and a key typed goes into it.
func TestNewEmptyFirstFileTakesTheKeys(t *testing.T) {
	w := emptyWorkspace(t, map[string]string{"a.go": "package a\n"}, nil)
	s := &surface{t: t, w: w, h: &testHost{}, c: &testCanvas{}, size: port.Point{X: 1100, Y: 1400}, sidesOff: true}
	s.frame()
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.load("a.go")
	s.settle()
	if !w.HasFile() || w.Summary().File != "a.go" {
		t.Fatalf("a.go not the file: %+v", w.Summary())
	}
	if !w.FileEditor().Focused() {
		t.Fatal("the first file's editor lacks the keys the placeholder had")
	}
	s.typ("Q")
	if got := w.Text(); !strings.HasPrefix(got, "Q") {
		t.Fatalf("typed into %q", got)
	}
}

// Attack 10: no crumb is drawn from a root not yet known: when the first
// file lands, at the frame it becomes a tab, the crumbs start at the
// repository's top (the loader's gitTop), not at Root. Root is deep under
// the top (gitTop asks for each folder up) and its file is in memory (read
// at once): without the read's wait for the top it lands first.
func TestNewEmptyCrumbsKnowTheTopAtTheFirstLand(t *testing.T) {
	top := t.TempDir()
	if err := os.Mkdir(filepath.Join(top, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(top, strings.Repeat("d/", 300)+"sub")
	for range 5 {
		w := emptyWorkspace(t, nil, func(c *Config) {
			m := newMemStore(map[string]string{root + "/a.go": "one\ntwo\n"})
			m.noWatch = true
			c.Root, c.Store = root, m
		})
		s := &surface{t: t, w: w, h: &testHost{}, c: &testCanvas{}, size: port.Point{X: 1100, Y: 1400}, sidesOff: true}
		done := make(chan error, 1)
		go func() { done <- w.Load(context.Background(), "a.go") }() // at once: before the top may be known
		var at string
		for end := time.Now().Add(10 * time.Second); !w.HasFile(); time.Sleep(50 * time.Microsecond) {
			if time.Now().After(end) {
				t.Fatal("a.go never landed")
			}
			s.frame()
			if w.HasFile() {
				at = w.crumbRoot
			}
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		s.settle()
		if at != w.crumbRoot || at != filepath.Clean(top) {
			t.Fatalf("crumbs at the first land start at %q; the top is %q, now %q", at, top, w.crumbRoot)
		}
	}
}

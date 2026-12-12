package serve

// The rig of the rev-map review of ffeced7: a real window on real files,
// the real index with gopls off, the real key or click. The store has no
// watch, so the window learns of a change on disk only when a test says so
// (CheckDisk), and a save can be held: every order is the test's.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

type revmapStore struct {
	filestore.Store
	saving, save chan struct{} // set: a save says it began, and waits
}

func (s *revmapStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, filestore.ErrNoWatch
}

func (s *revmapStore) Replace(ctx context.Context, name string, e filestore.Expect, h filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	if s.save != nil {
		s.saving <- struct{}{}
		<-s.save
	}
	return s.Store.Replace(ctx, name, e, h, b, o)
}

type revmapWin struct {
	t        *testing.T
	l        *ui.Loop
	sf       *textsurface.Surface
	store    *revmapStore
	top      string
	answered chan struct{} // set by hold: the index has answered
	release  chan struct{}
}

func revmapWindow(t *testing.T, open string, files map[string]string) *revmapWin {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &revmapWin{t: t, top: top, store: &revmapStore{Store: filestore.Local{}}}
	for name, s := range files {
		r.disk(name, s)
	}
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	font := port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}
	if r.l, err = ui.OpenLoop(ui.LoopOptions{Root: top, StateDir: t.TempDir(), Open: filepath.Join(top, open), Font: font, ManualAgent: true, Store: r.store}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.l.Close() })
	r.sf = textsurface.New(r.l.W, textsurface.Options{Cols: 120, Rows: 30, CellW: 8, CellH: 21})
	r.sf.Send(port.FocusEvent{Focused: true})
	r.frame()
	// the window's own loads (the file, the review) end before a test moves
	// the disk: one still running would see the test's change and say so in
	// the strip, which land would take for the answer (seen at load ~30)
	r.until("the window at rest", func() bool { return !r.l.W.Busy() })

	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	ctl := ui.NewControl(r.l.W, wire.NewHub(nil))
	f := &feed{bufs: ctl.Unsaved, ov: &fakeOv{}, root: top}
	lk := lookupwire.New(lookup.New(ws, diskGopls{top}), f.sync) // gopls counting clean files on disk
	r.l.W.SetDef(func(ctx context.Context, q ui.DefRequest) (wire.LookupResult, error) {
		v, err := lk.DefAt(ctx, q.Path, q.Line, q.Col, q.Name)
		if r.release != nil {
			r.answered <- struct{}{}
			<-r.release
		}
		return v, err
	})
	return r
}

func (r *revmapWin) frame() { r.sf.Frame(time.Now()) }

func (r *revmapWin) until(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		r.frame()
		if ok() {
			return
		}
	}
	r.t.Fatalf("no %s (strip: %q)", what, r.l.W.Message())
}

// disk writes name as another program does.
func (r *revmapWin) disk(name, text string) {
	r.t.Helper()
	p := filepath.Join(r.top, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *revmapWin) text() string { return r.l.W.Document().Buf.Snapshot().Text().String() }

func (r *revmapWin) open(name string) {
	r.t.Helper()
	if err := r.l.W.Open(r.sf, name, nil); err != nil {
		r.t.Fatal(err)
	}
	r.until("open "+name, func() bool { return r.l.W.Summary().File == name })
}

// edit replaces the only old in the shown file by new, as typed.
func (r *revmapWin) edit(old, new string) {
	r.t.Helper()
	text := r.text()
	if strings.Count(text, old) != 1 {
		r.t.Fatalf("%q is not once in %q", old, text)
	}
	at := strings.Index(text, old)
	r.l.W.FileEditor().SelectRange(r.sf, at, at+len(old))
	r.sf.Type(new)
	r.frame()
}

func (r *revmapWin) key(k string) {
	r.t.Helper()
	ev, ok := ui.ParseKey(k)
	if !ok {
		r.t.Fatalf("no key %q", k)
	}
	r.sf.Send(ev)
}

// aim puts the caret in the first Helper of the only use.
func (r *revmapWin) aim(use string) {
	r.t.Helper()
	text := r.text()
	if strings.Count(text, use) != 1 {
		r.t.Fatalf("%q is not once in %q", use, text)
	}
	at := strings.Index(text, use) + strings.Index(use, "Helper") + 1
	r.l.W.FileEditor().SelectRange(r.sf, at, at)
	r.frame()
}

// hold keeps the next answer from landing: ask returns when the index has
// read the disk and answered; land lets the answer go.
func (r *revmapWin) hold() {
	r.answered, r.release = make(chan struct{}, 1), make(chan struct{})
}

func (r *revmapWin) land() string {
	r.t.Helper()
	if r.release != nil {
		select {
		case <-r.release:
		default:
			close(r.release)
		}
	}
	msg := ""
	r.until("answer", func() bool {
		msg = r.l.W.Message()
		return msg != "" && !strings.HasPrefix(msg, "finding the definition") && !strings.HasPrefix(msg, "opening ")
	})
	return msg
}

func (r *revmapWin) ask(use string) {
	r.t.Helper()
	r.aim(use)
	r.key("F12")
	if r.release != nil {
		select {
		case <-r.answered:
		case <-time.After(15 * time.Second):
			r.t.Fatalf("the index never answered: %q", r.l.W.Message())
		}
	}
}

// click cmd-clicks the Helper of the only use on the screen.
func (r *revmapWin) click(use string) {
	r.t.Helper()
	r.frame()
	g := r.sf.Grid()
	for row := range g.Rows {
		if s := g.RowText(row); strings.Contains(s, use) {
			i := strings.Index(s, use) + strings.Index(use, "Helper")
			p := r.sf.CellCenter(row, len([]rune(s[:i]))+1)
			r.sf.Send(port.PointerEvent{Kind: port.PointerPress, Pos: p, Mods: port.ModCmd, Clicks: 1},
				port.PointerEvent{Kind: port.PointerRelease, Pos: p, Mods: port.ModCmd})
			return
		}
	}
	r.t.Fatalf("%q is not on the screen", use)
}

// landed fails unless the strip said "not shown", or the true definition
// is selected: the first Helper of the only def in the buffer. def "": the
// buffer has no such definition, so it can only be "not shown".
func (r *revmapWin) landed(msg, file, def string) {
	r.t.Helper()
	if strings.Contains(msg, "not shown") {
		return
	}
	text := r.text()
	m := r.l.W.FileEditor().Selections().Main()
	a, b := m.From(), m.To()
	if def != "" && r.l.W.Summary().File == file && strings.Count(text, def) == 1 {
		if at := strings.Index(text, def) + strings.Index(def, "Helper"); a == at && b == at+len("Helper") {
			return
		}
	}
	lines := strings.Split(text, "\n")
	n := strings.Count(text[:a], "\n")
	want := "nothing shown: the buffer has no such definition"
	if def != "" {
		want = def
	}
	r.t.Fatalf("a wrong place shown as the definition:\n said     %q\n selected %q on line %d %q of %s\n want     %q, or \"not shown\"\n buffer   %.300q",
		msg, text[a:b], n+1, lines[n], r.l.W.Summary().File, want, text)
}

// unsaved is the text of every unsaved buffer.
func (r *revmapWin) unsaved() (out []string) {
	for _, u := range ui.NewControl(r.l.W, wire.NewHub(nil)).Unsaved() {
		out = append(out, u.Text.Text().String())
	}
	return out
}

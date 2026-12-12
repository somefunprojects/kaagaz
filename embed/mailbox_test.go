package embed

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// fileGateStore holds each gated file's reads until its channel is closed.
type fileGateStore struct {
	*memStore
	gates map[string]chan struct{}
	read  map[string]chan struct{} // closed once that file's read returned
}

func (s *fileGateStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if g := s.gates[name]; g != nil {
		select {
		case <-g:
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		}
	}
	b, id, err := s.memStore.Read(ctx, name)
	if r := s.read[name]; r != nil {
		select {
		case <-r:
		default:
			close(r)
		}
	}
	return b, id, err
}

// Best-effort StateDir cleanup (embed/DECISIONS.md, cd1fd1c8a): a write
// may still land after Done, so t.TempDir fails RemoveAll cleanup races.
func mailboxStateDir(t *testing.T) string {
	base, err := os.MkdirTemp("", "kgzmailbox")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	return filepath.Join(base, "state")
}

// Mailbox landing #1, attack 1 (the front's acceptance): one queue for
// embed's jobs and the workspace's own lands, drained at Frame only. Keys
// typed while the session's files reopen (and a host's Open lands) go
// into the file that had the keyboard when each was pressed: a press
// whose event drained a land first would put it into the file that just
// landed. A key pressed before any file is open goes nowhere (the
// placeholder takes no input). Run it with -count=200.
func TestMailboxKeysLandInTheFileShownAtThePress(t *testing.T) {
	files := map[string]string{}
	gates, read := map[string]chan struct{}{}, map[string]chan struct{}{}
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		files["/mem/ws/"+n+".go"] = "package " + n + "\n\n// " + n + "\n"
		gates["/mem/ws/"+n+".go"] = make(chan struct{})
		read["/mem/ws/"+n+".go"] = make(chan struct{})
	}
	st := &fileGateStore{memStore: newMemStore(files), gates: gates, read: read}
	dir := mailboxStateDir(t)
	putSession(t, dir, ui.SideState{Active: 0, Tabs: []ui.TabState{{Path: "a.go"}, {Path: "b.go"}, {Path: "c.go"}, {Path: "d.go"}}})
	r := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: dir})

	type press struct {
		token string
		doc   *view.Document // nil: no file shown (the placeholder)
	}
	var (
		mu      sync.Mutex
		presses []press
	)
	// typeOne presses on the view's goroutine; with land set, it first
	// lets that file's read go and waits, still on the view's goroutine,
	// until the land is queued: the press comes with it pending.
	typeOne := func(i int, land string) {
		tok := fmt.Sprintf("q%dz", i)
		r.sf.on(func(c port.Client, h port.Host) {
			if land != "" {
				close(gates["/mem/ws/"+land])
				<-read["/mem/ws/"+land]
				time.Sleep(5 * time.Millisecond) // the read's goroutine queues the land
			}
			var d *view.Document
			if ws := r.ed.cl.ws.Load(); ws != nil && ws.HasFile() {
				d = ws.Document()
			}
			// an event first: were lands drained at an event's top, the
			// file that had the keys could change under this press
			c.Event(h, port.KeyRelease{Key: port.KeyRune, Rune: 'Q'})
			ti := c.TextInput()
			a, b := ti.Selection()
			ti.ReplaceText(min(a, b), max(a, b), tok)
			mu.Lock()
			presses = append(presses, press{tok, d})
			mu.Unlock()
		})
	}

	// Held: a press with the first file's land pending (the placeholder
	// has the keys), and one with a host's Open's land pending (a.go has
	// them; e.go is shown at the frame after: nothing was typed since).
	typeOne(0, "a.go")
	r.state("a.go shown", func(s State) bool { return s.Path == "a.go" })
	if err := r.ed.Open("e.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "e.go asked", func() bool { return r.ed.cl.ws.Load().Loading() })
	typeOne(1, "e.go")
	r.saw(EvOpened)
	// Then at random: the session's other files and another Open landing
	// while keys come.
	rng := rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 1))
	released := make(chan struct{})
	go func() {
		defer close(released)
		for _, n := range []string{"b", "c", "f", "d"} {
			time.Sleep(time.Duration(rng.IntN(4000)) * time.Microsecond)
			if n == "f" {
				if err := r.ed.Open("f.go", Lines{}); err != nil {
					t.Error(err)
				}
				time.Sleep(time.Duration(rng.IntN(3000)) * time.Microsecond)
			}
			close(gates["/mem/ws/"+n+".go"])
		}
	}()
	for i := 2; ; i++ {
		typeOne(i, "")
		select {
		case <-released:
		default:
			time.Sleep(time.Duration(rng.IntN(700)) * time.Microsecond)
			continue
		}
		break
	}
	r.reopened()
	waitFor(t, "f.go's open ends", func() bool { return len(r.h.seen(EvOpened))+len(r.h.seen(EvOpenFailed)) > 1 })
	for i := 1000; i < 1010; i++ { // and after everything landed
		typeOne(i, "")
	}
	r.settle()

	var unsaved []ui.Unsaved
	texts := map[*view.Document]string{}
	r.sf.on(func(port.Client, port.Host) {
		for _, p := range presses {
			if p.doc != nil {
				texts[p.doc] = p.doc.Buf.Snapshot().Text().String()
			}
		}
	})
	unsaved = r.ed.control().Unsaved()
	nilPresses, filePresses := 0, 0
	for _, p := range presses {
		if p.doc == nil {
			nilPresses++
			for _, u := range unsaved {
				if strings.Contains(u.Text.Text().String(), p.token) {
					t.Errorf("%s, pressed with no file open, landed in %s", p.token, u.Path)
				}
			}
			continue
		}
		filePresses++
		own := texts[p.doc]
		if !strings.Contains(own, p.token) {
			t.Errorf("%s is not in the file shown when it was pressed", p.token)
		}
		for _, u := range unsaved {
			if s := u.Text.Text().String(); s != own && strings.Contains(s, p.token) {
				t.Errorf("%s landed in %s, not the file shown when it was pressed", p.token, u.Path)
			}
		}
	}
	if filePresses == 0 {
		t.Fatalf("no press while a file was shown (%d presses)", len(presses))
	}
	t.Logf("presses: %d with no file, %d into a file", nilPresses, filePresses)
}

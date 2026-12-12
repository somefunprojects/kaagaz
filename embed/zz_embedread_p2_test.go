// not run: no Go toolchain on the reviewer's machine. Written by reading
// editor a4dac420 (review/embed-read-2026-11-26); a manager runs it.

package embed

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// R100: a panic never ends the host process. Each test below runs its
// scenario in a process of its own (the test binary again, with
// embedReadChild naming the scenario) and fails if that process died.
//
// What the code does today (by reading): the host's OnEvent runs on the
// dispatcher's goroutine with no recover (events.go:145,176); OnCloseOutcome
// on `go fn(o)` (closing.go:290); the Store's Stat on an Open's goroutine
// (embed.go:761,842); a client job on the view's goroutine outside ui's
// guard (client.go:128). A Go panic on a goroutine nobody recovers ends the
// process, and with it every unsaved text of every editor in it.

const embedReadChild = "ZZ_EMBEDREAD_CHILD"

// embedReadSurvives runs test name again as a child with the scenario what
// and fails unless the child ran to its end.
func embedReadSurvives(t *testing.T, name, what string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+name+"$", "-test.count=1")
	cmd.Env = append(os.Environ(), embedReadChild+"="+what)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "embedread: survived "+what) {
		s := string(out)
		if len(s) > 6000 {
			s = s[:6000]
		}
		t.Fatalf("R100: %s ended the process (%v). Its output began:\n%s", what, err, s)
	}
}

// embedReadEditor is an editor as a host runs it: ui's own guard on
// (the test binary's init turns it off: strict), a view attached.
func embedReadEditor(t *testing.T, o Options) (*Editor, *fakeSurface) {
	t.Helper()
	strict.Store(false)
	m := &fakeMaker{}
	ed, err := newEditor(o, m.make)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	return ed, m.last()
}

func embedReadEnd(t *testing.T, ed *Editor, what string) {
	t.Helper()
	ed.CloseDiscard()
	select {
	case <-ed.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not finish")
	}
	fmt.Println("embedread: survived " + what)
}

// BIG. The host's own OnEvent panics (a bug in its badge code): R100 says
// it is reported once and the editor keeps running.
func TestZZEmbedReadPanickingOnEventDoesNotEndTheProcess(t *testing.T) {
	const what = "a panic in the host's OnEvent"
	if os.Getenv(embedReadChild) != what {
		embedReadSurvives(t, "TestZZEmbedReadPanickingOnEventDoesNotEndTheProcess", what)
		return
	}
	var second atomic.Int32
	ed, _ := embedReadEditor(t, Options{Root: localRoot(t), OnEvent: func(ev Event) {
		if ev.Kind == EvOpened && ev.Path == "a.go" {
			panic("embedread: the host's OnEvent panics")
		}
		if ev.Kind == EvOpened && ev.Path == "b.go" {
			second.Add(1)
		}
	}})
	if err := ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a.go shown", func() bool { return ed.State().Path == "a.go" })
	time.Sleep(200 * time.Millisecond) // its EvOpened has reached OnEvent by now
	if err := ed.Open("b.go", Lines{}); err != nil {
		t.Fatalf("the editor did not keep running after the host's OnEvent panicked: %v", err)
	}
	waitFor(t, "EvOpened for b.go after the host's OnEvent panicked", func() bool { return second.Load() > 0 })
	embedReadEnd(t, ed, what)
}

// BIG. The host's OnCloseOutcome panics: typically just as the person
// answers the close modal.
func TestZZEmbedReadPanickingOnCloseOutcomeDoesNotEndTheProcess(t *testing.T) {
	const what = "a panic in the host's OnCloseOutcome"
	if os.Getenv(embedReadChild) != what {
		embedReadSurvives(t, "TestZZEmbedReadPanickingOnCloseOutcomeDoesNotEndTheProcess", what)
		return
	}
	var told atomic.Int32
	ed, _ := embedReadEditor(t, Options{Root: localRoot(t), OnCloseOutcome: func(CloseOutcome) {
		told.Add(1)
		panic("embedread: the host's OnCloseOutcome panics")
	}})
	if err := ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a.go shown", func() bool { return ed.State().Path == "a.go" })
	ed.RequestClose() // every file clean: it closes, and tells
	waitFor(t, "OnCloseOutcome told", func() bool { return told.Load() > 0 })
	time.Sleep(200 * time.Millisecond)
	embedReadEnd(t, ed, what)
}

// embedReadPanicStore is a host's Store whose Stat panics for one file.
type embedReadPanicStore struct{ *memStore }

func (s embedReadPanicStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	if strings.HasSuffix(name, "/boom.go") {
		panic("embedread: the host's Store panics")
	}
	return s.memStore.Stat(ctx, name)
}

// BIG. The host's Store panics in Stat: R100 says a Store panic comes back
// as that call's error, so the Open ends with EvOpenFailed.
func TestZZEmbedReadPanickingStoreDoesNotEndTheProcess(t *testing.T) {
	const what = "a panic in the host's Store"
	if os.Getenv(embedReadChild) != what {
		embedReadSurvives(t, "TestZZEmbedReadPanickingStoreDoesNotEndTheProcess", what)
		return
	}
	st := embedReadPanicStore{newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/boom.go": "package a\n"})}
	var failed atomic.Int32
	ed, _ := embedReadEditor(t, Options{Root: "/mem/ws", Store: st, OnEvent: func(ev Event) {
		if ev.Kind == EvOpenFailed && ev.Path == "boom.go" {
			failed.Add(1)
		}
	}})
	if err := ed.Open("boom.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "EvOpenFailed for the file whose Stat panicked", func() bool { return failed.Load() > 0 })
	embedReadEnd(t, ed, what)
}

// BIG. A job of the editor's own panics on the view's goroutine (every
// Editor method that reaches the workspace is such a job: SetLook, Run,
// Send, the close modal). ui guards its own Event and Frame; the jobs run
// before them, outside it.
func TestZZEmbedReadPanickingJobDoesNotEndTheProcess(t *testing.T) {
	const what = "a panic in a job on the view's goroutine"
	if os.Getenv(embedReadChild) != what {
		embedReadSurvives(t, "TestZZEmbedReadPanickingJobDoesNotEndTheProcess", what)
		return
	}
	ed, _ := embedReadEditor(t, Options{Root: localRoot(t)})
	if err := ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a.go shown", func() bool { return ed.State().Path == "a.go" })
	var ran atomic.Int32
	ed.cl.do(func(port.Host, *ui.Workspace) {
		ran.Add(1)
		panic("embedread: a job of the editor's panics")
	})
	waitFor(t, "the job ran", func() bool { return ran.Load() > 0 })
	time.Sleep(200 * time.Millisecond)
	embedReadEnd(t, ed, what)
}

// BIG on a Fyne host. A view call that panics is raised again on the
// caller (embed.go:1675), which for SetFrame, SetHidden, Focus, Blur and
// Attach is Fyne's main goroutine (embed/fyne pane.go:444, run through
// fyne.Do): nothing recovers there. The comment at embed.go:1877 says an
// exported method's recover ends it; no exported method has one.
func TestZZEmbedReadAViewCallPanicDoesNotReachTheHostThread(t *testing.T) {
	t.Skip("manager ruling 2026-11-26: fails only because test binaries run with strict panics; production catches it (embed.go SetFrame guard; triage 2026-11-26)")
	r := newRig(t, Options{Root: localRoot(t)})
	hook := func(method string) {
		if method == "SetFrame" {
			panic("embedread: the view's SetFrame panics")
		}
	}
	r.sf.hook.Store(&hook)
	var got any
	func() {
		defer func() { got = recover() }()
		r.ed.SetFrame(1, 2, 300, 200)
	}()
	r.sf.hook.Store(nil)
	if got != nil {
		t.Errorf("R100: Editor.SetFrame let the view's panic through to its caller, the host's main thread: %v", got)
	}
}

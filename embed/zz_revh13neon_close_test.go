package embed

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func revh13OnWS(r *rig, fn func(ws *ui.Workspace)) {
	r.sf.on(func(_ port.Client, _ port.Host) {
		if ws := r.ed.cl.ws.Load(); ws != nil {
			fn(ws)
		}
	})
}

func revh13WaitModal(t *testing.T, r *rig, want bool) bool {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var open bool
		revh13OnWS(r, func(ws *ui.Workspace) { open = ws.CloseModalOpen() })
		if open == want {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

// BIG: On a clean file deleted on disk (DiskConflict && !Modified), Close()
// refuses with ErrUnsaved and Unsaved() names "a.go", yet Editor.State().Dirty
// is false and Editor.State().Unsaved is 0. Host state disagrees with
// CloseState / Close / Unsaved.
func TestZZRevH13NeonStateDirtyMatchesUnsavedOnCleanDiskConflict(t *testing.T) {
	st := newMemStore(map[string]string{
		"/mem/ws/a.go": sample,
	})
	r := newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 500 * time.Millisecond})
	r.open("a.go", Lines{From: 1, To: 1})

	// Delete a.go on disk while buffer is clean.
	st.revh10Remove("/mem/ws/a.go")
	revh13OnWS(r, func(ws *ui.Workspace) {
		ws.DocumentOf("a.go").CheckDisk()
	})
	// Pump a frame so observe() updates State().
	revh13OnWS(r, func(*ui.Workspace) {})

	// Premise: Close() refuses and Unsaved() names a.go.
	if err := r.ed.Close(); !errors.Is(err, ErrUnsaved) {
		t.Fatalf("premise: Close() on clean deleted-on-disk file = %v, want ErrUnsaved", err)
	}
	if u := r.ed.Unsaved(); !slices.Contains(u, "a.go") {
		t.Fatalf("premise: Unsaved() = %v, want [a.go]", u)
	}

	// Host state must agree with Unsaved() and Close().
	got := r.ed.State()
	r.ed.CloseDiscard()
	<-r.ed.Done()
	if !got.Dirty || got.Unsaved != 1 {
		t.Fatalf("State() disagrees with Close()/Unsaved() on clean DiskConflict: Dirty=%v Unsaved=%d (want Dirty=true Unsaved=1)", got.Dirty, got.Unsaved)
	}
}

// BIG: Calling RequestClose() on a completely clean editor while input is being
// taken in causes decide(false) to return ErrUnsaved ("input is being taken in;
// try again"). request(false) treats errors.Is(err, ErrUnsaved) as dirty files
// and opens an empty close modal (0 files) with no OnCloseOutcome delivered.
func TestZZRevH13NeonRequestCloseDuringInputOnCleanEditorDoesNotOpenEmptyModal(t *testing.T) {
	st := newMemStore(map[string]string{
		"/mem/ws/a.go": sample,
	})
	outcomes := make(chan CloseOutcome, 4)
	r := newRig(t, Options{
		Root:           "/mem/ws",
		Store:          st,
		CloseWait:      500 * time.Millisecond,
		OnCloseOutcome: func(o CloseOutcome) { outcomes <- o },
	})
	r.open("a.go", Lines{From: 1, To: 1})

	// Hold the input gate as if an event/IME call is in progress on a clean editor.
	if !r.ed.cl.enter() {
		t.Fatal("premise: cl.enter failed")
	}
	r.ed.RequestClose()
	r.ed.cl.leave()

	// Wait briefly to see if RequestClose wrongly opened an empty modal.
	if revh13WaitModal(t, r, true) {
		r.ed.CloseDiscard()
		<-r.ed.Done()
		t.Fatalf("RequestClose on a clean editor during input opened an empty close modal (CloseModalOpen=true)")
	}
	select {
	case o := <-outcomes:
		if o.Kind != Closed && o.Kind != CloseRefused {
			t.Fatalf("unexpected outcome %+v", o)
		}
	case <-time.After(2 * time.Second):
		r.ed.CloseDiscard()
		<-r.ed.Done()
		t.Fatal("RequestClose delivered no OnCloseOutcome")
	}
	r.ed.CloseDiscard()
	<-r.ed.Done()
}

// BIG: When a dirty editor receives both RequestClose() and RequestSleep()
// (joining the same close modal), answering Save all launches two goroutines
// racing decide(false) vs decide(true). When decide(false) wins, RequestSleep's
// decide(true) sees e.closed && sleep && !asleep and returns ErrClosed ->
// CloseRefused, violating the promise that joined requests both succeed.
func TestZZRevH13NeonRequestCloseAndRequestSleepJoinModalBothSucceed(t *testing.T) {
	for trial := range 20 {
		dir := t.TempDir()
		st := newMemStore(map[string]string{
			"/mem/ws/a.go": sample,
		})
		outcomes := make(chan CloseOutcome, 4)
		r := newRig(t, Options{
			Root:           "/mem/ws",
			Store:          st,
			StateDir:       dir,
			CloseWait:      500 * time.Millisecond,
			OnCloseOutcome: func(o CloseOutcome) { outcomes <- o },
		})
		r.open("a.go", Lines{From: 1, To: 1})
		r.sf.key(port.KeyUp, port.ModCmd)
		r.typeOK("// dirty\n")
		r.state("dirty", func(s State) bool { return s.Dirty })

		r.ed.RequestClose()
		r.ed.RequestSleep()
		if !revh13WaitModal(t, r, true) {
			r.ed.CloseDiscard()
			<-r.ed.Done()
			t.Fatalf("trial %d: close modal never opened", trial)
		}

		revh13OnWS(r, func(ws *ui.Workspace) {
			ws.TestAnswerCloseModal(ui.ChooseSaveAll)
		})

		got := make([]CloseOutcome, 0, 2)
		deadline := time.After(5 * time.Second)
		for len(got) < 2 {
			select {
			case o := <-outcomes:
				got = append(got, o)
			case <-deadline:
				r.ed.CloseDiscard()
				<-r.ed.Done()
				t.Fatalf("trial %d: timed out waiting for 2 outcomes, got %+v", trial, got)
			}
		}
		<-r.ed.Done()
		for _, o := range got {
			if o.Kind == CloseRefused {
				t.Fatalf("trial %d: joined RequestClose+RequestSleep got CloseRefused after SaveAll succeeded: %+v", trial, got)
			}
		}
	}
}

// BIG: RequestSleep() on an editor with a memory-only Book draft (no StateDir)
// AND a dirty file wraps ErrUnsaved in ErrNotAsleep, so request(true) opens the
// close modal. When the user chooses Discard all, the file's edits are destroyed
// and THEN RequestSleep still refuses with CloseRefused ("comments kept in
// memory only"), leaving the editor open with the user's edits lost.
func TestZZRevH13NeonRequestSleepWithMemoryDraftDoesNotDiscardEditsBeforeRefusing(t *testing.T) {
	st := newMemStore(map[string]string{
		"/mem/ws/a.go": sample,
	})
	outcomes := make(chan CloseOutcome, 4)
	r := newRig(t, Options{
		Root:           "/mem/ws",
		Store:          st,
		CloseWait:      500 * time.Millisecond,
		OnCloseOutcome: func(o CloseOutcome) { outcomes <- o },
	})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// valuable edit\n")
	r.state("dirty", func(s State) bool { return s.Dirty })

	// Add a memory-only draft comment so Sleep can never succeed.
	r.comment("a.go", Lines{From: 1, To: 1}, "remember this")
	r.state("draft", func(s State) bool { return s.Drafts > 0 })

	r.ed.RequestSleep()
	var modalOpen bool
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case o := <-outcomes:
			r.ed.CloseDiscard()
			<-r.ed.Done()
			if o.Kind != CloseRefused {
				t.Fatalf("expected immediate CloseRefused, got %+v", o)
			}
			return
		default:
		}
		revh13OnWS(r, func(ws *ui.Workspace) {
			modalOpen = ws.CloseModalOpen()
		})
		if modalOpen {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if modalOpen {
		revh13OnWS(r, func(ws *ui.Workspace) {
			ws.TestAnswerCloseModal(ui.ChooseDiscardAll)
		})
		var got CloseOutcome
		select {
		case got = <-outcomes:
		case <-time.After(5 * time.Second):
			r.ed.CloseDiscard()
			<-r.ed.Done()
			t.Fatal("timed out waiting for OnCloseOutcome")
		}
		var bufText string
		revh13OnWS(r, func(ws *ui.Workspace) {
			bufText = ws.DocumentOf("a.go").Buf.Snapshot().Text().String()
		})
		r.ed.CloseDiscard()
		<-r.ed.Done()
		if got.Kind == CloseRefused && !strings.Contains(bufText, "// valuable edit\n") {
			t.Fatalf("RequestSleep opened modal despite non-durable drafts, discarded user's edits (buf=%q), and STILL refused: %+v", bufText, got)
		}
		t.Fatalf("RequestSleep opened close modal even though Sleep is impossible due to memory-only drafts (outcome=%+v)", got)
	}
	r.ed.CloseDiscard()
	<-r.ed.Done()
}

// BIG: When the user types a new edit into a.go while the close modal's Save all
// is writing a.go, saveDoc reports FileSaved (SavedRev >= rev), chooseClose
// closes the modal with OutcomeSaved, and then request(false)'s decide(false)
// refuses with ErrUnsaved -> CloseRefused with the modal closed instead of
// keeping the modal open (or saving the new edit).
func TestZZRevH13NeonRequestCloseTypingDuringSaveAllKeepsModalOpen(t *testing.T) {
	base := newMemStore(map[string]string{
		"/mem/ws/a.go": sample,
	})
	aEntered := make(chan struct{}, 1)
	releaseA := make(chan struct{})
	var relOnce sync.Once
	defer relOnce.Do(func() { close(releaseA) })

	st := &hookStore{
		memStore: base,
		onReplace: func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
			if strings.HasSuffix(name, "/a.go") {
				select {
				case aEntered <- struct{}{}:
				default:
				}
				<-releaseA
			}
			return base.Replace(ctx, name, expect, h, content, o)
		},
	}

	outcomes := make(chan CloseOutcome, 4)
	r := newRig(t, Options{
		Root:           "/mem/ws",
		Store:          st,
		CloseWait:      2 * time.Second,
		OnCloseOutcome: func(o CloseOutcome) { outcomes <- o },
	})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// edit 1\n")
	r.state("dirty", func(s State) bool { return s.Dirty })

	r.ed.RequestClose()
	if !revh13WaitModal(t, r, true) {
		r.ed.CloseDiscard()
		<-r.ed.Done()
		t.Fatal("premise: close modal never opened")
	}
	revh13OnWS(r, func(ws *ui.Workspace) {
		ws.TestAnswerCloseModal(ui.ChooseSaveAll)
	})

	select {
	case <-aEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("a.go Replace never started")
	}

	// New edit arrives while SaveAll is writing edit 1.
	r.typeOK("// edit 2\n")
	relOnce.Do(func() { close(releaseA) })

	var got CloseOutcome
	select {
	case got = <-outcomes:
	case <-time.After(5 * time.Second):
		r.ed.CloseDiscard()
		<-r.ed.Done()
		t.Fatal("timed out waiting for OnCloseOutcome")
	}

	var modalOpen bool
	revh13OnWS(r, func(ws *ui.Workspace) {
		modalOpen = ws.CloseModalOpen()
	})
	r.ed.CloseDiscard()
	<-r.ed.Done()

	if got.Kind == CloseRefused && !modalOpen {
		t.Fatalf("typing during modal SaveAll closed the modal and reported CloseRefused (%+v) instead of keeping the modal open with Left (CloseSaveFailed) or saving the new edit", got)
	}
}

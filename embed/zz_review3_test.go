package embed

// Adversarial review 3 (d-rev3-embed) of 38d8e74. Each test fails only
// because of a defect; see the comment on each.

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// slowReadStore is a memStore whose Read of one file does not come back
// until released (a remote store over a dropped link).
type slowReadStore struct {
	*memStore
	slow    string
	release chan struct{}
}

func (s *slowReadStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if name == s.slow {
		<-s.release
	}
	return s.memStore.Read(ctx, name)
}

// Open now reads a second file with ws.Open on the view's UI goroutine.
// If that read hangs, Close's finish never gets past <-sf.Done(), so it
// never records which files are dirty (e.closing stays nil). After
// CloseWait the waiter gives up and copies that nil into e.lost: Done
// closes with Unsaved() empty and Err() nil, the "everything was saved"
// answer, while a.go's edits were never saved. The person who was asked
// "save?" and said yes loses the edits silently.
func TestZZReview3CloseDuringHungOpenReportsLostEdits(t *testing.T) {
	st := &slowReadStore{
		memStore: newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package a\n"}),
		slow:     "/mem/ws/b.go", release: make(chan struct{}),
	}
	defer close(st.release)
	r := newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 200 * time.Millisecond})
	r.open("a.go", Lines{})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// mine\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	if err := r.ed.Open("b.go", Lines{}); err != nil { // its read hangs on the UI goroutine
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	done := make(chan r95Report, 1)
	go func() { done <- r.saveAllClose() }() // R95: SaveAll, then Close
	var rep r95Report
	select {
	case rep = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("SaveAll+Close never finished")
	}
	if st.get("/mem/ws/a.go") != sample {
		t.Skip("a.go was saved after all")
	}
	if !slices.Contains(rep.unsaved, "a.go") || !errors.Is(rep.err, ErrUnsaved) {
		t.Fatalf("a.go's edits were not saved, yet Close reports Unsaved %v, Err %v", rep.unsaved, rep.err)
	}
}

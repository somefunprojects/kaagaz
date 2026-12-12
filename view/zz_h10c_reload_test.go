package view

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// heldRead is a local store whose next Read waits until released.
type heldRead struct {
	filestore.Local
	armed   chan struct{} // closed: the next Read waits
	entered chan struct{}
	release chan struct{}
}

func (s *heldRead) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	select {
	case <-s.armed:
		s.armed = make(chan struct{}) // once
		close(s.entered)
		<-s.release
	default:
	}
	return s.Local.Read(ctx, name)
}

// h10c: a discard's reload (ReloadSince) applies only if the person has
// not typed since the discard was asked; another writer's edit does not
// stop it. The reload is held in its read while the edit is made.
func TestH10cDiscardReloadNeverOverNewTyping(t *testing.T) {
	for _, between := range []string{"typed", "nothing", "agent"} {
		t.Run(between, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "a.txt")
			writeFile(t, p, "disk\n", 0o644)
			st := &heldRead{Local: filestore.Local{}, armed: make(chan struct{}), entered: make(chan struct{}), release: make(chan struct{})}
			d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			edit := func(actor buffer.ActorID, text string) {
				s := d.Buf.Snapshot()
				cs, _ := change.New(s.Text().Len(), change.Replace{Start: 0, End: 0, Text: text})
				if _, err := d.Buf.Apply(buffer.Tx{Actor: actor, Base: s.Rev(), Changes: cs}); err != nil {
					t.Fatal(err)
				}
			}
			edit(Human, "discarded ")
			rev := d.Buf.Snapshot().Rev()
			close(st.armed)
			if !d.ReloadSince(rev) {
				t.Fatal("the reload did not start")
			}
			<-st.entered // held in its read
			switch between {
			case "typed":
				edit(Human, "kept ")
			case "agent":
				edit(Agent, "agent ")
			}
			close(st.release)
			d.WaitSave()
			got := d.Buf.Snapshot().Text().String()
			want := map[string]string{"typed": "kept discarded disk\n", "nothing": "disk\n", "agent": "disk\n"}[between]
			if got != want {
				t.Fatalf("text %q, want %q", got, want)
			}
		})
	}
}

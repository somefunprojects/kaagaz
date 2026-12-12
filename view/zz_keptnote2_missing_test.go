package view

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// kn2NoHowStore is a host's store that fills Now and Durable but leaves How
// at its zero value (embed's Store is the host's to write; the Result's
// doc never says How must be set, and nothing in view read it before
// except Overwritten). Zero is filestore.Already.
type kn2NoHowStore struct{ filestore.Local }

func (s kn2NoHowStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	res, err := s.Local.Replace(ctx, name, expect, h, content, opt)
	res.How = 0
	return res, err
}

// SMALL: through a host's store that does not set How, a save that writes
// the person's line 2 over the agent's kept line says nothing: overKeptLocked
// reads How's zero (Already) as "nothing was written".
func TestZZKeptnote2HostStoreWithoutHowStillSaysOverwrite(t *testing.T) {
	okSettle(t, 5*time.Millisecond)
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\nthree\nfour\n")
	d, err := OpenDocument(context.Background(), kn2NoHowStore{filestore.Local{Poll: time.Hour}}, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	fabType(t, d, "two", "mine ")
	fabWrite(t, p, "one\nTWO by agent\nthree\nfour\n")
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: the merge did not start")
	}
	d.WaitSave()
	if n := d.MergeNote(); !strings.Contains(n, "kept your edits over agent change at lines 2") {
		t.Fatalf("premise: merge note %q", n)
	}
	d.Save(false)
	d.WaitSave()
	if got := fabDisk(t, p); got != "one\nmine two\nthree\nfour\n" {
		t.Fatalf("premise: disk %q", got)
	}
	if n := d.SavedNote(); n != okOver2 {
		t.Errorf("saved note %q, want %q: the save replaced the agent's line 2", n, okOver2)
	}
}

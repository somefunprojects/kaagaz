package view

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Helpers the cherry-picked reviewer files (zz_slf, zz_slf2) use, which
// live on the parked rebuild (wip/save-looks-rebuild) in files not taken
// here. Same bodies.

func slOpen(t *testing.T, p string) (*Document, *srStore) {
	t.Helper()
	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d, st
}

func s3fWait(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s never came", what)
	}
}

// zzAsking: the document shows a question, not a plain failure or idle.
func zzAsking(d *Document) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.askingLocked()
}

func zzLook(d *Document) chan struct{} {
	done := make(chan struct{})
	go func() { d.CheckDisk(); close(done) }()
	return done
}

func zzRefuse(t *testing.T, d *Document) {
	t.Helper()
	d.Save(false)
	d.WaitSave()
	if !zzAsking(d) {
		st, why := d.Status()
		t.Fatalf("premise: the save is refused and asked: %v %q", st, why)
	}
}

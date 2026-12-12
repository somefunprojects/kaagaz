package embed

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// panicAfterWrite is a host's store whose Replace writes, then panics.
type panicAfterWrite struct{ *memStore }

func (p panicAfterWrite) Replace(ctx context.Context, name string, e filestore.Expect, h filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	if _, err := p.memStore.Replace(ctx, name, e, h, b, o); err != nil {
		return filestore.Result{}, err
	}
	panic("the host's store, after writing")
}

// The map's row 61: a host's store that panics in Replace may have written
// first, so the save is in doubt (filestore.ErrUnknownOutcome), never
// refused: retired, its bytes are a ghost. The panic is still the call's
// error (R100, PanicError).
func TestR106HostStorePanicAfterWritingIsInDoubt(t *testing.T) {
	const name = "/mem/ws/a.go"
	m := newMemStore(map[string]string{name: "old\n"})
	h := hostStore{s: panicAfterWrite{m}}
	content := []byte("new\n")
	_, err := h.Replace(context.Background(), name, filestore.Expect{Hash: sha256.Sum256([]byte("old\n"))}, sha256.Sum256(content), content, filestore.Options{})
	var pe *PanicError
	if !errors.Is(err, filestore.ErrUnknownOutcome) || !errors.As(err, &pe) {
		t.Fatalf("a Replace that wrote, then panicked: %v; want in doubt (ErrUnknownOutcome) carrying the PanicError", err)
	}
	if got := m.get(name); got != "new\n" {
		t.Fatalf("premise: the store holds %q", got)
	}
}

package ui

// failReadMemStore, as it is on the parked discard-fail branch
// (5252ecfb4, ui/discard_fail_test.go): the review round-4 tests
// (zz_dfrev4_hungclose_test.go) use it. Reads of a file whose name ends in
// a key of gates wait for that gate; of one in errs, fail with that error.

import (
	"context"
	"strings"
	"sync"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

type failReadMemStore struct {
	*memStore
	mu    sync.Mutex
	errs  map[string]error
	gates map[string]chan struct{}
}

func (s *failReadMemStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	var gate chan struct{}
	for suf, ch := range s.gates {
		if strings.HasSuffix(name, "/"+suf) {
			gate = ch
			break
		}
	}
	s.mu.Unlock()
	if gate != nil {
		<-gate
	}
	s.mu.Lock()
	for suf, err := range s.errs {
		if strings.HasSuffix(name, "/"+suf) {
			s.mu.Unlock()
			return nil, filestore.Identity{}, err
		}
	}
	s.mu.Unlock()
	return s.memStore.Read(ctx, name)
}

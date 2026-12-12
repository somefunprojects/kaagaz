package view

// R109 at the document: its write identity is the folder its opening read
// held and its name there. Real files, the real store.

import (
	"context"
	"sync"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

type r109HookStore struct {
	filestore.Store
	mu        sync.Mutex
	onReplace func()
}

func (h *r109HookStore) Replace(ctx context.Context, name string, expect filestore.Expect, newHash filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	h.mu.Lock()
	fn := h.onReplace
	h.onReplace = nil
	h.mu.Unlock()
	if fn != nil {
		fn()
	}
	return h.Store.Replace(ctx, name, expect, newHash, content, opt)
}

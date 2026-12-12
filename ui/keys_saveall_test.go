package ui

import (
	"context"
	"sync"

	"path/filepath"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// gatedStore holds one file's Replace until gate closes.
type gatedStore struct {
	*memStore
	name    string
	gate    chan struct{}
	entered chan struct{}
	once    sync.Once
}

func (s *gatedStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	if filepath.Base(name) == s.name {
		s.once.Do(func() { close(s.entered); <-s.gate })
	}
	return s.memStore.Replace(ctx, name, expect, h, content, opt)
}

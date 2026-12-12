//go:build darwin || linux

package filestore

// The review tests were written against the first two stores, whose only
// mutation was Write(name, data, seen) with seen == nil meaning "write
// whatever is there". That call no longer exists (rulings R8, R15). So that
// the reviewers' scenarios stay as they wrote them, the old call is spelled
// here, for tests only, in terms of what the editor now does:
//
//   - seen != nil: Replace conditional on that identity.
//   - seen == nil ("forced"): read the file, then Replace conditional on
//     what was just read. That is the editor's "overwrite": the user is
//     shown what is on disk and overwrites exactly that.
//
// It never passes Options.Overwrite: a file that cannot be replaced is
// refused, as the editor refuses it.

import (
	"context"
	"crypto/sha256"
	"errors"
	"syscall"
)

func (l Local) Write(ctx context.Context, name string, data []byte, seen *Identity) (Identity, error) {
	res, err := l.write(ctx, name, data, seen, Options{})
	return res.Now, err
}

func (l Local) write(ctx context.Context, name string, data []byte, seen *Identity, opt Options) (Result, error) {
	if seen == nil {
		_, cur, err := l.Read(ctx, name)
		if err != nil {
			return Result{}, err
		}
		seen = &cur
	}
	e, ok := seen.Expect()
	if !ok {
		return Result{}, errors.New(name + ": a conditional write needs a hashed identity")
	}
	res, err := l.Replace(ctx, name, e, sha256.Sum256(data), data, opt)
	if err == nil && !res.Now.Hashed { // changed again right after: still report what we wrote
		res.Now.Exists, res.Now.Hash, res.Now.Hashed, res.Now.Size = true, sha256.Sum256(data), true, int64(len(data))
	}
	return res, err
}

// swap is the exchange, for the one review test that logs what a volume
// answers. Since R43 a save never exchanges, and the store has no exchange
// to ask (R10: none is tried here either).
func swap(a, b string) error { return syscall.ENOTSUP }

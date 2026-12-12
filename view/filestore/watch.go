package filestore

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// liveWatches counts active Local.Watch goroutines in this process so each
// watch's slow sweep runs every N ticks (every open small file is re-hashed
// within about N * Poll). watchPhase staggers phases across watches.
var (
	liveWatches atomic.Int64
	watchPhase  atomic.Uint64
)

// statMatches reports whether two identities have the same stat hints
// (dev, ino, size, mtime, ctime, kind, mode/bits, uid/gid, flags, nlink).
// Hash, Hashed, Entry, and Linked are excluded because Stat does not set them.
func statMatches(a, b Identity) bool {
	if a.Exists != b.Exists {
		return false
	}
	if !a.Exists {
		return true
	}
	return a.Kind == b.Kind &&
		a.Dev == b.Dev &&
		a.Ino == b.Ino &&
		a.Size == b.Size &&
		a.ModTime.Equal(b.ModTime) &&
		a.ChangeTime.Equal(b.ChangeTime) &&
		a.Mode == b.Mode &&
		a.Bits == b.Bits &&
		a.UID == b.UID &&
		a.GID == b.GID &&
		a.Flags == b.Flags &&
		a.Nlink == b.Nlink
}

// readHash reads and hashes name without retaining the file bytes.
// Files larger than smallFile are returned as hints only (Hashed == false).
func (l Local) readHash(ctx context.Context, name string) (Identity, error) {
	s := l.os()
	t, err := l.resolve(s, name)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) {
			return Identity{}, nil
		}
		return Identity{}, err
	}
	defer s.Close(t.D)
	at, _ := l.entryOf(s, t)
	for range 3 {
		fd, st, err := openRegular(s, t, t.b)
		if errors.Is(err, syscall.ENOENT) {
			return Identity{}, nil
		}
		if errors.Is(err, ErrChanged) || errors.Is(err, syscall.ELOOP) {
			continue
		}
		if err != nil {
			return Identity{}, named(name, err)
		}
		if st.size > smallFile {
			s.Close(fd)
			return identityOf(st), nil
		}
		_, h, fst, err := readFd(ctx, s, fd, false)
		s.Close(fd)
		if err != nil {
			return Identity{}, named(name, err)
		}
		id := hashedIdentity(fst, h)
		id.Entry = at
		id.Linked = t.linked
		return id, nil
	}
	return Identity{}, named(name, ErrTorn)
}

// lookFull is a full poll: stat, and for a regular file up to smallFile its
// content hash too. Used at Watch start and on each watch's slow-sweep tick.
func (l Local) lookFull(name string) Identity {
	ctx := context.Background()
	id, err := l.Stat(ctx, name)
	if err != nil {
		return Identity{Exists: true, Kind: Other} // not a file any more: a change
	}
	if id.Exists && id.Size <= smallFile {
		if full, err := l.readHash(ctx, name); err == nil {
			return full
		}
	}
	return id
}

// lookStat is the fast-path poll: stat only, reading and hashing only when
// the stat differs from last (and the file is at most smallFile).
func (l Local) lookStat(name string, last Identity) Identity {
	ctx := context.Background()
	id, err := l.Stat(ctx, name)
	if err != nil {
		return Identity{Exists: true, Kind: Other} // not a file any more: a change
	}
	if !id.Exists {
		return id
	}
	if statMatches(id, last) {
		return last
	}
	if id.Size <= smallFile {
		if full, err := l.readHash(ctx, name); err == nil {
			return full
		}
	}
	return id
}

// watchStep looks once. A small file whose read failed (a stat-only
// Identity where a hash was wanted) is looked at in full on the next tick,
// as before the stat fast path, not only at the next sweep.
func watchStep(l Local, name, what string, report func(string, any, []byte), fn func(Identity), last *Identity, retry *bool, sweep bool) {
	defer safego.Catch(what, report)
	var now Identity
	if sweep || *retry {
		now = l.lookFull(name)
	} else {
		now = l.lookStat(name, *last)
	}
	*retry = now.Exists && now.Kind == Regular && !now.Hashed && now.Size <= smallFile
	if now != *last {
		*last = now
		fn(now)
	}
}

// Watch polls on its own goroutine and delivers fn synchronously. Each tick
// stats the file and reads/hashes a small file (<= 1 MiB) only when its stat
// changed; once liveWatches ticks have passed since its last full look it re-reads and hashes in
// full so a lying stat (same size, mtime and ctime, different bytes) is still
// noticed within about liveWatches * Poll. The poll decides nothing about a
// file, it only says "look".
func (l Local) Watch(name string, fn func(Identity)) (func(), error) {
	poll := l.Poll
	if poll <= 0 {
		poll = defaultPoll
	}
	done := make(chan struct{})
	last := l.lookFull(name)
	report := l.OnPanic
	if report == nil {
		report = safego.Unowned
	}
	what := "filestore: Local's watch of " + name
	liveWatches.Add(1)
	phase := watchPhase.Add(1)
	safego.Go("filestore: Local's watch", report, func() {
		t := time.NewTicker(poll)
		defer t.Stop()
		// since counts ticks since this watch's last full look; it sweeps
		// once since reaches the number of live watches, so a sweep comes
		// within the largest N seen meanwhile, however N changes. The
		// starting value (phase) staggers watches opened together.
		since := int64(phase % 64)
		retry := false
		for {
			select {
			case <-done:
				return
			case <-t.C:
			}
			since++
			sweep := since >= liveWatches.Load()
			if sweep {
				since = 0
			}
			// One look at a time guarded: a panic is reported and the
			// watch goes on (a document never stops hearing of changes).
			watchStep(l, name, what, report, fn, &last, &retry, sweep)
		}
	})
	var once sync.Once
	return func() {
		once.Do(func() {
			liveWatches.Add(-1)
			close(done)
		})
	}, nil
}

package front

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// The cap (Options.Cap) is kept with R49a's lock files: a repo's lock is
// held exactly while a gopls started by a front runs for it, and the
// kernel drops it with its process (kill -9 included), so the held ones
// are the live slots. A start counts them under LockDir/lookup.slots (held
// for that count only, so two starts cannot both take the last slot),
// which also lists the locks claimed: a start probes only those (dropping
// the ones no longer held) and adds its own, so its cost does not grow with
// lock files left behind. A lock's mtime is its gopls's last question
// (touch). At the cap, the start asks the least recently asked one to stop
// by creating lookup-<hash>.stop next to its lock; the front holding it
// sees that at its next tick (≤ 1 s) and stops it. The asking query gets
// index answers meanwhile; a later one finds the slot free.

// busyReason starts the RetryError of a start refused at the cap.
const busyReason = "waiting for a free slot"

const stopAge = 10 * time.Second // an older stop request was not taken: its holder does not tick

// lockPath is R49a's lock file of the repository common.
func (fr *Front) lockPath(common string) string {
	h := sha256.Sum256([]byte(common))
	return filepath.Join(fr.o.LockDir, fmt.Sprintf("lookup-%x.lock", h[:8]))
}

// claim takes the repo's R49a lock for a start within the cap. nil, nil
// without a LockDir; ErrElsewhere when another front holds it; a
// RetryError (busyReason) at the cap, or when lookup.slots stays held
// (a peer stopped or hung while counting) for slotsWait.
func (fr *Front) claim(common string) (*os.File, error) { return fr.claimCtx(fr.ctx, common) }

// claimCtx is claim, cut by ctx (a stop-now).
func (fr *Front) claimCtx(ctx context.Context, common string) (*os.File, error) {
	if fr.o.LockDir == "" {
		return nil, nil
	}
	_, capN, _ := fr.limits()
	g, err := diskguard.OpenFile(filepath.Join(fr.o.LockDir, "lookup.slots"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	defer g.Close()
	if err := tryFlock(ctx, g); err != nil {
		return nil, err
	}
	lock, err := fr.takeLock(common)
	if err != nil {
		return nil, err
	}
	_ = diskguard.Remove(stopFile(lock)) // a dead holder's request, cap or none
	// lookup.slots lists the locks claimed; those no longer held go now.
	var live []string
	b := make([]byte, 64<<10)
	n, _ := g.ReadAt(b, 0)
	for _, name := range strings.Fields(string(b[:n])) {
		p := filepath.Join(fr.o.LockDir, filepath.Base(name))
		if p != lock.Name() && !slices.Contains(live, p) && probe(p, false) {
			live = append(live, p)
		}
	}
	list := func(ps ...string) {
		var w strings.Builder
		for _, p := range ps {
			w.WriteString(filepath.Base(p) + "\n")
		}
		if g.Truncate(0) == nil {
			_, _ = g.WriteAt([]byte(w.String()), 0)
		}
	}
	if capN < 0 {
		list(append(live, lock.Name())...)
		return lock, nil
	}
	type slot struct {
		path          string
		asked         time.Time
		leaving, deaf bool
	}
	var held []slot
	asked := map[string]bool{}
	for _, p := range live {
		s := slot{path: p}
		if fi, err := diskguard.Stat(p); err == nil {
			s.asked = fi.ModTime()
		}
		if _, err := diskguard.Stat(stopName(p)); err == nil {
			s.leaving = fr.stopSeen(p) < stopAge // by this process's clock: no wall time compared
			s.deaf = !s.leaving                  // not taken: an older front; counted, never asked again
			asked[p] = true
		}
		held = append(held, s)
	}
	withLock(&fr.mu, func() { maps.DeleteFunc(fr.stops, func(p string, _ time.Time) bool { return !asked[p] }) })
	if len(held) < capN {
		list(append(live, lock.Name())...)
		touch(lock)
		return lock, nil
	}
	list(live...)
	fr.unlock(lock)
	busy := &lookup.RetryError{Reason: fmt.Sprintf("%s (%d of %d running)", busyReason, len(held), capN)}
	held = slices.DeleteFunc(held, func(s slot) bool { return s.deaf })
	if len(held) == 0 || slices.ContainsFunc(held, func(s slot) bool { return s.leaving }) {
		return nil, busy // one is on its way out
	}
	lru := slices.MinFunc(held, func(a, b slot) int { return a.asked.Compare(b.asked) })
	if err := diskguard.WriteFile(stopName(lru.path), nil, 0o600); err == nil {
		select { // in case it is ours
		case fr.kick <- struct{}{}:
		default:
		}
	}
	return nil, busy
}

// heldElsewhere: another front holds common's lock now, probed under
// lookup.slots as a start counts (so no start sees the probe's shared
// lock, and this front's takeLock, under it too, has counted its own);
// false without a LockDir, or when lookup.slots stays busy past a moment
// (a start then finds out).
func (fr *Front) heldElsewhere(ctx context.Context, common string) bool {
	if fr.o.LockDir == "" {
		return false
	}
	g, err := diskguard.OpenFile(filepath.Join(fr.o.LockDir, "lookup.slots"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return false
	}
	defer g.Close()
	ctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if tryFlock(ctx, g) != nil {
		return false
	}
	p, mine := fr.lockPath(common), false
	withLock(&fr.ownMu, func() { mine = fr.own[p] > 0 })
	return !mine && probe(p, false)
}

const (
	slotsWait = 2 * time.Second // the most a start waits for lookup.slots
	pruneMax  = 32              // stale lock files removed per tick
)

// prune removes up to max lock files nobody holds (crashed holders'),
// under lookup.slots if it is free now: off every question's path (the
// tick runs it), as an unlink costs up to ms under load.
func (fr *Front) prune(max int) {
	if fr.o.LockDir == "" {
		return
	}
	g, err := diskguard.OpenFile(filepath.Join(fr.o.LockDir, "lookup.slots"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return
	}
	defer g.Close()
	if flock(g, syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return // a start counts: next time
	}
	names, _ := diskguard.Glob(filepath.Join(fr.o.LockDir, "lookup-????????????????.lock"))
	for _, p := range names {
		if max > 0 && !probe(p, true) {
			max--
		}
	}
}

// stopSeen is how long ago this front first saw the stop request of the
// lock at p (monotonic).
func (fr *Front) stopSeen(p string) time.Duration {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	if fr.stops == nil {
		fr.stops = map[string]time.Time{}
	}
	t, ok := fr.stops[p]
	if !ok {
		t = time.Now()
		fr.stops[p] = t
	}
	return time.Since(t)
}

// tryFlock takes g's exclusive lock, polling, until ctx or slotsWait.
func tryFlock(ctx context.Context, g *os.File) error {
	end := time.Now().Add(slotsWait)
	for {
		err := flock(g, syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		if time.Now().After(end) {
			return &lookup.RetryError{Reason: busyReason + " (another editor holds the slot count)"}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// takeLock takes the repo's R49a lock: an flock, which the kernel drops
// when this process dies, so a stale file never blocks. ErrElsewhere when
// another front holds it. Lock files are removed on release (unlock) and
// pruned (probe), so the file locked must still be the one at the path.
func (fr *Front) takeLock(common string) (*os.File, error) {
	for range 8 {
		f, err := diskguard.OpenFile(fr.lockPath(common), os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, err
		}
		if err := flock(f, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			f.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return nil, lookup.ErrElsewhere
			}
			return nil, err
		}
		if !atPath(f) {
			f.Close() // removed between our open and our lock: take the new one
			continue
		}
		withLock(&fr.ownMu, func() { fr.owned(f.Name(), 1) })
		if err := f.Truncate(0); err == nil {
			_, _ = f.WriteAt([]byte(fmt.Sprintf("%d %s\n", os.Getpid(), fr.o.Owner)), 0)
		}
		return f, nil
	}
	return nil, lookup.ErrElsewhere
}

// atPath: f is still the file at its name.
func atPath(f *os.File) bool {
	a, err1 := f.Stat()
	b, err2 := diskguard.Stat(f.Name())
	return err1 == nil && err2 == nil && os.SameFile(a, b)
}

func flock(f *os.File, how int) error {
	for {
		err := syscall.Flock(int(f.Fd()), how)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

// probe: some open file (another process's, or another of this one's)
// holds p's flock. The probe takes a shared lock for a moment, under
// lookup.slots, which every start of a front holds. With remove, a file
// nobody holds (a dead holder's) is removed while probed: no front creates
// p meanwhile, and one that opened it before finds it gone (takeLock).
func probe(p string, remove bool) bool {
	f, err := diskguard.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	if errors.Is(flock(f, syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK) {
		return true
	}
	if remove {
		_ = diskguard.Remove(p)
	}
	return false
}

func stopName(lockPath string) string { return strings.TrimSuffix(lockPath, ".lock") + ".stop" }

func stopFile(lock *os.File) string { return stopName(lock.Name()) }

// stopAsked: a stop was asked of the gopls holding lock. A request left by
// a dead holder was removed by the claim that took lock, so any there now
// is new; no wall time is compared (since is not used: the clock may
// step). The request stays, marking the slot as leaving, until the lock is
// released.
func stopAsked(lock *os.File, since time.Time) bool {
	if lock == nil {
		return false
	}
	_, err := diskguard.Stat(stopFile(lock))
	return err == nil
}

// touch stamps the lock with a question's time (its LRU order).
func touch(lock *os.File) {
	if lock != nil {
		now := time.Now()
		_ = diskguard.Chtimes(lock.Name(), now, now)
	}
}

// unlock releases a lock taken by takeLock: its stop request and the file
// itself are removed while it is held (so lock files do not pile up),
// then closing drops the flock.
func unlock(f *os.File) {
	if f != nil {
		_ = diskguard.Remove(stopFile(f))
		if atPath(f) {
			_ = diskguard.Remove(f.Name())
		}
		f.Close()
	}
}

// unlock is unlock, then f no longer counted as this front's: after the
// close, so a held lock of its own is never taken for elsewhere.
func (fr *Front) unlock(f *os.File) {
	unlock(f)
	if f != nil {
		withLock(&fr.ownMu, func() { fr.owned(f.Name(), -1) })
	}
}

// owned counts n more of this front's opens of the lock at p (ownMu held).
func (fr *Front) owned(p string, n int) {
	if fr.own == nil {
		fr.own = map[string]int{}
	}
	if fr.own[p] += n; fr.own[p] <= 0 {
		delete(fr.own, p)
	}
}

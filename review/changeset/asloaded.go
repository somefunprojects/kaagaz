package changeset

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// The tree as loaded (R61). What a review claims is of the working tree as
// the load read it. A load leaves, beside the manifest, the stat of every
// file, symlink and special object it read; Moved looks at them again by
// stats (size, times, inode, permission bits), then asks git's listing
// again (relist), and names the first path that differs. It
// reads no content and decides only that the tree may have moved, never
// that it is the same (R22.5: a store through a shared mapping leaves the
// stat alone), so it can withdraw a claim and never makes one. Not looked
// at again: .git units (R48: their bytes are never a reason for anything)
// and the inside of a tree not examined (one atom already, outside any
// proof).
type asLoaded struct {
	top   string
	stats map[string]fileStat // files, symlinks and special objects as read
	order []string
	// same are stats seen after the load for files whose bytes were
	// hashed again and found as loaded (git's list: a touch): the next
	// look compares with these, so the file is not hashed again.
	mu   sync.Mutex
	same map[string]fileStat
}

func (a *asLoaded) was(p string) fileStat {
	a.mu.Lock()
	defer a.mu.Unlock()
	if st, ok := a.same[p]; ok {
		return st
	}
	return a.stats[p]
}

func (a *asLoaded) keep(p string, st fileStat) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.same == nil {
		a.same = map[string]fileStat{}
	}
	a.same[p] = st
}

func recordLoaded(w *walker) *asLoaded {
	a := &asLoaded{top: w.top, stats: map[string]fileStat{}}
	for p, e := range w.m.Entries {
		switch e.Type {
		case TypeFile, TypeSymlink, TypeSpecial:
			if st, ok := w.first[p]; ok {
				a.stats[p] = st
				a.order = append(a.order, p)
			}
		}
	}
	slices.Sort(a.order)
	return a
}

// Moved looks at the working tree again by stats and git's listing and
// returns the first path that is not as the load read it ("" when none is
// seen, which proves nothing more than that), or the top directory "." when
// git's listing failed. It returns "" for a change set whose target is not the
// working tree. It can take a while on a big tree: callers run it off the
// UI goroutine.
func (cs *ChangeSet) Moved(ctx context.Context) (string, error) {
	if p, err := cs.Restat(ctx); p != "" || err != nil || cs.loaded == nil {
		return p, err
	}
	return cs.listed.relist(ctx)
}

// Restat is Moved's first half: the stats of the files the load read (the
// review's rows) only, no git list; "" says nothing of a file it holds no
// row for.
func (cs *ChangeSet) Restat(ctx context.Context) (string, error) {
	a := cs.loaded
	if a == nil {
		return "", nil
	}
	for i, p := range a.order {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return "", err
			}
		}
		now, was := lstatOf(a.abs(p)), a.was(p)
		if was.mode.IsRegular() || was.mode&os.ModeSymlink != 0 {
			// the whole stat: size, mtime, inode, the permission bits and
			// ctime, which every write and chmod moves (cp -p keeps mtime,
			// not ctime). On git's list a stat that moved with the kind
			// and the owner's exec bit (what git keeps of a mode: a chmod
			// of it is a change the review shows) and the bytes or link
			// target as loaded is no change (case C: a touch, an atomic
			// replace), and is kept, so the next look does not hash the
			// file again.
			if now != was {
				if now.mode.Type() != was.mode.Type() || now.mode&0o100 != was.mode&0o100 || !cs.sameBytes(p, now.mode) {
					return p, nil
				}
				a.keep(p, now)
			}
		} else if !now.sameObject(was) {
			return p, nil
		}
	}
	return "", nil
}

func (a *asLoaded) abs(p string) string { return filepath.Join(a.top, filepath.FromSlash(p)) }

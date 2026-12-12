package workspace

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Fence re-validates the worktree boundary for one query. The snapshot's
// paths were inside the worktree when the walk listed their directories;
// a .git that appears later in one of them (git init, git worktree add)
// makes that directory another worktree, and its files must not be
// answered from. A query asks the fence about each path it is about to
// answer from (Inside) and about the nested roots the walk stopped at
// (Moved); either moving means the boundary set moved and the answer is
// "workspace changed", never hits.
//
// Cost: one lstat per directory per query (memoized for the query); a
// directory whose key still equals the one the walk took before listing it
// has the same entries, so it is not listed again. A changed or racy key
// re-lists the directory and looks for ".git" in any case, as the walk
// does. A Fence is for one goroutine and one query; Close it.
type Fence struct {
	s    *Snapshot
	root *os.File
	memo map[string]fenceState
	reg  map[string]bool // worktrees the registry names under the root now
}

type fenceState uint8

const (
	fenceInside  fenceState = iota + 1 // a directory, no .git in it
	fenceGone                          // no longer a directory here: nothing below is checked (Recheck says gone)
	fenceCrossed                       // holds a .git: another worktree
)

// Fence opens the snapshot's root (ErrWorkspaceChanged when it no longer
// names the worktree, as Verify), reads the worktree registry and returns a
// fence for one query. A directory the registry names now is another
// worktree, .git or not (ruling B-c).
func (s *Snapshot) Fence() (*Fence, error) {
	root, err := gitobj.GuardValue(nil, func() (*os.File, error) { return openRoot(s.ID) })
	if err != nil {
		return nil, err
	}
	reg, err := readRegistry(s.ID, s.reg)
	if err != nil {
		root.Close()
		return nil, err
	}
	return &Fence{s: s, root: root, memo: map[string]fenceState{}, reg: reg.under()}, nil
}

// Close releases the fence's root descriptor.
func (f *Fence) Close() error { return f.root.Close() }

// Inside reports whether the file path p (slash, relative to the root)
// is still in this worktree: no directory on its chain, the root excluded,
// now holds a .git or is named by the registry. When it returns false, crossed names that directory.
func (f *Fence) Inside(p string) (ok bool, crossed string) {
	dir := ""
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		dir = p[:i]
	}
	for i := 0; dir != ""; {
		j := strings.IndexByte(dir[i:], '/')
		d := dir
		if j >= 0 {
			d = dir[:i+j]
		}
		switch f.state(d) {
		case fenceCrossed:
			return false, d
		case fenceGone:
			return true, ""
		}
		if j < 0 {
			break
		}
		i += j + 1
	}
	return true, ""
}

// Moved returns a nested root the walk stopped at that neither holds a
// .git nor is named by the registry now (it is now part of this worktree,
// unsearched until a refresh), or "".
func (f *Fence) Moved() string {
	for _, d := range f.s.Skipped.NestedRoots {
		if f.reg[d] {
			continue
		}
		rec := f.s.dirs[d]
		k, key, err := statAt(f.root, filepath.FromSlash(d))
		if err != nil || k != kindDir {
			continue // gone or replaced: nothing of it was searched or is answered
		}
		if !rec.racy && rec.key == key {
			if rec.nested {
				continue // same listing: still holds its .git
			}
			return d // stopped at for the registry alone, no longer registered
		}
		if held, err := f.holdsGitNow(d); err == nil && !held {
			return d
		}
	}
	return ""
}

func (f *Fence) state(d string) fenceState {
	if st, ok := f.memo[d]; ok {
		return st
	}
	st := f.check(d)
	f.memo[d] = st
	return st
}

// check is called parent first, so every component above d was found to
// be a directory (not a symlink) by this query.
func (f *Fence) check(d string) fenceState {
	if f.reg[d] {
		return fenceCrossed
	}
	k, key, err := statAt(f.root, filepath.FromSlash(d))
	if err != nil || k != kindDir {
		return fenceGone
	}
	if rec, ok := f.s.dirs[d]; ok && !rec.racy && !rec.nested && rec.key == key {
		return fenceInside
	}
	held, err := f.holdsGitNow(d)
	switch {
	case err != nil:
		return fenceGone
	case held:
		return fenceCrossed
	}
	return fenceInside
}

func (f *Fence) holdsGitNow(d string) (bool, error) {
	return gitobj.GuardValue(nil, func() (bool, error) {
		dir, err := openDirAt(f.root, filepath.FromSlash(d))
		if err != nil {
			return false, err
		}
		defer dir.Close()
		ents, err := dir.ReadDir(-1)
		if err != nil {
			return false, err
		}
		return holdsGit(ents), nil
	})
}

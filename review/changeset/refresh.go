package changeset

import (
	"context"
	"errors"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Refresh: a change set loaded again with a few paths read anew, for a
// save. The editor knows which file it just wrote; reading that one file
// and building the change set again from the last load's manifests puts
// that file's rows on screen in a few tens of milliseconds, where a load
// reads the whole tree. The editor then loads in full behind it, as before:
// Refresh never stands in for a load, it only goes first.
//
// What it promises: the result is what Load would return if, since cs was
// loaded, only the named paths had changed on disk. Every other path is as
// cs read it. The named paths are read as the walk reads them (R22.5): the
// hash, a stat before and after, and a second read that must agree.
//
// Where that cannot be kept simply, it refuses (ErrNoRefresh) and the
// caller loads in full: a path that is not a regular file in cs and on disk
// now, a path under .git or naming a git configuration file (.gitignore and
// the like change what the walk leaves out), a base whose name resolves to
// another commit now, a change set that was torn, has
// an unreadable change, has submodules, or whose base is not from the
// repository.

// ErrNoRefresh: the change set cannot be refreshed in place; load it again.
var ErrNoRefresh = errors.New("changeset: cannot refresh in place; load again")

// refreshState is what a load of the working tree keeps for Refresh.
type refreshState struct {
	spec string            // the base as the caller named it: resolved again by each Refresh
	pre  []string          // the warnings before finish
	oid  map[string]string // the base's blob id by path
	alg  gitobj.Algo
	o    Options // without the memo: the caller's, passed to Refresh again
}

// newRefreshState records what Refresh needs from a load of the working
// tree: nil when the base has submodules (their blobs come from other
// stores).
func newRefreshState(cs *ChangeSet, spec string, bsrc *repoBlobs, main *gitobj.Store, alg gitobj.Algo, o Options) *refreshState {
	if len(bsrc.gitlinks) > 0 {
		return nil
	}
	oid := make(map[string]string, len(bsrc.oid))
	for p, id := range bsrc.oid {
		if bsrc.store[p] != main {
			return nil
		}
		oid[p] = id
	}
	o.Memo = nil
	return &refreshState{spec: spec, pre: slices.Clone(cs.Warnings), oid: oid, alg: alg, o: o}
}

// Refresh returns cs loaded again with the paths named (slash-separated,
// relative to cs.Dir) read anew from disk, or ErrNoRefresh. also are read
// anew too where cs holds them as files, and left out where it does not: an
// editor's open files, so that rows shown under an open buffer are as new as
// a load's would be, while a file the change set never showed stays unseen
// until the full load. memo is the caller's, as Options.Memo. cs is not
// changed.
func (cs *ChangeSet) Refresh(ctx context.Context, paths, also []string, memo *gitobj.Memo) (*ChangeSet, error) {
	st := cs.again
	if st == nil || cs.Torn || cs.loaded == nil || cs.targetM == nil || cs.baseM == nil || len(paths) == 0 || cs.Base.Source != SourceRepository {
		return nil, ErrNoRefresh
	}
	for _, f := range cs.Files {
		if f.Status == Unreadable || f.Path() == BudgetPath {
			return nil, ErrNoRefresh
		}
	}
	o := st.o
	o.Memo = memo
	bud := o.budget(ctx)
	w := &walker{top: cs.Dir, b: bud, base: cs.baseM, retainMax: int64(o.hugeBytes()), loadBytes: o.loadBytes(),
		first: maps.Clone(cs.loaded.stats), over: map[string]bool{}, data: map[string][]byte{}}
	w.m = NewManifest()
	maps.Copy(w.m.Entries, cs.targetM.Entries)
	for p, e := range cs.target {
		if e.Data != nil {
			w.data[p] = e.Data
		}
	}
	read := slices.Clone(paths)
	for _, p := range also {
		if prev, ok := w.m.Entries[p]; ok && prev.Type == TypeFile && !slices.Contains(paths, p) {
			read = append(read, p)
		}
	}
	lists := map[string][]string{}
	for _, p := range read {
		if !refreshable(p) || !w.spelledAsListed(p, lists) {
			return nil, ErrNoRefresh
		}
		if prev, ok := w.m.Entries[p]; !ok || prev.Type != TypeFile {
			return nil, ErrNoRefresh
		}
		e, data, fst := w.readEntry(p)
		if e.Type != TypeFile {
			return nil, ErrNoRefresh
		}
		// the recheck of the walk (R22.5): the same stat, and a second
		// read that agrees
		full := w.abs(p)
		if lstatOf(full) != fst {
			return nil, ErrNoRefresh
		}
		if e2, _, st2, err := w.hashFile(full, false); err != nil || st2 != fst || e2 != e {
			return nil, ErrNoRefresh
		}
		w.m.Entries[p], w.first[p] = e, fst
		if data != nil {
			w.data[p] = data
		} else {
			delete(w.data, p)
		}
	}
	lt, err := o.list.refreshed(ctx, w, cs.baseM, st.oid, read)
	if err != nil {
		return nil, err
	}
	o.list = lt
	again := *st
	again.o.list = lt
	st = &again
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r, err := openRepo(bud, cs.Dir)
	if err != nil {
		return nil, ErrNoRefresh
	}
	defer r.close()
	r.memo = memo
	// a base named by a ref ("HEAD", a branch) that names another commit
	// now (a commit, a switch): a load diffs against the new one
	if b, err := r.rev(st.spec); err != nil || b.rev.ID != cs.Base.ID || b.algo != st.alg {
		return nil, ErrNoRefresh
	}
	store := r.store(st.alg)
	bsrc := &repoBlobs{oid: st.oid, store: map[string]*gitobj.Store{}, gitlinks: map[string]bool{}, gitDir: map[*gitobj.Store]string{store: r.gitDir}}
	for p := range st.oid {
		bsrc.store[p] = store
	}
	ncs := &ChangeSet{Dir: cs.Dir, GitDir: cs.GitDir, Base: cs.Base, Target: cs.Target, Warnings: slices.Clone(st.pre),
		Ignored: slices.Clone(cs.Ignored), IgnoredAsOf: cs.IgnoredAsOf, LocalRulesChanged: cs.LocalRulesChanged,
		again: st}
	out, err := finish(ctx, ncs, cs.baseM, bsrc, w.m, w, nil, bud, o)
	if err != nil {
		return nil, err
	}
	if out.Torn || bud.Exhausted() {
		return nil, ErrNoRefresh
	}
	out.listed, out.rawSums = lt, cs.rawSums
	lt.finishListed(out, nil)
	return out, nil
}

// spelledAsListed reports whether each part of p is an entry of its
// directory under that spelling, as listed now: on a volume that folds case
// (or Unicode), a file renamed to another case still opens under its old
// spelling, which the walk would not list. lists holds the listings read.
func (w *walker) spelledAsListed(p string, lists map[string][]string) bool {
	dir := ""
	for _, part := range strings.Split(p, "/") {
		names, ok := lists[dir]
		if !ok {
			var err error
			if names, err = listDir(w.b, w.abs(dir)); err != nil {
				return false
			}
			lists[dir] = names
		}
		if _, found := slices.BinarySearch(names, part); !found {
			return false
		}
		dir = path.Join(dir, part)
	}
	return true
}

// refreshable reports whether the path p may be read anew alone: a plain
// relative path with no part that git reads as its own (.git, .gitignore,
// .gitattributes, .gitmodules: they change what the walk leaves out or what
// the base holds).
func refreshable(p string) bool {
	if p == "" || p != path.Clean(p) || path.IsAbs(p) || p == "." || strings.HasPrefix(p, "../") || p == ".." {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(strings.ToLower(part), ".git") {
			return false
		}
	}
	return true
}

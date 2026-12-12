package changeset

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// A base from the repository (source B, ruling R22.2) is the tree of a
// commit, read with our object reader and turned into a manifest: every
// blob is read, verified against its id, and hashed with SHA-256. Such a
// base is as honest as the repository's object store: the agent can write
// that store and the refs, so a name it resolves, or an object store it
// prepared, decides what the base is. Every command that uses one says so.
//
// A gitlink (a submodule) is a directory of files (R22.3): the files of the
// commit it records, read from an object store that holds that commit: the
// submodule's own .git directory on disk, or the superproject's
// .git/modules/<path>. Nothing in a .git file is parsed to find it; objects
// are verified by id, so a store can only fail to have them. A submodule
// whose commit cannot be read is a directory whose content is unknown: an
// atom that cannot be reviewed.

// maxSubmoduleDepth bounds submodules inside submodules.
const maxSubmoduleDepth = 8

// repoBlobs reads the bytes of a manifest built from a repository.
type repoBlobs struct {
	oid   map[string]string
	store map[string]*gitobj.Store
	// gitlinks are the directories the base records as submodules whose
	// files were read: a .git unit there is the submodule's checkout, which
	// a commit cannot hold, so it is outside the claim (ChangeSet.Unclaimed)
	// rather than an addition.
	gitlinks map[string]bool
	// gitDir is each store's git directory, for git's reads (readAll).
	gitDir map[*gitobj.Store]string
}

// blobProcs is the most git cat-file processes readAll runs at once for
// one store, each for at least blobsPerProc blobs.
const blobProcs, blobsPerProc = 4, 64

// readAll reads the base sides paths (of entries es) for showing (R117
// B) with blobs (Options.BaseBlobs: git's `cat-file --batch`): each
// object store's in one pass, in up to blobProcs calls at once, each
// blob checked against the manifest's hash as read checks it. What blobs
// does not give as the bytes the walk hashed (not answered, missing, of
// another size or content), the object reader reads, as before git did.
func (rb *repoBlobs) readAll(ctx context.Context, paths []string, es []MEntry, blobs BlobReader) ([][]byte, []error) {
	data, errs := make([][]byte, len(paths)), make([]error, len(paths))
	var dirs []string
	byDir := map[string][]int{}
	for i, p := range paths {
		dir := rb.gitDir[rb.store[p]]
		if _, ok := byDir[dir]; !ok {
			dirs = append(dirs, dir)
		}
		byDir[dir] = append(byDir[dir], i)
	}
	// One pool for every store's parts (up to blobProcs a store, each a
	// part of its ids in order: git inflates one blob at a time), and one
	// rule: once a call of git's does not answer whole (gone, stalled), the
	// parts not yet asked are not asked of git. So a load waits on git at
	// most about one gitguard.Stall, whatever the number of stores.
	type part struct {
		dir string
		idx []int
	}
	var parts []part
	var mu sync.Mutex
	var again []int // not read by git
	for _, dir := range dirs {
		idx := byDir[dir]
		if dir == "" || rb.store[paths[idx[0]]] == nil {
			again = append(again, idx...)
			continue
		}
		n := min(blobProcs, (len(idx)+blobsPerProc-1)/blobsPerProc)
		for j := range n {
			parts = append(parts, part{dir, idx[j*len(idx)/n : (j+1)*len(idx)/n]})
		}
	}
	var gaveUp atomic.Bool
	parallel(ctx, len(parts), func(j int) error {
		pt := parts[j]
		if gaveUp.Load() {
			mu.Lock()
			again = append(again, pt.idx...)
			mu.Unlock()
			return nil
		}
		ids, sizes := make([]string, len(pt.idx)), make([]int64, len(pt.idx))
		for k, i := range pt.idx {
			ids[k], sizes[k] = rb.oid[paths[i]], es[i].Size
		}
		got, gerrs, err := blobs(ctx, pt.dir, ids, sizes)
		if err != nil {
			gaveUp.Store(true)
		}
		for k, i := range pt.idx {
			switch {
			case gerrs[k] == nil && SumOf(got[k]) == es[i].Sum:
				data[i] = got[k]
			default:
				// not answered, or not the bytes the walk hashed (git
				// reads a loose copy unverified; the object reader
				// verifies, and may find a good packed one): the object
				// reader's, with its own check
				mu.Lock()
				again = append(again, i)
				mu.Unlock()
			}
		}
		return nil
	})
	parallel(ctx, len(again), func(k int) error {
		i := again[k]
		data[i], errs[i] = rb.read(paths[i], es[i])
		return nil
	})
	return data, errs
}

func (rb *repoBlobs) read(p string, e MEntry) ([]byte, error) {
	s, oid := rb.store[p], rb.oid[p]
	if s == nil {
		return nil, fmt.Errorf("no object for %s", quote(p))
	}
	typ, data, err := readObject(s, oid)
	switch {
	case err != nil:
		return nil, err
	case typ != "blob":
		return nil, fmt.Errorf("object %s is a %s, not a blob", oid, typ)
	case SumOf(data) != e.Sum:
		return nil, fmt.Errorf("object %s changed since it was hashed", oid)
	}
	return data, nil
}

// repoManifestSub builds the manifest of tree root restricted to sub (empty
// for the repository top, or "a/b/" for a subdirectory), returning paths
// relative to sub.
func (r *repo) repoManifestSub(ctx context.Context, store *gitobj.Store, root, sub string) (*Manifest, *repoBlobs, error) {
	m := NewManifest()
	rb := &repoBlobs{oid: map[string]string{}, store: map[string]*gitobj.Store{}, gitlinks: map[string]bool{},
		gitDir: map[*gitobj.Store]string{store: r.gitDir}}
	treeID := root
	if sub != "" {
		if treeID == store.Algo().EmptyTree() {
			return m, rb, nil
		}
		for _, seg := range strings.Split(strings.TrimSuffix(sub, "/"), "/") {
			if seg == "" {
				continue
			}
			typ, data, err := readObject(store, treeID)
			if err != nil {
				return nil, nil, fmt.Errorf("tree %s: %w", treeID, err)
			}
			if typ != "tree" {
				return nil, nil, fmt.Errorf("object %s is a %s, not a tree", treeID, typ)
			}
			entries, err := gitobj.ParseTree(store.Algo(), data, false)
			if err != nil {
				return nil, nil, fmt.Errorf("tree %s: %w", treeID, err)
			}
			if err := store.Budget().Spend(int64(len(entries)) + 1); err != nil {
				return nil, nil, err
			}
			var found *gitobj.TreeEntry
			for i := range entries {
				if entries[i].Name == seg {
					found = &entries[i]
					break
				}
			}
			if found == nil || found.Mode != gitobj.ModeTree {
				return m, rb, nil
			}
			treeID = found.ID
		}
	}
	list, problems, err := listTree(store, treeID, false)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range problems {
		m.Entries[p.dir] = unreadable("the base's tree for this directory cannot be read (" + p.err.Error() + "): what it held is unknown")
	}
	type item struct {
		path string
		e    treeEntry
		s    *gitobj.Store
	}
	var items []item
	var expand func(prefix string, list map[string]treeEntry, s *gitobj.Store, gitDirs []string, depth int)
	expand = func(prefix string, list map[string]treeEntry, s *gitobj.Store, gitDirs []string, depth int) {
		for p, e := range list {
			full := prefix + p
			if e.mode != ModeGitlink {
				items = append(items, item{full, e, s})
				continue
			}
			subFull, subRel := sub+full, p
			if depth == 0 {
				subRel = sub + p
			}
			subT, subStore, subDir, why := r.submodule(subFull, subRel, e.oid, store.Algo(), gitDirs, depth)
			if why != "" {
				m.Entries[full+"/"] = unreadable(why)
				continue
			}
			rb.gitlinks[full] = true
			rb.gitDir[subStore] = subDir
			expand(full+"/", subT.list, subStore, []string{subDir}, depth+1)
			for _, pr := range subT.problems {
				m.Entries[full+"/"+pr.dir] = unreadable("the base's tree for this directory of a submodule cannot be read (" + pr.err.Error() + ")")
			}
		}
	}
	expand("", list, store, []string{r.gr.CommonDir}, 0)

	// Read every blob once per (store, id), in parallel.
	type res struct {
		e   MEntry
		err error
	}
	var mu sync.Mutex
	memo := map[string]res{}
	key := func(it item) string { return fmt.Sprintf("%p %s %o", it.s, it.e.oid, it.e.mode) }
	var uniq []item
	seen := map[string]bool{}
	for _, it := range items {
		if k := key(it); !seen[k] {
			seen[k] = true
			uniq = append(uniq, it)
		}
	}
	err = parallel(ctx, len(uniq), func(i int) error {
		it := uniq[i]
		var out res
		if f, ok := r.memo.Blob(it.e.oid); ok && it.s.Has(it.e.oid) {
			// read and verified in an earlier load: an id names its
			// content; Has keeps a blob gone since as a cold load sees it
			out.e = MEntry{Type: TypeFile, Mode: it.e.mode, Size: f.Size, Sum: f.Sum}
			if it.e.mode == ModeSymlink {
				out.e.Type = TypeSymlink
			}
			mu.Lock()
			memo[key(it)] = out
			mu.Unlock()
			return nil
		}
		typ, data, err := readObject(it.s, it.e.oid)
		switch {
		case err != nil:
			out.err = err
		case typ != "blob":
			out.err = fmt.Errorf("object %s is a %s, not a blob", it.e.oid, typ)
		case it.e.mode == ModeSymlink:
			out.e = MEntry{Type: TypeSymlink, Mode: ModeSymlink, Size: int64(len(data)), Sum: SumOf(data)}
		default:
			out.e = MEntry{Type: TypeFile, Mode: it.e.mode, Size: int64(len(data)), Sum: SumOf(data)}
		}
		if out.err == nil {
			r.memo.PutBlob(it.e.oid, gitobj.BlobFact{Size: out.e.Size, Sum: out.e.Sum})
		}
		mu.Lock()
		memo[key(it)] = out
		mu.Unlock()
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	unknown := unknownDirs(m)
	for _, it := range items {
		if underAny(unknown, it.path) != "" {
			continue
		}
		out := memo[key(it)]
		if out.err != nil {
			m.Entries[it.path] = unreadable("the base's content here cannot be read (" + out.err.Error() + ")")
			continue
		}
		m.Entries[it.path] = out.e
		rb.oid[it.path], rb.store[it.path] = it.e.oid, it.s
	}
	return m, rb, nil
}

// unknownDirs returns the directory entries of m whose content is unknown.
func unknownDirs(m *Manifest) map[string]bool {
	out := map[string]bool{}
	for p, e := range m.Entries {
		if len(p) > 0 && p[len(p)-1] == '/' && !e.Type.known() {
			out[p] = true
		}
	}
	return out
}

type subTree struct {
	list     map[string]treeEntry
	problems []treeProblem
}

// submodule lists the files of commit id recorded at full (rel within the
// repository whose git directories are gitDirs), from the first object
// store that holds the commit and its root tree. It returns why not, in
// words, when none does.
func (r *repo) submodule(full, rel, id string, algo gitobj.Algo, gitDirs []string, depth int) (subTree, *gitobj.Store, string, string) {
	if depth >= maxSubmoduleDepth {
		return subTree{}, nil, "", fmt.Sprintf("the base records a submodule here (commit %s) nested deeper than %d submodules: its files are unknown", id, maxSubmoduleDepth)
	}
	var candidates []string
	if r.top != "" {
		// The submodule's own .git directory, when it is one (a .git file
		// is not followed: it would be parsed).
		d := filepath.Join(r.top, filepath.FromSlash(full), ".git")
		if fi, err := diskguard.Lstat(d); err == nil && fi.IsDir() {
			candidates = append(candidates, d)
		}
	}
	for _, g := range gitDirs {
		d := filepath.Join(g, "modules", filepath.FromSlash(rel))
		if fi, err := diskguard.Lstat(d); err == nil && fi.IsDir() {
			candidates = append(candidates, d)
		}
	}
	for _, gd := range candidates {
		gr := gitobj.OpenRepo(r.b, gd)
		s := gr.Store(algo, gitobj.Limits{})
		r.mu.Lock()
		r.extra = append(r.extra, s)
		r.mu.Unlock()
		p, err := peel(r.b, s, id)
		if err != nil || p.typ != "commit" {
			continue
		}
		list, problems, err := listTree(s, p.c.Tree, false)
		if err != nil {
			continue
		}
		return subTree{list, problems}, s, gr.CommonDir, ""
	}
	return subTree{}, nil, "", fmt.Sprintf("the base records a submodule here (commit %s), and no object store found for it (%s/.git as a directory, or the repository's modules/%s) holds that commit and its tree: its files are unknown",
		id, quote(path.Base(full)), quote(rel))
}

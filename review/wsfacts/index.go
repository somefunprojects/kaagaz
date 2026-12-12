package wsfacts

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// index is the set of paths an index file lists.
type index struct {
	paths map[string]bool // path → skip-worktree
	// sparse holds sparse-directory entries ("dir/"): every path under one
	// is tracked and not checked out.
	sparse map[string]bool
	// ents is what the index holds at each path (a sparse directory under
	// its name with the slash): the staged content, compared with a tree by
	// staged. An intent-to-add entry has none and is not in it. nil when
	// only the paths are known (SetTracked).
	ents map[string]indexEntry
}

// indexEntry is the staged mode and object of one path.
type indexEntry struct {
	mode uint32
	id   string
	// unmerged: the path has entries at stages 1 to 3 (a conflict).
	unmerged bool
}

func (x *index) tracked(path string) bool {
	if _, ok := x.paths[path]; ok {
		return true
	}
	return x.underSparse(path)
}

// skipWorktree reports whether path is tracked but not expected on disk
// (skip-worktree bit, or under a sparse-directory entry).
func (x *index) skipWorktree(path string) bool {
	if x == nil {
		return false
	}
	if skip, ok := x.paths[path]; ok {
		return skip
	}
	return x.underSparse(path)
}

func (x *index) underSparse(path string) bool {
	if len(x.sparse) == 0 {
		return false
	}
	if x.sparse[""] {
		return true
	}
	for i := strings.IndexByte(path, '/'); i >= 0; {
		if x.sparse[path[:i+1]] {
			return true
		}
		j := strings.IndexByte(path[i+1:], '/')
		if j < 0 {
			break
		}
		i += 1 + j
	}
	return false
}

// scope restricts x to entries strictly under sub (ending in "/"), stripping
// the sub prefix so callers see paths relative to sub.
func (x *index) scope(sub string) *index {
	if x == nil || sub == "" {
		return x
	}
	out := &index{
		paths:  map[string]bool{},
		sparse: map[string]bool{},
	}
	if x.ents != nil {
		out.ents = map[string]indexEntry{}
	}
	for p, skip := range x.paths {
		if rel, ok := strings.CutPrefix(p, sub); ok && rel != "" {
			out.paths[rel] = skip
		}
	}
	for d, v := range x.sparse {
		if !v {
			continue
		}
		if strings.HasPrefix(sub, d) {
			out.sparse[""] = true
		} else if rel, ok := strings.CutPrefix(d, sub); ok && rel != "" {
			out.sparse[rel] = true
		}
	}
	for p, e := range x.ents {
		if rel, ok := strings.CutPrefix(p, sub); ok && rel != "" {
			out.ents[rel] = e
		}
	}
	return out
}

func (g *gatherer) readIndex() {
	x, why := g.loadIndex(g.repo.GitDir)
	if x == nil {
		g.f.problem("%s; which files are tracked and what is staged are unknown.", why)
		return
	}
	if g.sub != "" {
		x = x.scope(g.sub)
	}
	g.f.IndexKnown, g.f.index = true, x
}

// loadIndex reads the index of the git directory gitDir (a worktree's
// own). A missing file is an empty index. When it cannot be read, x is nil
// and why a sentence without its full stop, repository text quoted.
func (g *gatherer) loadIndex(gitDir string) (x *index, why string) {
	data, err := gitobj.ReadRegular(g.b, filepath.Join(gitDir, "index"), MaxIndexBytes, false)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return &index{paths: map[string]bool{}, sparse: map[string]bool{}, ents: map[string]indexEntry{}}, ""
		}
		return nil, "The index could not be read (" + q(err.Error()) + ")"
	}
	x, err = parseIndex(data, g.algo)
	if err != nil {
		return nil, "The index was not understood: " + q(err.Error())
	}
	return x, ""
}

// parseIndex parses an index file of version 2, 3 or 4 whose object ids
// are in format a (gitobj.ParseIndex) into what Facts asks of it.
func parseIndex(data []byte, a gitobj.Algo) (*index, error) {
	ents, err := gitobj.ParseIndex(data, a)
	if err != nil {
		return nil, err
	}
	x := &index{paths: make(map[string]bool, len(ents)), sparse: map[string]bool{}, ents: make(map[string]indexEntry, len(ents))}
	for _, e := range ents {
		if e.Mode == 0o040000 {
			x.sparse[e.Name] = true
			x.ents[e.Name] = indexEntry{mode: e.Mode, id: e.ID}
			continue
		}
		x.paths[e.Name] = x.paths[e.Name] || e.SkipWorktree
		switch {
		case e.IntentToAdd:
			// An intent-to-add entry (git add -N) is tracked but stages
			// nothing: git diff --cached reads it as absent, and so does
			// staged, which compares ents alone.
		case e.Stage != 0:
			x.ents[e.Name] = indexEntry{unmerged: true}
		default:
			x.ents[e.Name] = indexEntry{mode: e.Mode, id: e.ID}
		}
	}
	return x, nil
}

// varint is gitobj.IndexVarint.
func varint(b []byte) (val uint64, n int, ok bool) { return gitobj.IndexVarint(b) }

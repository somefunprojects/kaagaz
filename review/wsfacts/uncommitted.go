package wsfacts

import (
	"errors"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// headEntry is what HEAD's tree holds at a path.
type headEntry struct {
	mode uint32 // 0: absent
	id   string
	// underGitlink: a leading directory of the path is a gitlink, so the
	// path belongs to a submodule, not to this repository.
	underGitlink bool
}

// treeKey is the name git sorts a tree entry by.
func treeKey(e *gitobj.TreeEntry) string {
	if e.Mode == gitobj.ModeTree {
		return e.Name + "/"
	}
	return e.Name
}

// lookup finds path in the tree root.
func (g *gatherer) lookup(root, path string) (headEntry, error) {
	tree := root
	for {
		name, rest, more := strings.Cut(path, "/")
		entries, err := g.readTree(tree)
		if err != nil {
			return headEntry{}, err
		}
		// Entries are in git order: by name, a tree's name followed by "/".
		var e *gitobj.TreeEntry
		for _, k := range []string{name, name + "/"} {
			i := sort.Search(len(entries), func(i int) bool { return treeKey(&entries[i]) >= k })
			if i < len(entries) && entries[i].Name == name {
				e = &entries[i]
				break
			}
		}
		if e == nil {
			return headEntry{}, nil
		}
		if !more {
			return headEntry{mode: e.Mode, id: e.ID}, nil
		}
		switch e.Mode {
		case gitobj.ModeTree:
			tree, path = e.ID, rest
		case gitobj.ModeGitlink:
			return headEntry{underGitlink: true}, nil
		default:
			return headEntry{}, nil // a file where the path needs a directory
		}
	}
}

// subTree resolves sub ("a/b/") inside tree root, returning the empty tree if
// sub is absent or not a directory in root.
func (g *gatherer) subTree(root, sub string) (string, error) {
	if sub == "" || root == "" {
		return root, nil
	}
	h, err := g.lookup(root, strings.TrimSuffix(sub, "/"))
	if err != nil {
		return "", err
	}
	if h.mode != gitobj.ModeTree {
		return g.algo.EmptyTree(), nil
	}
	return h.id, nil
}

// uncommitted collects the result of readUncommitted.
type uncommitted struct {
	g        *gatherer
	headTree string
	paths    map[string]bool
	inCS     map[string]bool
	unexam   []string // directories ("a/b/") the change set did not examine
}

// readUncommitted fills Uncommitted: see the package documentation.
func (g *gatherer) readUncommitted(headOK bool) {
	f := g.f
	if !headOK || g.headTree == "" {
		return
	}
	headTree, err := g.subTree(g.headTree, g.sub)
	if err != nil {
		f.problem("HEAD's tree could not be read (%s): uncommitted work is unknown.", q(err.Error()))
		return
	}
	u := &uncommitted{g: g, headTree: headTree, paths: map[string]bool{}, inCS: map[string]bool{}}
	var idx *index
	if f.IndexKnown {
		idx = f.index
	}
	// Step 1: every path of the change set, working side against HEAD.
	for _, fc := range g.cs.Files {
		if g.b.Exhausted() {
			break
		}
		u.file(fc, idx)
	}
	// Step 2: outside the change set the working tree equals the base, so
	// a path differs from HEAD exactly where the base does.
	base := g.cs.Base
	switch {
	case base.Source != changeset.SourceRepository || !g.validID(base.Tree):
		f.problem("The base is not a %s repository tree: uncommitted work outside the reviewed changes is not counted.", g.algo)
	default:
		baseTree, berr := g.subTree(base.Tree, g.sub)
		if berr != nil {
			f.problem("The base's tree and HEAD's tree could not be compared in full (%s): uncommitted work outside the reviewed changes may be missing.", q(berr.Error()))
		} else if baseTree != u.headTree {
			u.diffBase(baseTree, idx)
		}
	}
	// Step 3: what the index holds against HEAD. A path staged differently
	// from HEAD is uncommitted work whatever the working file says; where
	// the working files showed nothing (git rm --cached, a staged change
	// since reverted on disk) only the index holds it, and that is said.
	if idx != nil && idx.ents != nil {
		budget := MaxTreeEntries
		st, err := g.staged(idx, u.headTree, &budget)
		if err != nil {
			f.problem("The index and HEAD's tree could not be compared in full (%s): whether changes are staged that the working files do not show, and how many, is not known.", q(err.Error()))
		}
		only := map[string]string{}
		for p, how := range st {
			if !u.paths[p] {
				only[p] = how
				u.paths[p] = true
			}
		}
		switch first := firstStaged(only); {
		case first == "":
		case err != nil:
			// The comparison stopped early: a count would be of what was
			// reached, not of what is staged.
			f.onlyHere("Paths are staged in the index differently from HEAD where the working files show no uncommitted change (one: %s, %s): the next commit changes them.", q(first), only[first])
		default:
			f.onlyHere("%d paths are staged in the index differently from HEAD where the working files show no uncommitted change (first: %s, %s): the next commit changes them.", len(only), q(first), only[first])
		}
	}
	all := make([]string, 0, len(u.paths))
	for p := range u.paths {
		all = append(all, p)
	}
	slices.Sort(all)
	if len(all) > MaxUncommitted {
		all, f.UncommittedMore = all[:MaxUncommitted], true
	}
	f.Uncommitted, f.UncommittedKnown = all, true
}

// file compares the working side of one file change with HEAD.
func (u *uncommitted) file(fc *changeset.FileChange, idx *index) {
	f := u.g.f
	kinds := map[changeset.Kind]bool{}
	for _, c := range fc.Changes {
		kinds[c.Kind] = true
	}
	p := fc.Path()
	if fc.NewPath != "" {
		u.inCS[fc.NewPath] = true
	}
	if fc.OldPath != "" && fc.Status != changeset.Copied {
		u.inCS[fc.OldPath] = true
	}
	switch {
	case p == changeset.BudgetPath:
		f.problem("The change set ran out of budget: uncommitted work in what it did not compare is not counted.")
		return
	case p == changeset.CutPath:
		f.problem("The list of changes was cut: uncommitted work past the cut is not counted.")
		return
	case kinds[changeset.KindNested] || len(fc.Changes) == 1 && fc.Changes[0].Detail == changeset.StrayGitDetail:
		return // a .git unit: not content of this repository's trees
	case kinds[changeset.KindUnreadable]:
		f.problem("%s could not be read: whether it is committed is unknown.", q(p))
		return
	case slices.Contains(fc.Labels, changeset.NoLongerTracked):
		u.paths[p] = true // not in the index: a commit leaves it out, whatever HEAD holds
		return
	case len(fc.Changes) == 1 && fc.Changes[0].Kind == changeset.KindUnexamined && fc.Changes[0].Detail == changeset.NestedRepoDetail:
		// its own repository, untracked here: none of its files can be
		// committed in this one, so nothing of it is uncommitted work here
		u.unexam = append(u.unexam, strings.TrimSuffix(p, "/")+"/")
		return
	case kinds[changeset.KindUnexamined]:
		d := strings.TrimSuffix(p, "/") + "/"
		u.unexam = append(u.unexam, d)
		f.problem("%s was too large to examine: its files are not counted as uncommitted.", q(d))
		return
	}
	// The working side of the target path. Something git cannot store (a
	// FIFO, an empty directory) is absent to git.
	if fc.NewPath != "" {
		w := fc.New
		if kinds[changeset.KindSpecial] {
			w = changeset.Entry{}
		}
		u.compare(fc.NewPath, w, fc.Content, idx)
	}
	// A deleted or renamed base path is absent on the working side.
	if fc.OldPath != "" && fc.OldPath != fc.NewPath && (fc.Status == changeset.Deleted || fc.Status == changeset.Renamed) {
		u.compare(fc.OldPath, changeset.Entry{}, 0, idx)
	}
}

// compare adds path when its working side w (Mode zero: absent) differs
// from HEAD's tree.
func (u *uncommitted) compare(path string, w changeset.Entry, content changeset.Content, idx *index) {
	g, f := u.g, u.g.f
	h, err := g.lookup(u.headTree, path)
	if err != nil {
		f.problem("HEAD's tree could not be read at %s (%s): whether it is committed is unknown.", q(path), q(err.Error()))
		return
	}
	if h.underGitlink {
		return // a submodule's file: its own repository's business
	}
	switch {
	case w.Mode == changeset.ModeAbsent:
		if h.mode != 0 && h.mode != gitobj.ModeTree && !idx.skipWorktree(path) {
			u.paths[path] = true
		}
		return
	case h.mode == 0 || uint32(w.Mode) != h.mode:
		u.paths[path] = true
		return
	}
	data := w.Data
	if data == nil && (content == changeset.Huge || w.Size > 0) {
		if w.Mode == changeset.ModeSymlink {
			f.problem("The target of symlink %s was not held: whether it is committed is unknown.", q(path))
			return
		}
		data, err = gitobj.ReadRegular(g.b, filepath.Join(g.cs.Dir, filepath.FromSlash(path)), MaxFileBytes, false)
		if err != nil {
			f.problem("%s could not be read to compare with HEAD (%s): whether it is committed is unknown.", q(path), q(err.Error()))
			return
		}
	}
	id, err := gitobj.HashObject(g.algo, "blob", data)
	if err != nil && !errors.Is(err, gitobj.ErrCollision) {
		f.problem("%s could not be hashed (%s).", q(path), q(err.Error()))
		return
	}
	if id != h.id {
		u.paths[path] = true
	}
}

// diffBase adds every path outside the change set where the base's tree
// and HEAD's tree differ.
func (u *uncommitted) diffBase(baseTree string, idx *index) {
	g, f := u.g, u.g.f
	budget := MaxTreeEntries
	var stopped error
	var diff func(a, b, prefix string) error
	diff = func(a, b, prefix string) error {
		if a == b {
			return nil
		}
		var ea, eb []gitobj.TreeEntry
		var err error
		if a != "" {
			if ea, err = g.readTree(a); err != nil {
				return err
			}
		}
		if b != "" {
			if eb, err = g.readTree(b); err != nil {
				return err
			}
		}
		if budget -= len(ea) + len(eb); budget < 0 {
			return errors.New("more than the bound of entries differ")
		}
		type pair struct{ a, b *gitobj.TreeEntry }
		pairs := map[string]*pair{}
		var keys []string
		for i := range ea {
			k := treeKey(&ea[i])
			pairs[k] = &pair{a: &ea[i]}
			keys = append(keys, k)
		}
		for i := range eb {
			k := treeKey(&eb[i])
			if pr, ok := pairs[k]; ok {
				pr.b = &eb[i]
			} else {
				pairs[k] = &pair{b: &eb[i]}
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			pr := pairs[k]
			if pr.a != nil && pr.b != nil && pr.a.Mode == pr.b.Mode && pr.a.ID == pr.b.ID {
				continue
			}
			if strings.HasSuffix(k, "/") {
				var ia, ib string
				if pr.a != nil {
					ia = pr.a.ID
				}
				if pr.b != nil {
					ib = pr.b.ID
				}
				if err := diff(ia, ib, prefix+k); err != nil {
					return err
				}
				continue
			}
			u.baseDiffers(prefix+k, pr.a, pr.b, idx)
		}
		return nil
	}
	if err := diff(baseTree, u.headTree, ""); err != nil {
		stopped = err
	}
	if stopped != nil {
		f.problem("The base's tree and HEAD's tree could not be compared in full (%s): uncommitted work outside the reviewed changes may be missing.", q(stopped.Error()))
	}
}

// baseDiffers handles a path where the base (a) and HEAD (b) differ. The
// working tree holds the base's version unless the change set says
// otherwise.
func (u *uncommitted) baseDiffers(path string, a, b *gitobj.TreeEntry, idx *index) {
	if u.inCS[path] {
		return
	}
	for _, d := range u.unexam {
		if strings.HasPrefix(path, d) {
			return
		}
	}
	if idx.skipWorktree(path) {
		return
	}
	if (a != nil && a.Mode == gitobj.ModeGitlink) || (b != nil && b.Mode == gitobj.ModeGitlink) {
		// A submodule: its working side is the commit its own HEAD names.
		if id, ok := u.submoduleHead(path); ok {
			if b == nil || b.Mode != gitobj.ModeGitlink || b.ID != id {
				u.paths[path] = true
			}
			return
		}
		if a != nil && a.Mode == gitobj.ModeGitlink && b == nil {
			return // a submodule that is not checked out, gone from HEAD
		}
	}
	u.paths[path] = true
}

// submoduleHead reads the commit the submodule checked out at path names.
func (u *uncommitted) submoduleHead(path string) (string, bool) {
	g := u.g
	gd, ok := gitobj.GitDirAt(g.b, filepath.Join(g.cs.Dir, filepath.FromSlash(path)))
	if !ok {
		return "", false
	}
	id, _, err := gitobj.OpenRepo(g.b, gd).Ref("HEAD")
	if err != nil || !g.validID(id) {
		return "", false
	}
	return id, true
}

package wsfacts

import (
	"errors"
	"strings"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Ways a path's index entry differs from a tree, as Problems word them.
const (
	stagedRemoved = "removed from the index"
	stagedAdded   = "added to the index"
	stagedChanged = "staged with other content"
)

var errStagedBound = errors.New("more than the bound of tree entries to compare")

// fileMode folds the modes git has written for a regular file over the
// years (100664 and the like) to the two it tells apart.
func fileMode(m uint32) uint32 {
	if m&0o170000 != 0o100000 {
		return m
	}
	if m&0o100 != 0 {
		return gitobj.ModeExec
	}
	return gitobj.ModeFile
}

// staged returns every path at which index x differs from the tree: in
// the tree and not in the index (git rm --cached), in the index and not in
// the tree, or in both with another mode or object, or unmerged. It is
// "git diff --cached --name-only" read from the two sides. A sparse
// directory entry is compared by its tree. Every tree entry read and every
// index entry looked up is taken from budget; past it the paths found so
// far are returned with errStagedBound. With another error the result is
// likewise partial.
func (g *gatherer) staged(x *index, tree string, budget *int) (map[string]string, error) {
	out := map[string]string{}
	matched := 0
	var walk func(id, prefix string) error
	walk = func(id, prefix string) error {
		ents, err := g.readTree(id)
		if err != nil {
			return err
		}
		if *budget -= len(ents) + 1; *budget < 0 {
			return errStagedBound
		}
		for i := range ents {
			e := &ents[i]
			p := prefix + e.Name
			if e.Mode == gitobj.ModeTree {
				s, sparse := x.ents[p+"/"]
				switch {
				case !sparse:
					if err := walk(e.ID, p+"/"); err != nil {
						return err
					}
				case s.id != e.ID:
					matched++
					out[p+"/"] = stagedChanged
				default:
					matched++
				}
				continue
			}
			s, ok := x.ents[p]
			switch {
			case !ok:
				out[p] = stagedRemoved
			case s.unmerged || fileMode(s.mode) != fileMode(e.Mode) || s.id != e.ID:
				matched++
				out[p] = stagedChanged
			default:
				matched++
			}
		}
		return nil
	}
	if err := walk(tree, ""); err != nil {
		return out, err
	}
	if matched == len(x.ents) {
		return out, nil
	}
	// Some index entry has no counterpart in the tree: find which.
	for p := range x.ents {
		if *budget--; *budget < 0 {
			return out, errStagedBound
		}
		h, err := g.lookup(tree, strings.TrimSuffix(p, "/"))
		if err != nil {
			return out, err
		}
		if h.mode == 0 || (h.mode == gitobj.ModeTree) != strings.HasSuffix(p, "/") {
			out[p] = stagedAdded
		}
	}
	return out, nil
}

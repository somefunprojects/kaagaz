package changeset

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// Where the reviewer's state lives (ruling R23). Every place a reviewer's
// tool keeps state or writes output that a later run trusts (the session
// snapshot, review marks, the editor's state directory) goes through
// StateOutside, the one function that decides whether a path is inside, or
// reachable from, the tree under review. It compares directories as the file
// system does, not as strings:
//
//   - each path is resolved as the system resolves it (RealPath): made
//     absolute without cleaning, every symlink followed, every ".." taken
//     from the directory actually reached, so "link/../x" names what the
//     system opens, not what the spelling suggests;
//   - the two are then compared by identity (os.SameFile) at every level, so
//     another spelling of the same directory (another case on a
//     case-insensitive volume, a firmlink, a bind mount) is the same
//     directory.
//
// It guards against the reviewer naming a place the agent writes by
// accident; it cannot make a place the agent can write by other means safe.

// RealPath returns the path p names on disk now: made absolute against the
// working directory (without cleaning first), then resolved one name at a
// time, following every symlink and taking every ".." from the directory
// reached. Names that do not exist yet are kept as spelled; there can be no
// symlink in them.
func RealPath(p string) (string, error) {
	if p == "" {
		return "", errors.New("empty path")
	}
	if !filepath.IsAbs(p) {
		wd, err := diskguard.Getwd()
		if err != nil {
			return "", err
		}
		p = wd + string(filepath.Separator) + p
	}
	vol := filepath.VolumeName(p)
	top := vol + string(filepath.Separator)
	cur := top
	names := strings.Split(filepath.ToSlash(p[len(vol):]), "/")
	missing := false
	links := 0
	for i := 0; i < len(names); i++ {
		n := names[i]
		switch n {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, n)
		if missing {
			cur = next
			continue
		}
		fi, err := diskguard.Lstat(next)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			missing = true
			cur = next
		case err != nil:
			return "", err
		case fi.Mode()&fs.ModeSymlink != 0:
			if links++; links > 255 {
				return "", fmt.Errorf("%s: too many symlinks", quote(p))
			}
			t, err := diskguard.Readlink(next)
			if err != nil {
				return "", err
			}
			if filepath.IsAbs(t) {
				cur = top
				t = t[len(filepath.VolumeName(t)):]
			}
			names = append(strings.Split(filepath.ToSlash(t), "/"), names[i+1:]...)
			i = -1
		default:
			cur = next
		}
	}
	return cur, nil
}

// StateOutside checks that dir, a place where the reviewer keeps state, is
// neither the tree at root, nor inside it, nor holding it (then the tree's
// writer writes the state), and returns dir as RealPath resolves it: the
// path every later read and write of that state must use. root and dir may
// be spelled any way, and dir need not exist yet (where it would be made
// decides). Its refusal Is ErrStateInTree; any other error is the disk's.
// It costs a few calls per directory level of each, never a listing.
func StateOutside(root, dir string) (string, error) {
	r, err := RealPath(root)
	if err != nil {
		return "", err
	}
	d, err := RealPath(dir)
	if err != nil {
		return "", err
	}
	if overlaps(r, d) {
		return "", stateInTree(fmt.Sprintf("the state directory %s is inside the tree %s (or holds it), which the reviewed agent writes: it could rewrite the snapshot and the marks. Keep it outside the tree", quote(d), quote(r)))
	}
	return d, nil
}

// ErrStateInTree is what StateOutside's refusal Is: the state directory is
// the tree, inside it, or holds it.
var ErrStateInTree = errors.New("the state directory is inside the tree under review")

type stateInTree string

func (e stateInTree) Error() string { return string(e) }
func (stateInTree) Unwrap() error   { return ErrStateInTree }

// overlaps reports whether the real paths a and b are the same directory or
// one is inside the other: by name, then by identity at every level of the
// deepest existing directory of each.
func overlaps(a, b string) bool {
	if within(a, b) || within(b, a) {
		return true
	}
	// A directory that does not exist yet holds nothing; it may still be
	// made inside the other.
	if bi, err := diskguard.Stat(b); err == nil && holds(a, bi) {
		return true
	}
	if ai, err := diskguard.Stat(a); err == nil && holds(b, ai) {
		return true
	}
	return false
}

// within reports whether p is root or below it, by name.
func within(p, root string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// holds reports whether the directory d is p or a directory above p, by
// identity. When p does not exist yet, its deepest existing ancestor is
// where it would be made.
func holds(p string, d fs.FileInfo) bool {
	for q := p; ; q = filepath.Dir(q) {
		if fi, err := diskguard.Stat(q); err == nil && os.SameFile(fi, d) {
			return true
		}
		if filepath.Dir(q) == q {
			return false
		}
	}
}

package changeset

import (
	"io/fs"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// IgnoreRules is the change set's gitignore matcher, exported for the
// search workspace walk (index/workspace), which decides by it what not to
// search. The rules come from the .gitignore files the caller read from
// the tree and, for a repository, from git's own sources outside it
// (info/exclude, core.excludesFile, core.ignorecase), read once when the
// rules are made: a source changed later is seen by the next NewIgnoreRules.
// It is not safe for concurrent use.
type IgnoreRules struct {
	m      *ignoreMatcher
	src    ignoreSources
	fsFold bool
}

// NewIgnoreRules returns rules with no .gitignore files yet. For a
// repository (repo.GitDir set) it reads git's sources outside the tree
// now, under b, without running anything; the zero IgnoreRepo reads
// nothing. Work is charged to b.
func NewIgnoreRules(b *gitobj.Budget, repo IgnoreRepo) *IgnoreRules {
	src := loadIgnoreSources(b, repo, getenv)
	return &IgnoreRules{m: newIgnoreMatcher(b, nil, src, repo.Prefix), src: src, fsFold: src.fsFold}
}

// IsIgnoreFile reports whether a directory entry named name is read by git
// as that directory's .gitignore: the exact name, or on a file system that
// ignores case, any spelling of it.
func (r *IgnoreRules) IsIgnoreFile(name string) bool {
	return name == ".gitignore" || r.fsFold && strings.EqualFold(name, ".gitignore")
}

// Notes lists the sources that could not be read, one line each, once.
func (r *IgnoreRules) Notes() []string { return slices.Clone(r.m.notes) }

// Warnings are the notes worded for a person ("ignore rules: ..."), one
// line each, as the review's ChangeSet.Warnings carries them.
func (r *IgnoreRules) Warnings() []string { return r.src.warnings() }

// Add records the .gitignore content of directory dir ("" or "." for the
// top). A walk adds a directory's file before asking about its entries.
func (r *IgnoreRules) Add(dir string, data []byte) {
	if dir == "." {
		dir = ""
	}
	r.m.add(dir, data)
	// Directory verdicts below dir may change; they are recomputed.
	r.m.forget(dir)
}

// Dir reports whether directory d (slash path from the top) is ignored, by
// itself or by a parent.
func (r *IgnoreRules) Dir(d string) bool { return r.m.dir(d).ignored }

// File reports whether the non-directory p is ignored.
func (r *IgnoreRules) File(p string) bool { return r.m.file(p).ignored }

// SysStat returns the device, inode number and change time of fi where the
// platform provides them (zero otherwise).
func SysStat(fi fs.FileInfo) (dev, ino uint64, ctime int64) { return sysStat(fi) }

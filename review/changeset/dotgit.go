package changeset

import (
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// StrayGitDetail is the label of a .git below the top git does not take
// for a repository: git never enters a folder so named, so what it holds
// is in no list (R117 B hiding #5, front's ruling). It is one unexamined
// row (D/.git/, or D/.git for a file) that can never be ticked.
const StrayGitDetail = ".git, not a repository: not shown"

// maxHollowDirs bounds the folders looked through below git's hollow ones
// (empty, or only ignored files or a .git folder) for a .git.
const maxHollowDirs = 4096

// strayGits finds the .git entries git's list leaves out that are not a
// repository's (R117 B hiding #5, front's ruling): each one unexamined
// entry. In a tracked folder (the base or the index holds a path below)
// every .git is one .git metadata entry (TypeRepoMeta: shown, never read,
// under Internals, so it never blocks Done). Elsewhere, in a folder git listed a path below, or a
// hollow one (empty, only ignored files, or only a .git), a .git is not a
// repository to git, whatever it holds. Below a hollow folder git decides
// (repos, over them all): a repository of its own, or a folder its ignore
// rules leave out, is no row, as any ignored path. skip are the repositories git named.
// Past maxHollowDirs below hollow ones, cut says what was not looked
// through.
func (w *walker) strayGits(base *Manifest, wl *WorkList, skip func(string) bool, repos func([]string) (map[string]bool, error)) (cut string, err error) {
	entered, tracked := map[string]bool{}, map[string]bool{}
	add := func(to map[string]bool, p string) {
		for d := path.Dir(strings.TrimSuffix(p, "/")); d != "." && d != "/" && !to[d]; d = path.Dir(d) {
			to[d] = true
		}
	}
	for p := range base.Entries {
		add(tracked, p)
	}
	for _, r := range wl.Rows {
		if r.Status == WorkChanged {
			add(tracked, r.Path)
		}
		add(entered, r.Path)
		for _, f := range r.Files {
			add(entered, f)
		}
	}
	for _, h := range wl.Hollow {
		add(entered, h+".") // h itself, and the folders above it
	}
	var below []string
	queue := slices.Clone(wl.Hollow)
	for n := 0; len(queue) > 0; n++ {
		if n == maxHollowDirs {
			cut = fmt.Sprintf("folders past %d empty ones not looked through for a .git", maxHollowDirs)
			break
		}
		h := strings.TrimSuffix(queue[0], "/")
		queue = queue[1:]
		for _, name := range w.subdirs(h) {
			queue, below = append(queue, h+"/"+name), append(below, h+"/"+name)
		}
	}
	at := map[string]string{} // folder -> its .git entry's path, for those that hold one
	for _, d := range append(slices.Collect(maps.Keys(entered)), append(slices.Collect(maps.Keys(tracked)), below...)...) {
		if fi, err := diskguard.Lstat(w.abs(d + "/.git")); err == nil && !skip(d) {
			at[d] = d + "/.git"
			if fi.IsDir() {
				at[d] += "/"
			}
		}
	}
	var ask []string
	for d := range at {
		if !tracked[d] && !entered[d] {
			ask = append(ask, d)
		}
	}
	slices.Sort(ask)
	isRepo := map[string]bool{}
	if len(ask) > 0 {
		if isRepo, err = repos(ask); err != nil {
			return "", err
		}
	}
	for d, p := range at {
		switch {
		case tracked[d]: // the .git metadata row: shown, never read, under Internals
			w.m.Entries[d+"/.git"] = w.metaEntry(d + "/.git")
		case !isRepo[d]:
			w.m.Entries[p] = describe(TypeUnexamined, StrayGitDetail)
		}
	}
	return cut, nil
}

// subdirs are the folders in dir but .git, by the types its listing
// gives (no lstat each): none when it cannot be read.
func (w *walker) subdirs(dir string) []string {
	ents, err := gitobj.GuardValue(w.b, func() ([]os.DirEntry, error) { return diskguard.ReadDir(w.abs(dir)) })
	if err != nil || w.b.Spend(int64(len(ents))+1) != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() && e.Name() != ".git" {
			out = append(out, e.Name())
		}
	}
	return out
}

package reviewcomp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// diskGit is git's list for this package's tests, reused (R117 B 3c land
// red 1: once every load asked git, starting git for each of thousands of
// loads took ui/reviewcomp past the check's ten minutes).
//
// The tests' trees are made by gitCommitBase, in pure Go: a commit of the
// folder's files and an index that holds no file times, so git reads
// every file to compare it. git's list of such a tree depends only on its
// shape: each path's kind, mode and state (in the base and the same,
// changed or gone; or new), each folder, the full text of each file whose
// name starts ".git" (ignore rules, attributes); and on the base's blob
// ids, which a reused list's rows take from what gitCommitBase committed.
// A load of a tree of a shape listed before gets that list again (and a
// flat tree's, made of rows git gave path by path: composed); any other
// load asks git, and so does any tree gitCommitBase did not make,
// one whose .git changed since, and one holding what the shape does not
// name (a nested .git, a special file, an unreadable path). Every
// checkEvery'th reuse also asks git and panics if git's list is not the
// one reused: a shape that misses something git sees is found, not hidden.
// Hash, Converts, Submodules and Repos always ask git: they read files.
var diskGit changeset.GitList = diskLists{}

// checkEvery is how often a reuse is checked against git's own list.
const checkEvery = 50

type diskLists struct{}

type committedTree struct {
	commit string
	files  map[string]committedFile
	meta   string // .git's index, config, HEAD and branch as gitCommitBase wrote them
	conf   string // of those, what is not the tree's own (keyMeta)
}

type committedFile struct {
	mode string // git's: 100644, 100755 or 120000
	data []byte // a symlink's: its target
	id   string
}

type listKey struct {
	conf, shape string
	ignored     bool
}

var lists = struct {
	sync.Mutex
	trees map[string]*committedTree // by folder, symlinks resolved
	held  map[listKey]*changeset.WorkList
	reuse int
}{trees: map[string]*committedTree{}, held: map[listKey]*changeset.WorkList{}}

// recordCommitted notes what gitCommitBase committed in dir.
func recordCommitted(t *testing.T, dir, commit string, files map[string]committedFile) {
	t.Helper()
	for p, f := range files {
		id, err := gitobj.HashObject(gitobj.SHA1, "blob", f.data)
		if err != nil {
			t.Fatal(err)
		}
		f.id = id
		files[p] = f
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	lists.Lock()
	lists.trees[real] = &committedTree{commit: commit, files: files, meta: gitMeta(real), conf: keyMeta(real)}
	lists.Unlock()
}

// gitMeta is what of dir's .git a list depends on beyond the tree.
func gitMeta(dir string) string {
	h := sha256.New()
	for _, p := range []string{"index", "config", "HEAD", "refs/heads/main", "info/exclude", "packed-refs", "MERGE_HEAD", "info/attributes"} {
		b, err := os.ReadFile(filepath.Join(dir, ".git", filepath.FromSlash(p)))
		fmt.Fprintf(h, "%s %v %d\n", p, err == nil, len(b))
		h.Write(b)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// keyMeta is what of dir's .git a list depends on that the tree's shape
// does not say: its settings and rules (the index and the branch are the
// tree's commit, which the shape and the base's ids say).
func keyMeta(dir string) string {
	h := sha256.New()
	for _, p := range []string{"config", "HEAD", "info/exclude", "info/attributes", "packed-refs", "MERGE_HEAD"} {
		b, err := os.ReadFile(filepath.Join(dir, ".git", filepath.FromSlash(p)))
		fmt.Fprintf(h, "%s %v %d\n", p, err == nil, len(b))
		h.Write(b)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// hermetic: git reads no settings of this machine's (TestMain's
// GIT_CONFIG_GLOBAL and GIT_CONFIG_NOSYSTEM); a test that points git at
// settings of its own is listed by git, never from a list held.
func hermetic() bool {
	_, sys := os.LookupEnv("GIT_CONFIG_SYSTEM")
	return os.Getenv("GIT_CONFIG_GLOBAL") == os.DevNull && os.Getenv("GIT_CONFIG_NOSYSTEM") == "1" && !sys &&
		os.Getenv("GIT_CONFIG_COUNT") == "" && os.Getenv("GIT_CONFIG_PARAMETERS") == ""
}

// gitName: a name git reads as its own (.gitignore, .gitattributes, ...),
// in any case (a case-insensitive disk opens .GITIGNORE for .gitignore).
func gitName(p string) bool {
	b := path.Base(p)
	return len(b) >= 4 && strings.EqualFold(b[:4], ".git")
}

// treeShape is the key of dir's tree against ct, and false when the tree
// holds what a shape does not name.
func treeShape(dir string, ct *committedTree) (string, bool) {
	var b strings.Builder
	seen := map[string]bool{}
	ok := true
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			ok = false
			return filepath.SkipAll
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if strings.EqualFold(d.Name(), ".gitattributes") {
			ok = false // attributes change what git calls changed: git says
			return filepath.SkipAll
		}
		if d.Name() == ".git" {
			if rel != ".git" {
				ok = false // a nested repository or a .git file
				return filepath.SkipAll
			}
			return filepath.SkipDir
		}
		fi, err := os.Lstat(p)
		if err != nil {
			ok = false
			return filepath.SkipAll
		}
		if fi.Mode().Perm()&0o444 != 0o444 || (fi.IsDir() && fi.Mode().Perm()&0o111 != 0o111) {
			ok = false // unreadable to someone: git's words depend on who
			return filepath.SkipAll
		}
		if fi.IsDir() {
			fmt.Fprintf(&b, "d %q\n", rel)
			return nil
		}
		var mode string
		var data []byte
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				ok = false
				return filepath.SkipAll
			}
			mode, data = "120000", []byte(target)
		case fi.Mode().IsRegular():
			if data, err = os.ReadFile(p); err != nil {
				ok = false
				return filepath.SkipAll
			}
			mode = "100644"
			if fi.Mode()&0o100 != 0 { // git looks at the owner's bit
				mode = "100755"
			}
		default:
			ok = false // a FIFO, socket or device
			return filepath.SkipAll
		}
		seen[rel] = true
		state := "new"
		if f, in := ct.files[rel]; in {
			state = "changed"
			if f.mode == mode && bytes.Equal(f.data, data) {
				state = "same"
			} else if f.mode != mode {
				state = "changed from " + f.mode
			}
		}
		fmt.Fprintf(&b, "f %q %s %s", rel, mode, state)
		if gitName(rel) {
			fmt.Fprintf(&b, " %q", data)
		}
		b.WriteByte('\n')
		return nil
	})
	if err != nil || !ok {
		return "", false
	}
	fold := map[string]bool{} // new paths, case folded
	for p := range seen {
		if _, in := ct.files[p]; !in {
			fold[strings.ToLower(p)] = true
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ct.files)) {
		if !seen[p] {
			if fold[strings.ToLower(p)] {
				return "", false // gone and new but for case: git may call it one file
			}
			fmt.Fprintf(&b, "gone %q %s", p, ct.files[p].mode)
			if gitName(p) {
				fmt.Fprintf(&b, " %q", ct.files[p].data)
			}
			b.WriteByte('\n')
		}
	}
	return b.String(), true
}

func (diskLists) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return gitsource.Git.List(ctx, dir, base, ignored)
	}
	lists.Lock()
	ct := lists.trees[real]
	lists.Unlock()
	if ct == nil || ct.commit != base || gitMeta(real) != ct.meta || !hermetic() {
		return gitsource.Git.List(ctx, dir, base, ignored)
	}
	s, ok := treeShape(real, ct)
	if !ok {
		return gitsource.Git.List(ctx, dir, base, ignored)
	}
	k := listKey{ct.conf, s, ignored}
	lists.Lock()
	got, ok := lists.held[k]
	if !ok {
		got, ok = composed(ct.conf, s, ignored)
	}
	check := false
	if ok {
		lists.reuse++
		check = lists.reuse%checkEvery == 0
	}
	lists.Unlock()
	if ok {
		got = copyWorkList(got)
		for i := range got.Rows {
			r := &got.Rows[i]
			if r.BaseID == "" {
				continue
			}
			f, in := ct.files[r.Path]
			if !in {
				ok = false // a row the shape does not place: git says
				break
			}
			r.BaseID = f.id
		}
	}
	if ok && !check {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return got, nil
	}
	wl, err := gitsource.Git.List(ctx, dir, base, ignored)
	if err != nil {
		return nil, err
	}
	lists.Lock()
	if _, held := lists.held[k]; !held {
		lists.held[k] = copyWorkList(wl)
	}
	learn(ct.conf, s, ignored, wl)
	lists.Unlock()
	if ok && !reflect.DeepEqual(got, wl) {
		panic(fmt.Sprintf("diskGit: a reused list is not git's, for the shape\n%s\nreused %+v\ngit    %+v", s, *got, *wl))
	}
	return wl, nil
}

// A flat tree (files only, at the top, none named .git*; each the same as
// the base's, changed, gone or new) is listed path by path: git's row of
// each path, if any, depends only on that path's name, mode and state, and
// the rest of the list on none of them. So a flat tree of a shape not
// listed before is listed from rows git gave in other lists of flat
// trees, with the rest of one of those lists, when every path's row is
// known. (Rows in git's order, by path; a list that is not in that order
// is not learned from.)

type rowKey struct {
	conf, path, mode, state string
	ignored                 bool
}

type restKey struct {
	conf    string
	ignored bool
}

var flat = struct {
	rows map[rowKey]*changeset.WorkRow   // nil: git lists no row
	rest map[restKey]*changeset.WorkList // the rest of a flat tree's list, no rows
}{rows: map[rowKey]*changeset.WorkRow{}, rest: map[restKey]*changeset.WorkList{}}

// flatPaths is the paths of shape s with their mode and state, and false
// when s is not a flat tree's.
func flatPaths(s string) ([]rowKey, bool) {
	var out []rowKey
	for _, line := range strings.Split(strings.TrimSuffix(s, "\n"), "\n") {
		if line == "" {
			continue
		}
		var kind, q, mode, state string
		switch n, _ := fmt.Sscanf(line, "%s %q %s %s", &kind, &q, &mode, &state); {
		case kind == "f" && n == 4 && (state == "same" || state == "changed" || state == "new") && !strings.Contains(line, " from "):
		case kind == "gone" && n == 3:
			state = "gone"
		default:
			return nil, false
		}
		if strings.Contains(q, "/") || gitName(q) {
			return nil, false
		}
		out = append(out, rowKey{path: q, mode: mode, state: state})
	}
	return out, true
}

// learn takes in git's list wl of a tree of shape s, under lists' lock.
func learn(conf, s string, ignored bool, wl *changeset.WorkList) {
	paths, ok := flatPaths(s)
	if !ok || !slices.IsSortedFunc(wl.Rows, func(a, b changeset.WorkRow) int { return strings.Compare(a.Path, b.Path) }) {
		return
	}
	at := map[string]*changeset.WorkRow{}
	for i := range wl.Rows {
		r := wl.Rows[i]
		if _, dup := at[r.Path]; dup {
			return
		}
		at[r.Path] = &r
	}
	for _, p := range paths {
		delete(at, p.path)
	}
	if len(at) > 0 {
		return // a row of a path the shape does not name
	}
	for i := range wl.Rows {
		at[wl.Rows[i].Path] = &wl.Rows[i]
	}
	for _, p := range paths {
		p.conf, p.ignored = conf, ignored
		if r := at[p.path]; r != nil {
			c := copyWorkList(&changeset.WorkList{Rows: []changeset.WorkRow{*r}}).Rows[0]
			flat.rows[p] = &c
		} else {
			flat.rows[p] = nil
		}
	}
	if flat.rest[restKey{conf, ignored}] == nil {
		rest := copyWorkList(wl)
		rest.Rows = nil
		flat.rest[restKey{conf, ignored}] = rest
	}
}

// composed is the list of a flat tree of shape s from rows git gave, under
// lists' lock; false when some path's row is not known.
func composed(conf, s string, ignored bool) (*changeset.WorkList, bool) {
	paths, ok := flatPaths(s)
	rest := flat.rest[restKey{conf, ignored}]
	if !ok || rest == nil {
		return nil, false
	}
	out := copyWorkList(rest)
	for _, p := range paths {
		p.conf, p.ignored = conf, ignored
		r, known := flat.rows[p]
		if !known {
			return nil, false
		}
		if r != nil {
			out.Rows = append(out.Rows, *r)
		}
	}
	slices.SortFunc(out.Rows, func(a, b changeset.WorkRow) int { return strings.Compare(a.Path, b.Path) })
	return out, true
}

func (diskLists) Hash(ctx context.Context, dir string, paths []string) ([]string, error) {
	return gitsource.Git.Hash(ctx, dir, paths)
}

func (diskLists) Converts(ctx context.Context, dir string, paths []string) ([]bool, error) {
	return gitsource.Git.Converts(ctx, dir, paths)
}

func (diskLists) Submodules(ctx context.Context, dir string, paths []string) (map[string]string, error) {
	return gitsource.Git.Submodules(ctx, dir, paths)
}

func (diskLists) Repos(ctx context.Context, dir string, paths []string) (map[string]bool, error) {
	return gitsource.Git.Repos(ctx, dir, paths)
}

// copyWorkList is a deep copy: a load may change the list it is given.
func copyWorkList(wl *changeset.WorkList) *changeset.WorkList {
	out := *wl
	out.Rows = slices.Clone(wl.Rows)
	for i := range out.Rows {
		out.Rows[i].Files = slices.Clone(wl.Rows[i].Files)
	}
	out.Ignored = slices.Clone(wl.Ignored)
	out.IgnoredGroups = maps.Clone(wl.IgnoredGroups)
	out.Notes = slices.Clone(wl.Notes)
	out.Unconfirmed = slices.Clone(wl.Unconfirmed)
	out.CaseOnly = slices.Clone(wl.CaseOnly)
	out.Hollow = slices.Clone(wl.Hollow)
	return &out
}

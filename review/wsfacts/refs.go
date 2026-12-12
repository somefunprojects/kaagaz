package wsfacts

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Bounds of the left-work checks. They are variables for tests.
var (
	// MaxRefs bounds the refs read (names and tips, directories of loose
	// refs included).
	MaxRefs = 100000
	// MaxWorktrees bounds the other worktrees whose HEAD, refs, reflog and
	// index are read.
	MaxWorktrees = 64
	// MaxReflogEntries bounds the newest entries looked at in each
	// worktree's HEAD reflog.
	MaxReflogEntries = 1000
)

// readLeftWork reports work that only this clone holds and that the
// working tree, HEAD's branch and its upstream do not show (ruling R36:
// one rule by class, no list of cases):
//
//   - a commit this clone names and neither HEAD nor any remote-tracking
//     ref reaches (localOnly). What names a commit: every ref that is not
//     remote-tracking (branches, tags, refs/stash, notes, per-worktree
//     refs), every other worktree's HEAD, and the HEAD reflog of every
//     worktree. HEAD's own commits are the Ahead and NoUpstream facts;
//   - a worktree's index differing from that worktree's HEAD, removals
//     included (this one in readUncommitted, the others in otherIndexes).
//
// What cannot be read, or lies past a bound, is said to be not known,
// never left out and never counted.
//
// With prev (a save's gather, GatherAfterSave), localOnly's problems are
// taken from prev when what it would read is what prev's walk read (the
// same key); else it returns false and adds nothing more.
func (g *gatherer) readLeftWork(prev *leftWork) bool {
	f := g.f
	wts, more, err := g.otherWorktrees()
	if err != nil {
		f.problem("The repository's other worktrees could not be listed (%s): whether they hold commits no remote has, or staged work, is not known.", q(err.Error()))
	} else if more {
		f.problem("The repository has more than %d worktrees: whether those beyond the %d read hold commits no remote has, or staged work, is not known.", MaxWorktrees, MaxWorktrees)
	}
	refs, err := g.readRefs(wts)
	if err != nil {
		f.problem("The refs could not be read in full (%s): whether local branches, tags, the stash, other worktrees or a reflog hold commits no remote has is not known.", q(err.Error()))
		g.otherIndexes(wts)
	} else {
		logs := g.readReflogs(wts)
		key := g.leftKey(wts, more, refs, logs)
		if prev != nil && (prev.key != key || key == "") {
			return false
		}
		p0, o0, x0 := len(f.Problems), len(f.OnlyHere), f.extra
		if prev != nil {
			for i, p := range prev.problems {
				if prev.only[i] {
					f.onlyHere("%s", p)
				} else {
					f.problem("%s", p)
				}
			}
		} else {
			g.localOnly(refs, logs)
			g.otherIndexes(wts)
		}
		lw := &leftWork{key: key, problems: slices.Clone(f.Problems[p0:]), dropped: f.extra != x0 || (prev != nil && prev.dropped)}
		only := f.OnlyHere[o0:] // in the order onlyHere added them to Problems too
		for _, p := range lw.problems {
			is := len(only) > 0 && only[0] == p
			if is {
				only = only[1:]
			}
			lw.only = append(lw.only, is)
		}
		f.left = lw
	}
	return true
}

// indexSum is the checksum that ends the index in gitDir, nil when there
// is none; ok is false when it cannot be read or is all zeros.
func (g *gatherer) indexSum(gitDir string) (sum []byte, ok bool) {
	n := int64(g.algo.Size())
	sum, err := gitobj.GuardValue(g.b, func() ([]byte, error) {
		f, fi, err := gitobj.OpenRegular(filepath.Join(gitDir, "index"), false)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if fi.Size() < n {
			return nil, errors.New("short")
		}
		buf := make([]byte, n)
		if _, err := f.ReadAt(buf, fi.Size()-n); err != nil {
			return nil, err
		}
		return buf, nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true
	}
	if err != nil || !slices.ContainsFunc(sum, func(c byte) bool { return c != 0 }) {
		return nil, false
	}
	return sum, true
}

// leftKey is what localOnly and otherIndexes read, as one string: the
// base, HEAD, the worktrees, every ref, the reflogs, and each other
// worktree's index by the checksum git ends it with (of its content, which
// the parse checks: reading 20 bytes of each, not the whole). "" when an
// index has no checksum (index.skipHash) or its end cannot be read: then
// nothing is replayed.
func (g *gatherer) leftKey(wts []worktree, more bool, r *refs, logs map[string]string) string {
	var k strings.Builder
	fmt.Fprintf(&k, "base %q %q\nhead %q %q %v\nmore %v\n", g.cs.Base.ID, g.cs.Base.Tree, g.f.Head, g.f.Branch, g.f.Detached, more)
	for _, wt := range wts {
		sum, ok := g.indexSum(wt.dir)
		if !ok {
			return ""
		}
		fmt.Fprintf(&k, "wt %q %q %x\n", wt.name, wt.dir, sum)
	}
	for _, m := range []map[string]string{r.local, r.remote, logs} {
		for _, n := range slices.Sorted(maps.Keys(m)) {
			fmt.Fprintf(&k, "%q %q\n", n, m[n])
		}
		k.WriteString("--\n")
	}
	for _, n := range slices.Sorted(maps.Keys(r.odd)) {
		fmt.Fprintf(&k, "odd %q\n", n)
	}
	return k.String()
}

// readDir lists at most max entries of the directory dir, sorted by name,
// within the budget's time, without following a symlink. more is set when
// the directory holds more.
func (g *gatherer) readDir(dir string, max int) (ents []fs.DirEntry, more bool, err error) {
	if err := g.b.Spend(1); err != nil {
		return nil, false, err
	}
	max = max0(max)
	got, err := gitobj.GuardValue(g.b, func() ([]fs.DirEntry, error) {
		d, err := gitobj.OpenDir(dir)
		if err != nil {
			return nil, err
		}
		defer d.Close()
		e, err := d.ReadDir(max + 1)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		return e, nil
	})
	if err != nil {
		return nil, false, err
	}
	if len(got) > max {
		got, more = got[:max], true
	}
	slices.SortFunc(got, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return got, more, nil
}

// max0 is n, or 0 when n is negative.
func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

// worktree is another worktree of the repository: its name for a Problem
// and its git directory.
type worktree struct{ name, dir string }

// otherWorktrees lists the repository's worktrees other than the one
// gathered: the main one (the common directory) and those under
// worktrees/, at most MaxWorktrees of them; more is set when there are
// more.
func (g *gatherer) otherWorktrees() (wts []worktree, more bool, err error) {
	if g.repo.GitDir != g.repo.CommonDir {
		wts = append(wts, worktree{"the main worktree", g.repo.CommonDir})
	}
	// Two more than the bound: one may be the worktree gathered, and one
	// says that there are more.
	ents, _, err := g.readDir(filepath.Join(g.repo.CommonDir, "worktrees"), MaxWorktrees+2)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return wts, false, err
	}
	own, ownErr := diskguard.Stat(g.repo.GitDir)
	for _, e := range ents {
		d := filepath.Join(g.repo.CommonDir, "worktrees", e.Name())
		if !e.IsDir() || d == g.repo.GitDir {
			continue
		}
		if fi, err := e.Info(); err == nil && ownErr == nil && os.SameFile(fi, own) {
			continue // the worktree gathered, reached by another path
		}
		wts = append(wts, worktree{"worktree " + q(e.Name()), d})
	}
	if len(wts) > MaxWorktrees {
		wts, more = wts[:MaxWorktrees], true
	}
	return wts, more, nil
}

// refs is every ref of the repository by name, as written (not peeled).
type refs struct {
	// local: every ref that is not remote-tracking, and under a name of
	// its own ("HEAD of worktree x") each other worktree's detached HEAD
	// and per-worktree refs.
	local map[string]string
	// remote: the remote-tracking refs (remoteTracking).
	remote map[string]string
	// odd: refs that hold neither an object id nor the name of a ref, or
	// are not regular files.
	odd map[string]bool
}

// readRefs reads every ref: packed-refs, then the loose refs (which win),
// then the HEAD and own refs of each worktree of wts. It fails past
// MaxRefs, and when something that exists cannot be read.
func (g *gatherer) readRefs(wts []worktree) (*refs, error) {
	r := &refs{local: map[string]string{}, remote: map[string]string{}, odd: map[string]bool{}}
	n := 0
	tooMany := func() error { return errors.New("more than " + strconv.Itoa(MaxRefs) + " refs") }
	set := func(name, content string) error {
		if n++; n > MaxRefs {
			return tooMany()
		}
		delete(r.local, name)
		delete(r.remote, name)
		delete(r.odd, name)
		switch s := strings.TrimSpace(content); {
		case g.validID(s):
			if remoteTracking(name) {
				r.remote[name] = s
			} else {
				r.local[name] = s
			}
		case strings.HasPrefix(s, "ref:"):
			// A symbolic ref: its target is read under its own name.
		default:
			r.odd[name] = true
		}
		return nil
	}
	data, err := gitobj.ReadRegular(g.b, filepath.Join(g.repo.CommonDir, "packed-refs"), 256<<20, false)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" || line[0] == '#' || line[0] == '^' {
			continue
		}
		if id, name, ok := strings.Cut(line, " "); ok && strings.HasPrefix(name, "refs/") {
			if err := set(strings.TrimSpace(name), id); err != nil {
				return nil, err
			}
		}
	}
	// loose reads the ref files under dir; suffix makes the names of a
	// worktree's own refs differ from the shared ones.
	var loose func(dir, name, suffix string) error
	loose = func(dir, name, suffix string) error {
		ents, more, err := g.readDir(dir, MaxRefs-n)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if more {
			return tooMany()
		}
		for _, e := range ents {
			p, nm := filepath.Join(dir, e.Name()), name+"/"+e.Name()
			switch {
			case e.IsDir():
				if n++; n > MaxRefs {
					return tooMany()
				}
				if err := loose(p, nm, suffix); err != nil {
					return err
				}
			case strings.HasSuffix(nm, ".lock"):
				// A ref being written: the ref itself is read.
			case e.Type().IsRegular():
				data, err := gitobj.ReadRegular(g.b, p, 4096, false)
				if err != nil {
					return err
				}
				if err := set(nm+suffix, string(data)); err != nil {
					return err
				}
			default:
				// A symlink or a special file where a ref is kept.
				if err := set(nm+suffix, ""); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := loose(filepath.Join(g.repo.CommonDir, "refs"), "refs", ""); err != nil {
		return nil, err
	}
	if g.repo.GitDir != g.repo.CommonDir {
		if err := loose(filepath.Join(g.repo.GitDir, "refs"), "refs", " of this worktree"); err != nil {
			return nil, err
		}
	}
	for _, wt := range wts {
		data, err := gitobj.ReadRegular(g.b, filepath.Join(wt.dir, "HEAD"), 4096, false)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue // not a worktree's directory
			}
			return nil, err
		}
		if err := set("HEAD of "+wt.name, string(data)); err != nil {
			return nil, err
		}
		if wt.dir != g.repo.CommonDir {
			if err := loose(filepath.Join(wt.dir, "refs"), "refs", " of "+wt.name); err != nil {
				return nil, err
			}
		}
	}
	return r, nil
}

// readReflogs returns the commit ids the HEAD reflog of each worktree
// (this one and those of wts) names, each with whose reflog it is. Of each
// reflog the newest MaxReflogEntries entries are looked at and, when the
// base is a repository commit, those no older than it: what HEAD was on
// before the reviewed work began is not that work. A reflog that cannot be
// read, or holds more entries since the base than the bound, is a Problem.
func (g *gatherer) readReflogs(wts []worktree) map[string]string {
	f := g.f
	var since int64
	if base := g.cs.Base; base.Source == changeset.SourceRepository && base.ID != base.Tree && g.validID(base.ID) {
		if c, err := g.readCommit(base.ID); err == nil {
			since = c.Time
		}
	}
	out := map[string]string{}
	for _, wt := range append([]worktree{{"", g.repo.GitDir}}, wts...) {
		whose := "HEAD"
		if wt.name != "" {
			whose = "HEAD of " + wt.name
		}
		data, err := gitobj.ReadRegular(g.b, filepath.Join(wt.dir, "logs", "HEAD"), 64<<20, false)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			f.problem("The reflog of %s could not be read (%s): whether it names commits that are on no ref is not known.", whose, q(err.Error()))
			continue
		}
		lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
		cut := len(lines) > MaxReflogEntries
		if cut {
			lines = lines[len(lines)-MaxReflogEntries:]
		}
		for i, line := range lines {
			head, _, _ := strings.Cut(line, "\t")
			w := strings.Fields(head)
			var t int64
			ok := len(w) >= 4
			if ok {
				t, err = strconv.ParseInt(w[len(w)-2], 10, 64)
				ok = err == nil
			}
			if i == 0 && cut && (!ok || t >= since) {
				f.problem("The reflog of %s holds more than %d entries since the base: whether the older ones name commits that are on no ref is not known.", whose, MaxReflogEntries)
			}
			if !ok || t < since || !g.validID(w[1]) {
				continue
			}
			if _, seen := out[w[1]]; !seen {
				out[w[1]] = whose
			}
		}
	}
	return out
}

// peel returns the commit the object id leads to through tags. commit is
// "" with a nil error when it leads to a tree or a blob.
func (g *gatherer) peel(id string) (commit string, err error) {
	// a remembered peel stands only while the ref's object and what it
	// peels to are both still in the store (a cold peel reads both)
	if p, ok := g.memo.Peel(id); ok && g.store.Has(id) && (p.ID == "" || g.store.Has(p.ID)) {
		if p.Commit == nil {
			return "", nil
		}
		return p.ID, nil
	}
	r, err := gitobj.GuardValue(g.b, func() (gitobj.Peeled, error) {
		commit, typ, c, err := g.store.Peel(id)
		if err != nil {
			// Peel refuses a blob; a ref to one holds no commit.
			if typ, _, rerr := g.store.Read(id); rerr == nil && typ == "blob" {
				return gitobj.Peeled{Type: "blob"}, nil
			}
		}
		return gitobj.Peeled{ID: commit, Type: typ, Commit: c}, err
	})
	if err != nil {
		return "", err
	}
	g.memo.PutPeel(id, r)
	if r.Commit == nil {
		return "", nil
	}
	return r.ID, nil
}

// localOnly makes a Problem of the commits this clone names that neither
// HEAD nor any remote-tracking ref has. Two sentences, by what names them:
//
//   - local refs (an unpushed branch beside the one checked out, a local
//     tag, the stash, another worktree's branch or detached HEAD): every
//     such ref is counted, the first few named, and the commits counted;
//   - a reflog alone (logs: commit id -> whose reflog): commits left on a
//     detached HEAD, or replaced by an amend or a rebase, which no ref
//     holds and git gc deletes.
//
// In a repository without remote-tracking refs that is everything HEAD
// does not reach. One walk (paint) answers both; when a bound stops it, or
// an object cannot be read, the refs concerned are named as not known and
// no count is given.
func (g *gatherer) localOnly(r *refs, logs map[string]string) {
	f := g.f
	if len(r.odd) > 0 {
		odd := make([]string, 0, len(r.odd))
		for name := range r.odd {
			odd = append(odd, name)
		}
		slices.Sort(odd)
		f.problem("%d refs hold neither an object id nor the name of a ref (%s): what they held is not known.", len(odd), g.refList(odd))
	}
	names := make([]string, 0, len(r.local))
	for name := range r.local {
		names = append(names, name)
	}
	slices.Sort(names)
	logIDs := make([]string, 0, len(logs))
	for id := range logs {
		logIDs = append(logIDs, id)
	}
	slices.Sort(logIDs)
	// Quick way out: every local ref and reflog entry names what HEAD or a
	// remote-tracking ref names.
	named := map[string]bool{f.Head: true}
	for _, id := range r.remote {
		named[id] = true
	}
	if !slices.ContainsFunc(names, func(name string) bool { return !named[r.local[name]] }) &&
		!slices.ContainsFunc(logIDs, func(id string) bool { return !named[id] }) {
		return
	}
	peeled := map[string]string{} // id as written -> commit, "" for none
	exclude := map[string]bool{}
	if f.Head != "" {
		exclude[f.Head] = true
	}
	for _, id := range r.remote {
		if _, ok := peeled[id]; !ok {
			// A remote-tracking ref that cannot be read excludes nothing:
			// more is reported, never less.
			peeled[id], _ = g.peel(id)
		}
		if c := peeled[id]; c != "" {
			exclude[c] = true
		}
	}
	var unread []string              // refs whose object could not be read
	holders := map[string][]string{} // commit -> the local refs naming it
	var heads []string
	for _, name := range names {
		id := r.local[name]
		c, ok := peeled[id]
		if !ok {
			var err error
			if c, err = g.peel(id); err != nil {
				unread = append(unread, name)
				continue
			}
			peeled[id] = c
		}
		if c == "" || exclude[c] {
			continue
		}
		if holders[c] == nil {
			heads = append(heads, c)
		}
		holders[c] = append(holders[c], name)
	}
	if len(unread) > 0 {
		f.problem("%d local refs name objects that could not be read (%s): whether they hold commits no remote has is not known.", len(unread), g.refList(unread))
	}
	var logHeads []string
	for _, id := range logIDs {
		if exclude[id] || holders[id] != nil {
			continue
		}
		if _, err := g.readCommit(id); err != nil {
			continue // gone, or not a commit: nothing left to lose
		}
		logHeads = append(logHeads, id)
	}
	if len(heads)+len(logHeads) == 0 {
		return
	}
	others := make([]string, 0, len(exclude))
	for c := range exclude {
		others = append(others, c)
	}
	slices.Sort(others)
	// refsOf names the local refs of the heads the walk did not reach from
	// HEAD or a remote-tracking ref; logsOf the reflogs of the commits it
	// reached from nothing else.
	refsOf := func(w *walk) (out []string) {
		for _, c := range heads {
			if w.flags[c]&fromOther == 0 {
				out = append(out, holders[c]...)
			}
		}
		slices.Sort(out)
		return out
	}
	logsOf := func(w *walk) (ids, whose []string) {
		for _, id := range logHeads {
			if w.flags[id]&(fromOther|fromHead) == 0 {
				ids = append(ids, id)
				if !slices.Contains(whose, logs[id]) {
					whose = append(whose, logs[id])
				}
			}
		}
		slices.Sort(whose)
		return ids, whose
	}
	w, bound, err := g.paint(heads, others, logHeads)
	why := ""
	switch {
	case err != nil:
		why = q(err.Error())
	case bound:
		why = "more than " + strconv.Itoa(MaxCommits) + " commits to walk"
	}
	held := refsOf(w)
	lost, whose := logsOf(w)
	if why != "" {
		// A flag the walk set is true; one it did not set proves nothing.
		if len(held) > 0 {
			f.problem("Whether %d local refs (%s) hold commits that neither HEAD nor any remote-tracking ref has is not known (%s).", len(held), g.refList(held), why)
		}
		if len(lost) > 0 {
			f.problem("Whether the commits the reflog of %s names are on a ref or a remote is not known (%s).", strings.Join(whose, ", "), why)
		}
		return
	}
	if len(held) > 0 {
		n := w.count(func(fl uint8) bool { return fl&fromHead != 0 && fl&fromOther == 0 })
		f.onlyHere("%d local refs (%s) hold %d commits that neither HEAD nor any remote-tracking ref has: only this clone keeps them.", len(held), g.refList(held), n)
	}
	if len(lost) > 0 {
		newest := lost[0]
		for _, id := range lost[1:] {
			if w.commits[id].Time > w.commits[newest].Time {
				newest = id
			}
		}
		n := w.count(func(fl uint8) bool { return fl == fromLog })
		f.onlyHere("%d commits (newest %s) are on no ref and no remote has them: only the reflog of %s names them (left on a detached HEAD, or replaced by an amend or a rebase), and git gc may delete them.", n, newest[:12], strings.Join(whose, ", "))
	}
}

// refList words ref names for a Problem: the first five, quoted, the stash
// with its number of entries, and how many more there are.
func (g *gatherer) refList(names []string) string {
	var b strings.Builder
	for i, name := range names {
		if i == 5 {
			b.WriteString(", and " + strconv.Itoa(len(names)-i) + " more")
			break
		}
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(q(name))
		if name == "refs/stash" {
			if n := g.stashEntries(); n > 0 {
				b.WriteString(" with " + strconv.Itoa(n) + " stash entries")
			}
		}
	}
	return b.String()
}

// stashEntries counts the entries the stash's reflog lists: every stash
// but the newest is held by that reflog alone. 0 when it cannot be read.
func (g *gatherer) stashEntries() (n int) {
	data, err := gitobj.ReadRegular(g.b, filepath.Join(g.repo.CommonDir, "logs", "refs", "stash"), 64<<20, false)
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}

// otherIndexes makes a Problem of each other worktree whose index differs
// from its HEAD: work staged there and not committed, removals from the
// index included. Files changed there and not staged are not looked at
// (ruling R25 leaves other working trees to the harness). An index or a
// HEAD that cannot be read is said as not known; so is the count when the
// bound on tree entries (one for all the worktrees) stops the comparison.
func (g *gatherer) otherIndexes(wts []worktree) {
	f := g.f
	budget := MaxTreeEntries
	for _, wt := range wts {
		if _, err := diskguard.Lstat(filepath.Join(wt.dir, "index")); errors.Is(err, fs.ErrNotExist) {
			continue // a bare repository's directory, or nothing ever staged
		}
		x, why := g.loadIndex(wt.dir)
		if x == nil {
			f.problem("%s in %s: whether work is staged there is not known.", why, wt.name)
			continue
		}
		tree := g.algo.EmptyTree()
		id, _, err := gitobj.OpenRepo(g.b, wt.dir).Ref("HEAD")
		if err == nil {
			var c *gitobj.Commit
			if c, err = g.readCommit(id); err == nil {
				tree = c.Tree
			}
		} else if errors.Is(err, fs.ErrNotExist) {
			err = nil // an unborn branch
		}
		if err != nil {
			f.problem("HEAD of %s could not be read (%s): whether work is staged there is not known.", wt.name, q(err.Error()))
			continue
		}
		if g.sub != "" {
			x = x.scope(g.sub)
			if tree, err = g.subTree(tree, g.sub); err != nil {
				f.problem("HEAD of %s could not be read (%s): whether work is staged there is not known.", wt.name, q(err.Error()))
				continue
			}
		}
		st, err := g.staged(x, tree, &budget)
		switch first := firstStaged(st); {
		case err != nil && first == "":
			f.problem("The index and HEAD of %s could not be compared in full (%s): whether work is staged there is not known.", wt.name, q(err.Error()))
		case err != nil:
			f.onlyHere("Paths are staged and not committed in %s (one: %s, %s); the index and its HEAD could not be compared in full (%s): how many is not known.", wt.name, q(first), st[first], q(err.Error()))
		case first != "":
			f.onlyHere("%d paths are staged and not committed in %s (first: %s, %s).", len(st), wt.name, q(first), st[first])
		}
	}
}

// firstStaged returns the first path of st by name, "" when st is empty.
func firstStaged(st map[string]string) (first string) {
	for p := range st {
		if first == "" || p < first {
			first = p
		}
	}
	return first
}

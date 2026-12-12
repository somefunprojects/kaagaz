package wsfacts

import (
	"container/heap"
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// readHead fills Branch, Head and Detached, and HEAD's tree. It reports
// whether HEAD's commit (or an unborn branch, as the empty tree) is known.
func (g *gatherer) readHead() bool {
	f := g.f
	id, symref, err := g.repo.Ref("HEAD")
	if symref != "" {
		if b, ok := strings.CutPrefix(symref, "refs/heads/"); ok {
			f.Branch = b
		}
	}
	if symref != "" && !branchName(symref) {
		// Not a name git would give a branch: a placeholder of a ref store
		// this package does not read (reftable's "refs/heads/.invalid"), or
		// damage. Never an unborn branch.
		f.Branch = ""
		f.problem("HEAD names %s, which is not a valid branch name: branch, commits and uncommitted work are unknown.", q(symref))
		return false
	}
	if err != nil {
		if symref != "" && errors.Is(err, fs.ErrNotExist) {
			// An unborn branch: no commit yet, HEAD's tree is empty.
			g.headTree = g.algo.EmptyTree()
			return true
		}
		f.Branch = ""
		f.problem("HEAD could not be read (%s): branch, commits and uncommitted work are unknown.", q(err.Error()))
		return false
	}
	f.Detached = symref == ""
	if !g.validID(id) {
		f.problem("HEAD names %s, not a %s commit id: commits and uncommitted work are unknown.", q(id), g.algo)
		return false
	}
	f.Head = id
	c, err := g.readCommit(id)
	if err != nil {
		f.problem("HEAD's commit could not be read (%s): uncommitted work is unknown.", q(err.Error()))
		return false
	}
	g.headTree = c.Tree
	return true
}

// branchName reports whether ref is a name git could give a ref: no
// component empty or starting with ".", none ending in ".lock" or ".", no
// "..", "@{", control characters or the characters git refuses.
func branchName(ref string) bool {
	if !strings.HasPrefix(ref, "refs/") || strings.Contains(ref, "..") || strings.Contains(ref, "@{") ||
		strings.ContainsAny(ref, "\\ ~^:?*[\x7f") {
		return false
	}
	for _, part := range strings.Split(ref, "/") {
		if part == "" || part[0] == '.' || strings.HasSuffix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	for _, r := range ref {
		if r < 0x20 {
			return false
		}
	}
	return true
}

// readAhead fills the upstream fields and Ahead.
func (g *gatherer) readAhead(headOK bool) {
	f := g.f
	if !headOK {
		return
	}
	if f.Branch == "" {
		f.NoUpstream = true
	} else {
		remote := g.cfg.get("branch." + f.Branch + ".remote")
		merge := g.cfg.get("branch." + f.Branch + ".merge")
		if remote == "" || merge == "" {
			f.NoUpstream = true
		} else {
			ref, ok := g.upstreamRef(remote, merge)
			if !ok {
				return
			}
			if remoteTracking(ref) {
				g.countUpstream(ref)
				return
			}
			// Only a remote-tracking ref says what a remote has: being level
			// with a local ref says nothing about what exists elsewhere.
			f.NoUpstream = true
			if strings.HasPrefix(ref, "refs/heads/") {
				f.problem("The upstream of branch %s is the local branch %s, not a remote-tracking ref: nothing is known pushed.", q(f.Branch), q(ref))
			} else {
				f.problem("The upstream of branch %s is %s, not a remote-tracking ref (refs/remotes/): nothing is known pushed.", q(f.Branch), q(ref))
			}
		}
	}
	// No upstream: count the commits since the base, when the base is a
	// repository commit.
	if f.Head == "" {
		f.UpstreamKnown = true // an unborn branch has no commits
		return
	}
	base := g.cs.Base
	if base.Source != changeset.SourceRepository || base.ID == base.Tree || !g.validID(base.ID) {
		f.problem("The branch has no upstream and the base is not a repository commit: commits not pushed are not counted.")
		return
	}
	n, atLeast, reached, err := g.countAhead(f.Head, base.ID)
	if err != nil {
		f.problem("Commits since the base could not be counted (%s).", q(err.Error()))
		return
	}
	if !reached && !atLeast {
		f.problem("HEAD does not descend from the base commit: commits not pushed are not counted.")
		return
	}
	// A commit any remote-tracking ref reaches is known to a remote, branch
	// or no branch (ruling R36: a hint never states what is false): the
	// count is of the commits since the base that no such ref reaches.
	if n > 0 {
		remotes, err := g.remoteIDs()
		if err != nil {
			f.problem("The remote-tracking refs could not be read (%s): how many commits since the base no remote has is not known.", q(err.Error()))
			return
		}
		if len(remotes) > 0 {
			w, bound, err := g.paint([]string{f.Head}, append([]string{base.ID}, remotes...), nil)
			if err != nil {
				f.problem("Commits since the base on no remote-tracking ref could not be counted (%s).", q(err.Error()))
				return
			}
			n, atLeast = w.only(), atLeast || bound
		}
	}
	f.UpstreamKnown, f.Ahead, f.AheadAtLeast = true, n, atLeast
}

// remoteIDs returns the commits the remote-tracking refs name, each once.
func (g *gatherer) remoteIDs() ([]string, error) {
	r, err := g.readRefs(nil)
	if err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(r.remote))
	var ids []string
	seen := map[string]bool{}
	for _, name := range names {
		c, err := g.peel(r.remote[name])
		if err != nil {
			return nil, err
		}
		if c != "" && !seen[c] { // a ref to a tree or a blob names no commit
			seen[c] = true
			ids = append(ids, c)
		}
	}
	return ids, nil
}

// remoteTracking reports whether ref is one git writes on a fetch or a
// push to say what a remote has: refs/remotes/*, and the refs of a
// maintenance prefetch (refs/prefetch/remotes/*), which hold fetched
// commits only. Every other ref is local: what it holds, only this clone
// is known to hold.
func remoteTracking(ref string) bool {
	return strings.HasPrefix(ref, "refs/remotes/") || strings.HasPrefix(ref, "refs/prefetch/remotes/")
}

// upstreamRef names the ref that branch.<b>.remote and .merge make the
// upstream, and fills Upstream. ok is false, with a Problem, when no ref
// is named. With remote "." the ref is merge itself, as git reads it.
func (g *gatherer) upstreamRef(remote, merge string) (ref string, ok bool) {
	f := g.f
	if remote == "." {
		if !branchName(merge) {
			f.problem("The upstream of branch %s is %s, not a ref: commits not pushed are not counted.", q(f.Branch), q(merge))
			return "", false
		}
		f.Upstream = strings.TrimPrefix(strings.TrimPrefix(merge, "refs/heads/"), "refs/remotes/")
		return merge, true
	}
	branch, isBranch := strings.CutPrefix(merge, "refs/heads/")
	if !isBranch || branch == "" {
		f.problem("The upstream of branch %s is %s, not a branch: commits not pushed are not counted.", q(f.Branch), q(merge))
		return "", false
	}
	f.Upstream = remote + "/" + branch
	if strings.Contains(remote, "/") || strings.Contains(remote, "://") {
		f.problem("The upstream remote of branch %s is a URL or path, not a named remote: commits not pushed are not counted.", q(f.Branch))
		return "", false
	}
	ref, why := trackingRef(g.cfg.all("remote."+remote+".fetch"), merge)
	if ref == "" {
		f.problem("The fetch refspecs of remote %s %s: commits not pushed are not counted.", q(remote), why)
		return "", false
	}
	if short, ok := strings.CutPrefix(ref, "refs/remotes/"); ok {
		f.Upstream = short
	} else {
		f.Upstream = ref
	}
	return ref, true
}

// countUpstream counts HEAD's commits the remote-tracking ref does not have.
func (g *gatherer) countUpstream(ref string) {
	f := g.f
	id, _, err := g.repo.Ref(ref)
	if err != nil || !g.validID(id) {
		f.problem("The upstream ref %s is missing or unreadable: commits not pushed are not counted.", q(ref))
		return
	}
	f.UpstreamID = id
	n, atLeast, _, err := g.countAhead(f.Head, id)
	if err != nil {
		f.problem("Commits not pushed to %s could not be counted (%s).", q(f.Upstream), q(err.Error()))
		return
	}
	f.UpstreamKnown, f.Ahead, f.AheadAtLeast = true, n, atLeast
}

// trackingRef maps the upstream branch merge (refs/heads/x) through the
// remote's fetch refspecs to the ref that tracks it, as git's @{upstream}
// does: the first positive refspec whose source matches gives the
// destination, and a negative refspec ("^...") that matches excludes it.
// It returns "" and why when nothing tracks merge: no refspec, none
// matching, or a form it does not read.
func trackingRef(specs []string, merge string) (ref, why string) {
	if len(specs) == 0 {
		return "", "are not set, so no ref tracks " + q(merge)
	}
	match := func(pat, name string) (rest string, ok bool) {
		pre, suf, glob := strings.Cut(pat, "*")
		if !glob {
			return "", pat == name
		}
		if strings.Contains(suf, "*") || len(name) < len(pre)+len(suf) || !strings.HasPrefix(name, pre) || !strings.HasSuffix(name, suf) {
			return "", false
		}
		return name[len(pre) : len(name)-len(suf)], true
	}
	for _, sp := range specs {
		if neg, ok := strings.CutPrefix(sp, "^"); ok {
			if _, m := match(neg, merge); m {
				return "", "exclude " + q(merge)
			}
		}
	}
	for _, sp := range specs {
		if strings.HasPrefix(sp, "^") {
			continue
		}
		sp = strings.TrimPrefix(sp, "+")
		src, dst, ok := strings.Cut(sp, ":")
		if !ok || dst == "" {
			continue
		}
		rest, m := match(src, merge)
		if !m {
			continue
		}
		if strings.Contains(src, "*") != strings.Contains(dst, "*") {
			return "", "hold " + q(sp) + ", which is not read"
		}
		if strings.Contains(dst, "*") {
			dst = strings.Replace(dst, "*", rest, 1)
		}
		if !branchName(dst) {
			return "", "map " + q(merge) + " to " + q(dst) + ", not a ref name"
		}
		return dst, ""
	}
	return "", "do not track " + q(merge)
}

// Flags of the ahead walk.
const (
	fromHead  = 1
	fromOther = 2
	fromLog   = 4
)

var errCommitBound = errors.New("commit bound reached")

// walk is the state of one paint.
type walk struct {
	g       *gatherer
	commits map[string]*gitobj.Commit
	flags   map[string]uint8
	inQueue map[string]bool
	queue   commitQueue
	nonU    int // queued commits without fromOther
	shallow map[string]bool
}

// countAhead counts the commits reachable from head and not from other. It
// walks both histories together, newest first by committer time, until
// every commit left to visit is reachable from other (git's own stopping
// rule, with the same slack of five commits for clock skew). reached
// reports whether other is reachable from head. When MaxCommits commits
// were read, atLeast is set and n counts what was seen.
func (g *gatherer) countAhead(head, other string) (n int, atLeast, reached bool, err error) {
	if head == other {
		return 0, false, true, nil
	}
	w, atLeast, err := g.paint([]string{head}, []string{other}, nil)
	if err != nil {
		return 0, false, false, err
	}
	return w.only(), atLeast, w.flags[other]&fromHead != 0, nil
}

// paint walks from heads (flag fromHead), others (flag fromOther) and
// logs (flag fromLog) together, as countAhead says, and returns the walk:
// a commit without fromOther is reachable from no other, and its other
// flags say from which of heads and logs it is. A flag set is always true;
// when bound is set (MaxCommits commits were read) or err is not nil, a
// flag not set proves nothing.
func (g *gatherer) paint(heads, others, logs []string) (w *walk, bound bool, err error) {
	w = &walk{g: g, commits: map[string]*gitobj.Commit{}, flags: map[string]uint8{}, inQueue: map[string]bool{}, shallow: g.readShallow()}
	for _, id := range heads {
		if err == nil {
			err = w.add(id, fromHead)
		}
	}
	for _, id := range others {
		if err == nil {
			err = w.add(id, fromOther)
		}
	}
	for _, id := range logs {
		if err == nil {
			err = w.add(id, fromLog)
		}
	}
	slop := 5
	for err == nil && w.queue.Len() > 0 {
		if w.nonU == 0 {
			if slop--; slop < 0 {
				break
			}
		} else {
			slop = 5
		}
		id := heap.Pop(&w.queue).(queued).id
		w.inQueue[id] = false
		fl := w.flags[id]
		if fl&fromOther == 0 {
			w.nonU--
		}
		if w.shallow[id] {
			continue
		}
		for _, p := range w.commits[id].Parents {
			if err = w.add(p, fl); err != nil {
				break
			}
		}
	}
	if errors.Is(err, errCommitBound) {
		return w, true, nil
	}
	return w, false, err
}

// only counts the commits seen that are reachable from a head alone.
func (w *walk) only() int { return w.count(func(fl uint8) bool { return fl == fromHead }) }

// count counts the commits seen whose flags is holds of.
func (w *walk) count(is func(fl uint8) bool) (n int) {
	for _, fl := range w.flags {
		if is(fl) {
			n++
		}
	}
	return n
}

// add gives commit id the flags fl, and queues it when that is news.
func (w *walk) add(id string, fl uint8) error {
	old := w.flags[id]
	if old|fl == old {
		return nil
	}
	c, ok := w.commits[id]
	if !ok {
		if len(w.commits) >= MaxCommits {
			return errCommitBound
		}
		var err error
		if c, err = w.g.readCommit(id); err != nil {
			if errors.Is(err, gitobj.ErrMissing) {
				return errors.New("commit " + id + " is missing (a shallow or partial clone?)")
			}
			return err
		}
		w.commits[id] = c
	}
	nu := old | fl
	w.flags[id] = nu
	if w.inQueue[id] {
		if old&fromOther == 0 && nu&fromOther != 0 {
			w.nonU--
		}
		return nil
	}
	w.inQueue[id] = true
	heap.Push(&w.queue, queued{id, c.Time})
	if nu&fromOther == 0 {
		w.nonU++
	}
	return nil
}

// readShallow returns the commits whose parents a shallow clone left out.
func (g *gatherer) readShallow() map[string]bool {
	out := map[string]bool{}
	data, err := gitobj.ReadRegular(g.b, filepath.Join(g.repo.CommonDir, "shallow"), 16<<20, false)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); g.validID(line) {
			out[line] = true
		}
	}
	return out
}

type queued struct {
	id   string
	time int64
}

// commitQueue is a max-heap by committer time, ties by id.
type commitQueue []queued

func (q commitQueue) Len() int { return len(q) }
func (q commitQueue) Less(i, j int) bool {
	if q[i].time != q[j].time {
		return q[i].time > q[j].time
	}
	return q[i].id < q[j].id
}
func (q commitQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *commitQueue) Push(x any)   { *q = append(*q, x.(queued)) }
func (q *commitQueue) Pop() any {
	old := *q
	x := old[len(old)-1]
	*q = old[:len(old)-1]
	return x
}

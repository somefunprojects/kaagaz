// Package wsfacts reads facts about the git working tree a change set was
// loaded from: which paths the index tracks, which branch HEAD is on, how
// many commits are not pushed, and which paths hold work not committed.
//
// # What the facts are for
//
// The reviewed party is an honest but careless coding agent (ruling R25):
// it leaves work uncommitted, commits and does not push, adds files it
// forgot to track. Review views use these facts ONLY to promote items (put
// them first, mark them "not committed", "not pushed", "untracked"). They
// never hide, drop or demote anything, so a wrong or missing fact can only
// fail to promote. Nothing here is verified against a hostile writer: refs,
// the index and the configuration are whatever the agent left.
//
// # No git (ruling R9)
//
// No git process runs and os/exec is not reachable from here. Objects are
// read with review/gitobj (every object hash-verified); the index, the
// configuration and the refs are read by small parsers in this package.
// Every read is bounded: files by size (gitobj.ReadRegular), work and time
// by one gitobj.Budget built from the context, commit walks and tree diffs
// by counts.
//
// # The facts and their limits
//
//   - Index (IndexKnown, Tracked): the paths of the index file, all stages,
//     versions 2, 3 and 4, sparse-directory entries tracking everything under
//     them. A split index, an unknown version or any inconsistency leaves
//     IndexKnown false. Doubt: the index is the agent's; a stale or
//     hand-written one is believed.
//
//   - Branch, Head: what HEAD names through the refs, which the agent can
//     write. HEAD on an unborn branch has a Branch and no Head.
//
//   - Upstream, UpstreamID, Ahead, NoUpstream: the upstream comes from
//     branch.<b>.remote and branch.<b>.merge in the repository's config (and
//     config.worktree), mapped to the remote-tracking ref through the
//     remote's fetch refspecs as git's @{upstream} does (first matching
//     refspec, negative refspecs excluding); no refspec, no match or a form
//     not read is a Problem and no count. An upstream on remote "." is a
//     local branch, not a pushed copy: NoUpstream is set, with a Problem
//     naming it, and Ahead counts since the base as with no upstream. Doubt:
//     the remote-tracking ref says what was last fetched or pushed, not what
//     the server holds. Ahead walks commits newest first by committer time,
//     as git does; clock skew can make it count too many. With no upstream
//     Ahead counts commits since the base commit when the base is a
//     repository commit that HEAD descends from. When the walk's bound is
//     hit, AheadAtLeast is set and Ahead is only an estimate of "many".
//
//   - Uncommitted: paths whose working-tree content or mode differs from
//     HEAD's tree. Untracked and ignored files count (a reset or a lost
//     machine loses them too); callers that want only tracked work combine
//     it with Tracked. It is computed from the change set, not by walking
//     the tree again: the change set's paths are compared with HEAD, and,
//     when the base is a repository commit other than HEAD, the paths that
//     differ between the base's tree and HEAD's tree are added (outside the
//     change set the working tree equals the base). With a session-snapshot
//     base only the change set's paths are compared, and Problems says so.
//     Limits: bytes are hashed as they are on disk (no clean filters, no
//     line-ending conversion), the executable bit counts even where
//     core.filemode is off, a submodule is compared by the commit its own
//     HEAD names only where the base and HEAD differ there (a commit made
//     inside a submodule is otherwise not seen), and a file missing from
//     disk that the index marks skip-worktree (or holds under a sparse
//     directory) is not counted. A file the change set could not read or
//     did not examine is a Problem, not a guess.
//
//   - Shape: a repository format version or extension not known here, an
//     unknown object format, or a ref store other than files (reftable) is
//     a Problem and leaves the facts it would touch unknown; HEAD naming
//     something that is not a valid branch name (reftable's placeholder
//     "refs/heads/.invalid") is never taken for an unborn branch.
//
//   - Work only this clone holds (ruling R36, one rule by class): commits
//     that something here names (a ref that is not remote-tracking: a
//     branch, a tag, refs/stash, a note, a per-worktree ref; another
//     worktree's HEAD; the HEAD reflog of any worktree) and that neither
//     HEAD nor any remote-tracking ref reaches; and, in every other
//     worktree, an index that differs from that worktree's HEAD. Each is a
//     sentence in Problems: the refs counted and the first few named, the
//     commits counted by the one walk that proves them unreached. HEAD's
//     own commits are Ahead and NoUpstream; this worktree's index against
//     HEAD (git rm --cached, a staged change reverted on disk) is in
//     Uncommitted, with a Problem where the working files do not show it.
//     Bounds: MaxRefs, MaxWorktrees, MaxReflogEntries, MaxCommits,
//     MaxTreeEntries. Past one, the sentence says "not known" and gives no
//     count.
//
// Everything that could not be read is one short sentence in Problems,
// repository text in it quoted, and the matching Known flag stays false.
// Problems also carries the sentences of work only this clone holds; those
// are in OnlyHere too, so a reader can show them as findings.
package wsfacts

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Bounds of a gather. They are variables for tests.
var (
	// MaxTime bounds the whole of Gather.
	MaxTime = 2 * time.Minute
	// MaxIndexBytes bounds the index file read.
	MaxIndexBytes int64 = 512 << 20
	// MaxCommits bounds the commits read by one walk: the ahead count, and
	// the walk from the local refs and reflogs.
	MaxCommits = 20000
	// MaxTreeEntries bounds the entries compared between the base's tree
	// and HEAD's tree, between this worktree's index and HEAD's tree, and
	// (once for all of them) between the other worktrees' indexes and
	// their HEADs.
	MaxTreeEntries = 200000
	// MaxUncommitted bounds the length of Facts.Uncommitted.
	MaxUncommitted = 1000
	// MaxProblems bounds the length of Facts.Problems (one more line says
	// how many were dropped).
	MaxProblems = 50
	// MaxFileBytes bounds a working-tree file read to hash it.
	MaxFileBytes int64 = 1 << 30
)

// Facts are what Gather learned about a working tree. A nil *Facts means
// nothing was gathered; its methods say so.
type Facts struct {
	// IndexKnown is set when the index was read: a missing index file (a
	// fresh repository) is known and empty; an unreadable, unsupported or
	// damaged one is unknown, with a Problem.
	IndexKnown bool

	// Branch is the short name of the branch HEAD points to ("main"), ""
	// when HEAD is detached or could not be read.
	Branch string
	// Head is the commit id HEAD names, read through the refs; "" on an
	// unborn branch or when it could not be read.
	Head string
	// Detached is set when HEAD names a commit directly.
	Detached bool

	// Upstream is the branch's configured upstream ("origin/main", or a
	// local branch name for remote "."), "" when none is configured.
	Upstream string
	// UpstreamID is the commit the upstream ref names, "" when the ref is
	// missing.
	UpstreamID string
	// UpstreamKnown is set when Ahead is meaningful: counted against the
	// upstream, or, with no upstream, against the base commit.
	UpstreamKnown bool
	// Ahead is the number of commits reachable from Head and not from the
	// upstream (with no upstream: not from the base commit, when HEAD
	// descends from it).
	Ahead int
	// AheadAtLeast is set when the walk's bound was hit: Ahead is then an
	// estimate, meaning "at least about this many".
	AheadAtLeast bool
	// NoUpstream is set when HEAD's branch has no upstream configured, its
	// upstream is a local branch (remote "."), or HEAD is detached: its
	// commits are not known to exist anywhere but this repository.
	NoUpstream bool

	// Uncommitted lists, sorted, the paths whose working-tree content or
	// mode differs from HEAD's tree, at most MaxUncommitted of them.
	Uncommitted []string
	// UncommittedMore is set when Uncommitted was cut at MaxUncommitted.
	UncommittedMore bool
	// UncommittedKnown is set when Uncommitted was computed; with a
	// Problem about part of it, it is still set and covers the rest.
	UncommittedKnown bool

	// Problems are one sentence each: what could not be read, and so is
	// not promoted; and what only this clone holds outside HEAD and the
	// working files (local refs, other worktrees, the stash, reflogs,
	// staged-only changes), which is known and is there to be promoted.
	Problems []string
	// OnlyHere are the sentences of Problems that are known facts, not
	// gaps: work that only this clone holds (commits on local refs or in a
	// reflog that no remote has, paths staged and not committed). A reader
	// shows them as findings, never as "not known".
	OnlyHere []string

	index *index
	extra int       // problems dropped beyond MaxProblems
	left  *leftWork // what readLeftWork added (GatherAfterSave); nil when it did not run
}

// SetTracked makes the index known and holding exactly paths: for callers
// that learned the index another way (a harness) and for tests.
func (f *Facts) SetTracked(paths ...string) {
	f.IndexKnown, f.index = true, &index{paths: map[string]bool{}, sparse: map[string]bool{}} // ents nil: content not known
	for _, p := range paths {
		f.index.paths[p] = false
	}
}

// Tracked reports whether path (slash-separated, relative to the top of
// the working tree) is in the index, at any stage, or lies under a
// sparse-directory entry. known is false when the index was not read.
func (f *Facts) Tracked(path string) (tracked, known bool) {
	if f == nil || !f.IndexKnown || f.index == nil {
		return false, false
	}
	return f.index.tracked(path), true
}

// IsUncommitted reports whether path is in Uncommitted. known is false when
// Uncommitted was not computed, or was cut and path is not in it.
func (f *Facts) IsUncommitted(path string) (uncommitted, known bool) {
	if f == nil || !f.UncommittedKnown {
		return false, false
	}
	if _, found := slices.BinarySearch(f.Uncommitted, path); found {
		return true, true
	}
	return false, !f.UncommittedMore
}

func (f *Facts) problem(format string, args ...any) {
	if len(f.Problems) >= MaxProblems {
		f.extra++
		return
	}
	f.Problems = append(f.Problems, fmt.Sprintf(format, args...))
}

// onlyHere records a known fact of work only this clone holds: a Problem
// (for readers that list Problems) that is also in OnlyHere.
func (f *Facts) onlyHere(format string, args ...any) {
	n := len(f.Problems)
	f.problem(format, args...)
	if len(f.Problems) > n {
		f.OnlyHere = append(f.OnlyHere, f.Problems[n])
	}
}

// q quotes repository text for a Problem: as it is when it holds only
// printable characters, Go-quoted otherwise, so no control character,
// invisible or direction-changing rune reaches whoever prints it raw.
func q(s string) string {
	if strings.ContainsFunc(s, func(r rune) bool { return r == '"' || r == '\\' || r == '�' || !strconv.IsPrint(r) }) {
		return strconv.Quote(s)
	}
	return s
}

// gatherer holds what one Gather reads.
type gatherer struct {
	f     *Facts
	cs    *changeset.ChangeSet
	sub   string // "" for repo top, else "a/b/"
	b     *gitobj.Budget
	repo  *gitobj.Repo
	store *gitobj.Store
	algo  gitobj.Algo
	cfg   config

	headTree string // HEAD's tree; "" when unknown
	trees    map[string][]gitobj.TreeEntry
	memo     *gitobj.Memo // the workspace's, across loads; nil: none
}

// Gather reads the facts of change set cs: cs.Dir is the top of the working
// tree, cs.GitDir its git directory (found from cs.Dir when empty), cs.Base
// the base. It never fails: what it could not learn is in Problems, and the
// matching Known flag stays false.
func Gather(ctx context.Context, cs *changeset.ChangeSet) *Facts {
	return GatherSubdir(ctx, cs, "")
}

// GatherSubdir is Gather for a ChangeSet loaded with Options.Confine on a
// subdirectory sub (slash-separated, relative to the repository top, "" for
// the top itself). Tracked, Uncommitted, and staged path facts are confined
// strictly to sub with paths relative to sub.
func GatherSubdir(ctx context.Context, cs *changeset.ChangeSet, sub string) *Facts {
	return GatherWith(ctx, cs, sub, nil)
}

// GatherWith is GatherSubdir with memo, the workspace's memo of facts by
// object id (commits and what refs peel to), kept across loads: a
// repository with thousands of refs then reads only the objects it has not
// read before. memo may be nil.
func GatherWith(ctx context.Context, cs *changeset.ChangeSet, sub string, memo *gitobj.Memo) *Facts {
	return gatherFacts(ctx, cs, sub, memo, nil)
}

// GatherAfterSave is GatherWith for a change set a save refreshed
// (changeset.Refresh): the facts that depend on the working tree, the
// index and HEAD are read anew; the work left in other refs and worktrees
// (the last step, the costly one where there are many) is taken from prev,
// the facts of the load the change set was refreshed from, for a save
// changes none of it. The full load behind the save reads it anew. It
// returns nil when prev cannot be used (it dropped problems at the bound, or
// did not read that work): the caller gathers in full.
func GatherAfterSave(ctx context.Context, cs *changeset.ChangeSet, sub string, memo *gitobj.Memo, prev *Facts) *Facts {
	if prev == nil || prev.left == nil || prev.left.dropped {
		return nil
	}
	return gatherFacts(ctx, cs, sub, memo, prev.left) // nil when the refs moved
}

// leftWork is what localOnly added to a Facts (the walk of the refs, the
// costly part of the work left elsewhere): its problems in order, which of
// them are also OnlyHere, and key, what that walk read (the base, HEAD, the
// worktrees, every ref and the reflogs, by content). A save replays it only
// under the same key.
type leftWork struct {
	key      string
	problems []string
	only     []bool
	dropped  bool // some were dropped at MaxProblems
}

func gatherFacts(ctx context.Context, cs *changeset.ChangeSet, sub string, memo *gitobj.Memo, left *leftWork) *Facts {
	f := &Facts{}
	defer func() {
		if f.extra > 0 {
			f.Problems = append(f.Problems, fmt.Sprintf("%d more problems were not listed.", f.extra))
			f.extra = 0
		}
	}()
	if cs == nil || cs.Dir == "" {
		f.problem("No working tree was given: no workspace facts were read.")
		return f
	}
	b := gitobj.NewBudget(ctx, MaxTime, 0)
	gitDir := cs.GitDir
	if gitDir == "" {
		d, ok := gitobj.GitDirAt(b, cs.Dir)
		if !ok {
			f.problem("The working tree has no readable .git: no workspace facts were read.")
			return f
		}
		gitDir = d
	}
	normSub := strings.Trim(filepath.ToSlash(sub), "/")
	if normSub != "" {
		normSub += "/"
	}
	g := &gatherer{f: f, cs: cs, sub: normSub, b: b, repo: gitobj.OpenRepo(b, gitDir), trees: map[string][]gitobj.TreeEntry{}, memo: memo}
	g.cfg = g.readConfig()
	readable, refs := g.readShape()
	if !readable {
		return f
	}
	g.algo = gitobj.SHA1
	if strings.EqualFold(g.cfg.get("extensions.objectformat"), "sha256") {
		g.algo = gitobj.SHA256
	}
	g.store = g.repo.Store(g.algo, gitobj.Limits{})
	defer g.store.Close()

	g.readIndex()
	headOK := refs && g.readHead()
	g.readAhead(headOK)
	g.readUncommitted(headOK)
	if refs && !g.readLeftWork(left) {
		return nil // the refs moved since left was read: GatherAfterSave's caller loads in full
	}
	if b.Exhausted() || ctx.Err() != nil {
		f.problem("The time or work budget ran out: some workspace facts may be missing.")
	}
	return f
}

// Extensions (core.repositoryformatversion 1) whose repositories this
// package reads as it reads any other: they change nothing it parses.
var knownExtensions = map[string]bool{
	"noop": true, "noop-v1": true, "preciousobjects": true, "partialclone": true,
	"worktreeconfig": true, "compatobjectformat": true, "relativeworktrees": true,
	"objectformat": true, "refstorage": true,
}

// readShape checks that the repository is of a shape this package reads
// (ruling R25: a shape it cannot read is said, never guessed at). readable
// is false when nothing can be trusted: a format version or an extension it
// does not know (git itself refuses such a repository), an object format
// other than SHA-1 and SHA-256. refs is false when only the refs cannot be
// read: a ref store other than files (reftable keeps HEAD as a placeholder
// naming "refs/heads/.invalid", which a files reader takes for an unborn
// branch). Each case is a Problem.
func (g *gatherer) readShape() (readable, refs bool) {
	f := g.f
	switch v := g.cfg.get("core.repositoryformatversion"); v {
	case "", "0":
		// Version 0: git ignores extensions.
	case "1":
		var exts []string
		for k := range g.cfg {
			if e, ok := strings.CutPrefix(k, "extensions."); ok {
				exts = append(exts, e)
			}
		}
		slices.Sort(exts)
		for _, e := range exts {
			if !knownExtensions[e] {
				f.problem("The repository uses the extension %s, which this reader does not know: no workspace facts were read.", q(e))
				return false, false
			}
		}
		if of := strings.ToLower(g.cfg.get("extensions.objectformat")); of != "" && of != "sha1" && of != "sha256" {
			f.problem("The repository's object format is %s, which is not read: no workspace facts were read.", q(of))
			return false, false
		}
	default:
		f.problem("The repository's format version is %s, which is not read: no workspace facts were read.", q(v))
		return false, false
	}
	refs = true
	if rs := strings.ToLower(g.cfg.get("extensions.refstorage")); rs != "" && rs != "files" {
		f.problem("The repository keeps its refs in a %s store, which is not read: branch, commits not pushed and uncommitted work are unknown.", q(rs))
		refs = false
	} else if fi, err := diskguard.Lstat(filepath.Join(g.repo.CommonDir, "reftable")); err == nil && fi.IsDir() {
		f.problem("The repository has a reftable ref store, which is not read: branch, commits not pushed and uncommitted work are unknown.")
		refs = false
	}
	return true, refs
}

// readObject reads a verified object under the budget's time limit.
func (g *gatherer) readObject(id string) (typ string, data []byte, err error) {
	type res struct {
		typ  string
		data []byte
	}
	out, err := gitobj.GuardValue(g.b, func() (res, error) {
		t, d, err := g.store.Read(id)
		return res{t, d}, err
	})
	return out.typ, out.data, err
}

// readCommit reads and parses the commit id.
func (g *gatherer) readCommit(id string) (*gitobj.Commit, error) {
	if c, ok := g.memo.Commit(id); ok && g.store.Has(id) {
		return c, nil
	}
	typ, data, err := g.readObject(id)
	if err != nil {
		return nil, err
	}
	if typ != "commit" {
		return nil, fmt.Errorf("object %s is a %s, not a commit", id, typ)
	}
	c, err := gitobj.ParseCommit(g.algo, data)
	if err == nil {
		g.memo.PutCommit(id, c)
	}
	return c, err
}

// readTree reads and parses the tree id, cached.
func (g *gatherer) readTree(id string) ([]gitobj.TreeEntry, error) {
	if e, ok := g.trees[id]; ok {
		return e, nil
	}
	if id == g.algo.EmptyTree() {
		return nil, nil
	}
	if e, ok := g.memo.Tree(id); ok && g.store.Has(id) {
		if err := g.b.Spend(int64(len(e)) + 1); err != nil {
			return nil, err
		}
		if len(g.trees) < 1<<16 {
			g.trees[id] = e
		}
		return e, nil
	}
	typ, data, err := g.readObject(id)
	if err != nil {
		return nil, err
	}
	if typ != "tree" {
		return nil, fmt.Errorf("object %s is a %s, not a tree", id, typ)
	}
	e, err := gitobj.ParseTree(g.algo, data, true)
	if err != nil {
		return nil, err
	}
	if err := g.b.Spend(int64(len(e)) + 1); err != nil {
		return nil, err
	}
	g.memo.PutTree(id, e)
	if len(g.trees) < 1<<16 {
		g.trees[id] = e
	}
	return e, nil
}

// validID reports whether id is a full id in the repository's format.
func (g *gatherer) validID(id string) bool {
	a, ok := gitobj.AlgoOf(id)
	return ok && a == g.algo
}

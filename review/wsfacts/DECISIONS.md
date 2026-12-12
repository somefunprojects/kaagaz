# review/wsfacts decisions

- Promote-only (R25): facts only move items up in a review. A wrong or
  missing fact fails to promote; nothing is hidden on its strength.
- No git (R9): index, config and refs parsed here; objects through
  review/gitobj; every read bounded (size caps, one Budget, MaxCommits,
  MaxTreeEntries).
- Uncommitted is derived from the change set plus a base-vs-HEAD tree diff,
  not a second walk of the working tree.
- Split index (`link` extension) is not read: IndexKnown false + Problem.
- **Doubt**: Ahead uses git's newest-first walk; clock skew may overcount,
  and with AheadAtLeast it is an estimate, not a strict lower bound.
- Upstream ref (review of M3): branch.<b>.merge is mapped through every
  remote.<r>.fetch value (config keeps all values now) as git's @{u} does:
  a matching negative refspec excludes, else the first positive match
  gives the tracking ref. No refspec, no match, a glob on one side only,
  or a destination that is not a ref name: a Problem, no count.
- Repository shape (review of M3, R25 "say it cannot"): before reading
  refs, `readShape` checks core.repositoryformatversion (0, 1) and, for
  version 1, every extension against a list of those that change nothing
  read here; an unknown one, or an object format other than sha1/sha256,
  leaves every fact unknown with a Problem. A ref store other than files
  (extensions.refstorage, or a `reftable` directory) leaves HEAD, branch,
  ahead and uncommitted unknown; the index is still read. HEAD naming a
  ref git could not name a branch (a component starting with "." etc.) is
  a Problem, never an unborn branch. Reftable itself is not read.
- **Doubt**: a refspec whose source is not a full ref ("main:...") is
  matched as text, as git does for most forms; git's DWIM expansion of
  short sources is not reproduced (such a refspec gives "do not track").
- **Doubt**: hashes raw bytes (no clean filters or autocrlf) and counts the
  exec bit even with core.filemode=false; such repos may over-report.
- **Doubt**: a commit made inside a submodule is seen only where base and
  HEAD differ at that gitlink.
- An upstream on remote "." (a local branch) is not pushed: NoUpstream, a
  Problem naming it, Ahead counted since the base. TestConfig changed to
  match (it had encoded the old count against the local branch).
- Work only this clone holds (R36; replaces the M3b list of stash
  and detached-HEAD reflog). One rule by class, two parts:
  1. Commits. A commit is said when something here names it and neither
     HEAD nor any remote-tracking ref (refs/remotes/*, refs/prefetch/
     remotes/*) reaches it. What names: every other ref, loose or packed
     (branches, tags peeled, refs/stash, notes, bisect, per-worktree refs,
     anything else under refs/), every other worktree's HEAD, and the
     HEAD reflog of every worktree. One walk (`paint`, three flags: local
     ref, HEAD-or-remote, reflog) answers all of it; a commit reached
     from a remote-tracking ref or HEAD is never said. Two sentences: "N
     local refs (first five named) hold M commits..." and "M commits are
     on no ref and no remote has them: only the reflog of ... names
     them". N counts refs, M counts commits the walk flagged; a commit
     that both a ref and a reflog name is in the first sentence only.
     HEAD's own commits stay the Ahead and NoUpstream facts. Without any
     remote-tracking ref, everything HEAD does not reach is said.
  2. Indexes. Each other worktree's index is compared with that
     worktree's HEAD tree (`staged`: removed from the index, added,
     other content or mode, unmerged); this worktree's with HEAD in
     readUncommitted, where a path staged differently from HEAD is in
     Uncommitted and, when the working files do not show it (git rm
     --cached, staged then reverted on disk), also a sentence. Other
     worktrees' unstaged files are not read (left to the harness).
- Bounds of the above, and what is "not known" (never a number, never
  silence): MaxRefs (100000, names and directories; loose directories
  are listed at most that far, `readDir`); packed-refs 256 MiB, a loose
  ref 4 KiB; MaxWorktrees (64: the rest are named as not read, the
  first 64 still are); MaxReflogEntries (1000 newest per reflog, file 64
  MiB; when the cut falls inside the entries since the base, that is
  said); MaxCommits (20000 per walk: the refs and reflogs the walk had
  not reached from a remote are named "whether ... is not known", no
  count); MaxTreeEntries (200000, one budget for all the other
  worktrees, one for this index: when it stops a comparison, paths
  already found are said without a count, "how many is not known"). A
  ref whose object cannot be read, and a ref file holding neither an id
  nor a ref name (or a symlink), are said by name. A reflog commit
  whose object is gone is nothing left to lose and is passed over.
- The stash's entry count is the line count of logs/refs/stash, said
  beside refs/stash when that file is read; the commits counted are
  those refs/stash reaches (the newest entry), not older entries'.
- Reflog entries older than the base commit's committer time are not
  looked at (when the base is a repository commit): what HEAD was on
  before the reviewed work is not that work.
- Removed with R36: the walk that proved "no ref holds it" (`unheld`,
  reflogSkew), the exception of refs/stash from it, the worktree count
  failing the whole ref read, a ref count that counted commits.
- Tested by hand mutants (go test -overlay, not kept): remote-tracking
  test off, reflog flag dropped or merged, bound ignored, directory
  bound off, other worktrees' HEAD or reflog skipped, counts under a
  bound, index removals dropped. All noticed; one equivalent survivor
  (skipping reflog ids a ref names is only a shortcut).
- `Facts.OnlyHere` (added when this was merged with the reviewdoc work):
  the sentences of Problems that are known facts of work only this clone
  holds (commits on local refs or only in a reflog, paths staged and not
  committed, here or in another worktree), set by `onlyHere`. They stay in
  Problems, where the reviewers' tests read them; reviewdoc writes each as
  `workspace: ONLY HERE: ...` and everything else as `workspace: not
  known: ...`, and its checker holds the row to that.
- **Doubt**: tags are local refs. A repository with old tags and more
  than MaxCommits commits between them and the remote tips gets "not
  known" for those tags whenever anything at all is local-only (the
  quick way out, every tip equal to a remote tip or HEAD, does not
  apply). A tag fetched from a remote and reachable from no remote
  branch is said as local-only: nothing here records where a tag came
  from.
- **Doubt**: amended or rebased-away commits are said as reflog-only; a
  session that amends often gets that line every time (over-promotion).
  With a base that is not a repository commit, the newest 1000 entries
  of each reflog are looked at, however old.
- **Doubt**: the walk is newest first by committer time with git's slack
  of five commits; clock skew can leave a pushed commit unflagged and
  said (over-report), as with Ahead. Reflog times are compared with the
  base's committer time: a base committed with a clock ahead hides the
  session's reflog entries.
- **Doubt**: reflogs other than HEAD's are not read (a deleted branch's
  reflog is deleted with it; refs/stash's is only counted), nor are
  ORIG_HEAD, MERGE_HEAD and the like. A worktree whose directory under
  worktrees/ lingers after the tree was deleted still counts.
- **Doubt**: Ahead past MaxCommits is still a number with AheadAtLeast
  ("at least N" in reviewdoc), from before R36; by "never a number
  past a bound" it should be "not known" too. Changing it changes
  reviewdoc's check, so it is left and said.

## Hint review of R36 (2026-11-20, stream B)

- **No upstream counts against every remote-tracking ref.** With no upstream (detached,
  none configured, or a local one), Ahead is the commits reachable from HEAD and from
  neither the base nor any remote-tracking ref (`remoteIDs`, peeled; a ref to a tree or blob
  names none). A branch made at a pushed commit is not "only here". Refs that cannot be
  read leave the count not known (a Problem), never a guess.
- **Intent-to-add is not staged.** An index entry with the intent-to-add extended flag
  (0x2000, `git add -N`) is tracked (`paths`) but holds no staged content and is not in
  `ents`: `staged` reads it as absent, as `git diff --cached` does.
- **Doubt:** with an upstream configured, Ahead still counts against that upstream alone;
  commits pushed to another remote branch are still "N commits ahead of" it, which is true
  of the upstream, and reviewdoc heads it NOT PUSHED.
- Review speed (2026-12-02, t3/speed-load): Gather was 720 of the 950 ms
  of a reload in this repository. The note blamed the tree hash, which is
  200 ms. The 720 ms was peeling all ~9,100 local refs (agents' worktree
  branches) and reading 393 worktrees' indexes against their HEAD trees,
  every load. GatherWith takes the workspace's gitobj.Memo: peeled refs,
  commits and trees by id. A reload reads only the objects it has not read
  before. Indexes are still parsed on every load: they are keyed by path,
  and stat data may not stand for content (R16).
- A save goes first (t3/speed-save): GatherAfterSave reads anew all that a
  save could change (the index, HEAD, uncommitted work against the refreshed
  change set). It takes the left work in other refs and worktrees from the
  last load's facts: their problems, replayed in order, OnlyHere ones as
  OnlyHere. Gather records what readLeftWork added (Facts.left) so that this
  is possible. The full load right behind the save reads it anew. Where the
  last gather dropped problems at MaxProblems, it returns nil and the caller
  gathers in full.
- `readInternals` (`internals.go`) and `Facts.Internals` (the snapshot-mtime
  hint naming `.git/hooks`, `.git/config`, `.git/info` files changed after
  `ChangeSet.BaseTaken`) were removed with the session snapshot store in
  R117 B (2026-12-06). Changes inside the repository's own `.git` are not
  shown (`notes/KNOWN-LIMITS.md`; to be narrowed in R117 B piece 3).

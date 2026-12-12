# review/gitobj decisions

- Guarded calls hand results back only by return (2026-11-21, fix-guard):
  `GuardValue[T](b, f func() (T, error))` replaced `(*Budget).Guard(func() error)`.
  On a give-up (ErrTimeout, ErrBudget, context) f keeps running; with the
  closure form, callers that read what f wrote after an error raced with it
  (wsfacts readObject, fence holdsGitNow, workspace readNow, and named
  results written from f). The closure form is gone so the mistake cannot be
  written. An abandoned result that is an io.Closer is closed when f ends
  (opened files and roots no longer leak). The done channel is unbuffered so
  a late result is never stranded in a buffer.
- Panics (rev-guard): GuardValue's code lives in guard.go. A panic in f is
  re-raised on the caller's goroutine as *GuardedPanic (so safego.Call/Run
  there sees it); a panic in an abandoned f is recovered and logged. A
  Closer returned with an error is closed and the zero value returned.
- GuardEach (2026-12-10, walk guard per directory): n small calls in one
  goroutine, for the workspace walk's file stats (one run per directory; a
  goroutine and hand-off per stat was 38% of a warm walk's CPU). The limit is
  per step, not per run: the caller's timer is re-armed from the running
  step's start, so a directory of 50,000 stats keeps the meaning of one
  stat's IOTimeout. Each step makes GuardValue's entry and hand-back checks
  (dead, budget, generation), so the results match a GuardValue per step.
- R63: an abandoned guarded call may keep charging the load's budget; the
  load then ends honestly as "budget used up" (rare: needs a stalled open).
- Review speed (2026-12-02, t3/speed-load): a lookup looks in the packs
  first, then for a loose object (git's order). Before, every read tried a
  loose open first, which almost always failed (an open in its own guarded
  goroutine). Either copy is verified against its id, so only the cost
  changes. Each pack's index tables (ids, CRCs, 32-bit offsets; at most
  64 MB, maxIndexTable) are read into memory once, when the store opens
  the pack, so a lookup does no pread per probe. A larger index is read per
  probe, as before.
- Memo (memo.go): facts derived from objects by id (a blob's size and
  SHA-256, a commit without its message, what a ref peels to, a parsed tree),
  kept across one workspace's loads. It is keyed by content, as R16 allows:
  an id names its bytes. A hit still asks Store.Has(id), so an object pruned
  or lost since reads as missing, as a cold load says. Has is as strong as
  what a cold read would first trip on: a loose object it can open, or a
  pack entry inside the pack file (before the next entry's offset), whose
  delta bases are there too (independent review: a cut pack and a
  pruned reference-delta base). Its answers are kept per store, so one
  load checks each entry once. wsfacts checks both the ref's object and
  what it peels to. Special case, named: an object whose bytes are damaged
  in place after a load read them keeps its remembered fact until the memo
  is dropped (a cold load would call it unreadable), and so does a middle
  tag of a tag chain removed alone. Bounded: 2^17 entries a map and 2^19 tree entries, emptied
  when full. About 3 MB in this repository (9,100 refs, 3,500 blobs).
- Pack re-list on miss (2026-12-03, gitobj-relist): git auto-maintenance can
  repack loose objects and delete the loose files mid-load. On a miss only
  (object in neither known packs nor loose), Store.Read and Store.Has re-list
  each supplier's pack/ directory under its mutex, compare the sorted .idx
  names against the cached names, and if changed open the new packs (retrying
  up to 3 times if a listed pack vanishes with fs.ErrNotExist mid-open, never
  marking a vanished pack corrupt), swap the list, and retry. Unchanged names
  return at once, bad packs included. Every Store in production lives for one
  load (changeset.Load/Refresh/BaseFile, wsfacts.Gather), so replaced packs
  stay open in supState.old until Store.Close (unlinked handles keep working on
  Unix for in-flight readers). No watcher, no per-read stat, no refcounting,
  and no cooldown.

# R109 design: write identity is (directory handle, name), as built

Claude, 2026-11-26 (design before code), rewritten 2026-11-27 to what was built after the
design review (Claude: 3 BIG, 9 SMALL). Replaces R108's
check-then-act (`ui/entrystore.go`) for documents on the local disk. Code: `view/filestore/dir.go`,
`dir_unix.go`, `local.go` (Read, Stat, Replace through an `At`); `view/saveidentity.go`,
`document.go`, `external.go`; `ui/entrystore.go`, `closemodal.go`, `workspace.go`.

## Handle table

`filestore.DirHandle`, one per directory per process, keyed by (sys, dev, ino) from `fstat`,
ref-counted; the descriptor is closed outside the table's lock (S8). `At{Dir, Base}` is a
document's identity. The handle comes from the same resolution as the read that opens the
document (`filestore.Bind`), so nothing can be swapped between the read and the hold. A
document holds one reference; every save, look, merge and reload takes its own for its whole
length (B1), so Close or a rebind never closes a descriptor a running operation uses, and its
number is never reused under it. A document whose folder did not exist at open has no identity
until its first save, which holds the folder it wrote in (a plain save makes no folder).

Budget (S4): at most half the soft open-file limit, clamped to 64..4096 (`dirBudget`); Go raises
the soft limit to the hard one at start, which is what it relies on. Past it the open fails
"too many folders open (N)" (the page said read-only; built as a refused open).

## Save (off the UI thread, inside R106's one save function)

1. `placeForSave`: `At.Where(path)`. Same: write through the handle. Otherwise refused, nothing
   written, the person asked (`SaveDiskChanged`, the document's `away`), and the refusal arms
   the answer.
2. Lock, look, temp, commit, sync, read back: `Local.Replace` with `At` in ctx uses the held
   descriptor and `Base` (no path resolved); the lock is on (dir, Base) as spelled at open.
3. After a completed write, `Where` again (step 7): not Same → not clean, asked, the message says
   the bytes went into the folder the tab opened. A swap after this check is caught by the next
   look (the window).

`Where`: the held directory's `fstat` fails → Gone (volume gone, B2(b)); the path resolves to
the same (dev, ino) and entry (case-folded where the volume folds) → Same; else Removed only when
the held directory is proved removed (B3): it lists zero bytes (`ReadDirent`), where a live one
lists at least "." and ".." (measured on APFS after a real `git checkout`; nlink stays 2 there);
else Moved. Any error resolving the path other than its absence is not Same (S8).

The answer (B2): the person's next cmd-S on that tab (not SaveAll, not the close modal) rebinds
to the path as it resolves then, making the folder if it is gone, and saves. Removed, and the
file at the path holds the buffer's bytes in two reads `settleRead` apart (S2): rebound and
clean without asking (R106's ghost). Moved and Gone never become clean without the answer.

## Looks

Through the handle (`placeForLook`). The path names another folder: a document with nothing
unsaved and nothing in doubt follows the path silently (S1), whatever an earlier look found; if
the path has no folder at all (a branch without it) the look goes by the path and finds the file
deleted (R39), and a later look rebinds when the folder is back. A document with unsaved text is
asked, not armed (the person has not seen it yet). Merge and reload read through the handle.

## Followers

A read's followers at any depth get its outcome (`ui/workspace.go`); `discard` settles them. A
save's followers wait on its ticket with R105's bound (R106, R97).

## Review items not taken, and why

- S3 (`Watch`, `RemoveLeftovers` through the handle): kept by path. A watch only wakes a look,
  and the look reads through the handle and compares; a leftover temp is removed by the name the
  store made it under.
- S5 (eject): not built. A held descriptor makes a plain eject fail while a document on that
  volume is open (Finder names the app and offers Force Eject; after it, Gone, asked, and the
  answer rebinds when the volume is back). Releasing handles on an unmount needs
  DiskArbitration's unmount-approval callback (cgo, host thread): known-open in R109.
- S6 (lock on the spelling listed at step 2): dropped with the re-spelling at commit; lock and
  commit use the one spelling held at open, so two documents never take two locks for one commit.
- SaveAll's 8-at-once cap: not built. A save's extra descriptors are its own and short-lived;
  the held folders are what the budget counts. Not measured under a SaveAll of hundreds.
- S7 (tab switch, "(old)" tab): not built, known-open (below).
- S9 (non-local stores): the check lives in `Local`; other stores ignore `At` and keep R108's
  path check in `ui/entrystore.go`.

## Known-open

- Reopening after the folder was replaced: the switch by spelled path finds the old tab, whose
  folder is gone, and does not open the new file (tabs, the comment Book, holds and bg are keyed
  by path). Saves never follow the unverified match. Review round 5's
  `…R108ReopenAfterParentDirReplacedWithNewDir` test is skipped (manager ruling).
- Eject (S5 above).
- A save into a folder that does not exist fails "no such file or directory" unless it is the
  answer to R109's prompt (pre-existing; a plain save makes no folder).

- Review round 7 (manager ruling 2026-11-27), each test skipped: a merge pending from before a
  refused save can mark clean through the old folder; a write between the ghost's check and the
  replace is overwritten by the R39 retry; the first save of a folder made after open has no
  post-write check; a middle follower's drop cancels a grandchild's read; two stores with
  different roots share a handle's root; a case-spelled file deleted in place reads as moved.
  Lines in R109. Fixed in that round: rebind racing Close, Reload keeping the armed answer,
  SaveDocs' unbounded disk look.

## Tests

`view/filestore/r109_dir_unix_test.go` (Gone, live-renamed is Moved, B1 at the store),
`view/r109_save_identity_test.go` (B1: the document's reference dropped mid-save while another
folder opens), `ui/r109_save_identity_test.go` (real `git checkout` dropping and recreating the
folder, renamed folder, B3 equal bytes not clean, ghost with equal bytes clean, a clean tab
following, a new folder's first save), review round 5 (`ui`, `embed` `zz_*_r108_*`).

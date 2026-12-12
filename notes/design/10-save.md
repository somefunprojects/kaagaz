# 10. Save: the state machine, its crash points and its races

> **Superseded in part:** R39 and R43 (2026-11-21) replaced the recovery design (kept copies, leftovers, killed-save recovery); some tests named here are gone (listed in a weakened-tests log of 2026-12-01).

Written 2026-11-19 by Claude (design author). Attacked the same day (attack 1), ruled in
RULINGS R15, revised and then built (`view/filestore`, `view/document.go`). This is the shape that
is built; where the first version differed, "Changes after attack 1" says so. Numbers are
**measured** on this machine (APFS, macOS 27.2, Go 1.26, M4 Pro) or marked **estimated**. Nothing
was tried on a volume that is not APFS (R10): those rows are proved over the fake file system only.

## Changes after attack 1

The attack broke seven promises, all in the parts that tried to help. What changed:

| # | Finding | Change that closes it, or the window that stays |
|---|---|---|
| B1 | A write that lands after the commit is absorbed into `seen` | The result returns hints only together with proof: after the directory sync the new file is read back through our descriptor, and only if it hashes to the new content, is still the inode under the name, and the two looks agree, is `Now` hashed. Otherwise `ChangedSince`, and the document reads the disk. The document also looks at the file after **every** save result. **Stays:** a write after the read-back that leaves size and times alone is seen by hash on the next poll for files up to 1 MiB, and by the next save (refused) above that |
| B2 | Displaced content merged against the wrong base, read while still changing | Nothing is merged, ever. `Result.Displaced` names the kept file without a hash. `Leftovers` reports it as busy until it has been at rest for `LeftoverAge` (3 s), then gives its hash. The user gets compare / take / discard; "take" is an ordinary edit, one undo away |
| B3 | `Already` answers "saved" for a commit never synced | `Already` syncs the file and the directory before it answers; `Durable` is false if either sync is not a full one |
| B4 | A deny-delete ACL leaves an undeletable clone per save | The clone's inherited ACL and flags are cleared through our descriptor when it must be removed (`fchflags`, `fchmod_extended`; **measured**: works), then it is unlinked. **Measured**: the ACL already refuses the rename of the clone to its "complete" name (`EACCES`), so such a file never reaches the commit. The save is refused with `ErrNeedsOverwrite` |
| B5 | A partial temporary file taken for a displaced version | Two names: `…-w` while written, `…-c` once complete and synced. A `-w` file is always our own text (or a clone of the old file); only a `-c` file can be what an exchange took out. And nothing is merged (B2) |
| B6 | `Leftovers` acts on files of a save that is still running | `Leftovers` runs under the per-file lock of its process; it neither deletes nor offers a file whose last change is younger than `LeftoverAge`, nor one that a running save holds locked (`flock`, looked at only by kaagaz). `ReadLeftover` and `RemoveLeftover` are conditional on the hash that was shown. `ENOENT` at the commit is followed by a look that says which name vanished |
| B7 | A mixture presented as a healthy file | There is no automatic in-place mode. A file that cannot be replaced is **refused**; the overwrite in place is an explicit, labelled action. Its recovery copy is matched by inode as well as by path, so the other hard link, a renamed file and a link put in its place all find it; the state directory's parents are synced when made. **Stays:** another state directory (another user, a remote kaagaz) does not see the copy |

Also changed: no in-place by volume rule (O1); no reserve, no claim-then-rename create, no per-file
setting (O3); the power-loss model is stated, not "every subset" (O4); the temporary file is bound
to our descriptor before the commit and the name is checked after it (W1); leftovers are looked for
beside a link that replaced the file; the look order on rename volumes is hash first, name last;
the overwrite restores only the set-id bits it cleared, never the whole mode (found by the
enumeration: the first code undid another program's chmod); the clone is made from the descriptor,
not from the name (found by the second review's directory race: a clone by name cloned a directory
that had just taken the file's place and left it behind after a refusal).

## 1. Promises

| # | Promise | How it is checked |
|---|---|---|
| S1 | **Bytes of another program are never destroyed by us**, whenever they arrive: they end under the name, or in a leftover that the result names. Exceptions are exactly W1-W5 (§2.5) | `TestEnumOtherProgram`: the set of (scenario, action, step) with a loss must **equal** the stated set |
| S2 | **Whole or nothing.** After a kill, or a power loss under the model of §4, the name holds entirely the old or entirely the new content, with the old attributes | `TestEnumCrash`; `TestRealKillBeforeEveryCall` |
| S2b | **The overwrite in place cannot promise S2** and says so in its name. Promised instead: a complete synced copy of the new text exists before the first byte changes; the next open finds it and says "damaged or changed since" | same, overwrite scenarios |
| S3 | **No step is undone.** One call touches the name. Nothing is renamed after it; the name is never unlinked; nothing is swapped back | trace check `noUndo` on every enumerated run |
| S4 | **What a commit took out unexpectedly is kept**, reported at once, and never merged | `Result.Displaced`; `TestRealDisplacedIsKeptAndReported`; document test |
| S5 | **A refusal changed nothing** under the name or its attributes, left nothing behind, and says why | `TestEnumErrors` |
| S6 | **Overwriting is conditional** on the hash the user was shown; there is no "any" | `Expect` has no wildcard; `TestOverwriteIsConditionalOnWhatWasShown` |
| S7 | **Leftovers are findable** by name, handled at the next open: deleted when provably redundant or, for a file that was still being written, when not provably the complete text; otherwise offered; never aged out | `nextOpen` in every enumerated run |
| S8 | **Attributes survive**: mode with set-id and sticky bits, owner, group, flags, xattrs, ACL, creation time, the entry's spelling, the symbolic link. What cannot be reproduced on a replacement refuses the save | reviewer test; `TestFakeModeThatCannotBeReproduced` |
| S9 | **Nothing blocks, nothing unreadable is read.** The kind is looked at before any open, every open is non-blocking and no-follow, and the kind is checked again on the descriptor | fake records any read of a non-file; reviewer FIFO test |
| S10 | **"Saved" with `Durable` survives power loss**, including a save answered `Already`. **Assumed, not known:** that `F_FULLFSYNC` on a directory persists a preceding rename or exchange on APFS, and that an exchange is all-or-nothing across power loss (Apple documents neither) | `TestEnumCrash` over the model of §4 |
| S11 | **A retry is recognised by content**: the name already holds the new content → `Already`, nothing written | crash enumeration saves again after every kill |
| S12 | **A disk change is shown** whether it lands before, during or after a save. Proof (hash) for files up to 1 MiB on every poll; above that, hints decide when to hash | reviewer test; `TestDiskChangeWhileOpen`; `TestSameSizeSameTimeChangeIsSeenWhileOpen` |

## 2. The state machine

### 2.0 What a volume can do (decided by `fstatfs`, never by trying)

| Volume | exchange | exclusive rename | clone | Commit |
|---|---|---|---|---|
| macOS, `apfs` | `renameatx_np(RENAME_SWAP)` | `RENAME_EXCL` | `fclonefileat(CLONE_ACL)` | exchange |
| Linux ext4, xfs, btrfs, tmpfs | `renameat2(RENAME_EXCHANGE)` | `RENAME_NOREPLACE` | none; xattrs copied by hand | exchange |
| everything else | never called | never called | never called | plain rename (W1). On macOS an ACL is not copied there (no way without cgo): stated loss |

A volume that is on the list and still refuses the call (`ENOTSUP`) gets the rename route for that
call, after one more hash.

### 2.1 Read

Resolve links by hand (`fstatat`, `readlinkat`, 32 hops, then `ELOOP`). Absent → empty, `Exists`
false. Not a regular file → `ErrNotRegular`, nothing opened. Else open (read, non-blocking,
no-follow), `fstat` must be the same regular file, read to the end between two looks that agree
(three tries, then `ErrTorn`).

### 2.2 Replace, when the name holds a regular file

In order; everything before the commit leaves the name untouched.

1. Resolve; open the directory `D`; the entry `b` in the directory's own spelling; capabilities.
2. Look (`fstatat`), open `F`, check it is that file, hash it through `F` → `cur`.
   `cur == new` → **Already**: sync `F`, sync `D`, answer. `cur != expect` → `ErrChanged`.
3. Writable? read-only volume, immutable flag, `faccessat` → `ErrReadOnly`. Never worked around.
4. Replaceable? more than one link, another owner, directory not writable → `ErrNeedsOverwrite`
   (or §2.4 if the caller passed `Overwrite`).
5. Temporary file `.dtsave-<name16>-<expect32>-<new32>-<rand8>-w` (101 bytes whatever the name).
   APFS: clone of the open file `F`, by descriptor, so what is cloned is the file that was hashed
   whatever the name holds by now; then look at the name and at the clone: if the name is no
   longer what was hashed, `ErrChanged` and the clone is removed. Bind: the clone is regular, has one name, its own inode
   and the target's creation time; open it; the descriptor is that inode. Elsewhere: create
   exclusively. Lock it (`flock`), for other kaagazs only.
6. Truncate, write, copy xattrs and flags (no clone), `fchown` group, `fchmod`; **verify** mode,
   owner, group, flags on the descriptor, else `ErrNeedsOverwrite`. Full sync.
7. Rename `…-w` → `…-c`; check that `…-c` is still our inode.
8. **Last look.** Rename volumes: hash through `F` again first. Then `fstatat` of the name and
   `fstat(F)` must both equal what they were (all fields; access time is not looked at). A
   difference → `ErrChanged`. Last point at which a cancelled context stops the save.
9. **COMMIT**: one call. Exchange, or plain rename.
10. Exchange only. What came out? If the name now holds our inode, and `…-c` is the very inode
    `F` (regular, one link, mode, owner, group, flags as before), and its bytes read through `F`
    between two agreeing looks still hash to `expect`: unlink it. **Anything else is kept under the
    `…-c` name and returned as `Displaced`.** Nothing is put back.
11. Full sync of `D` → `Durable`.
12. Read the new file back through our descriptor (B1). Return.

### 2.3 Create, when the name holds nothing

`expect` must be absent. Temporary file created exclusively (umask applies), written, synced,
renamed to `…-c`, bound. Look: the name must still be absent. Commit: exclusive rename; a file that
appeared is `ErrChanged`. Volumes without it: plain rename (W1c). Then 11-12.

### 2.4 Overwrite in place (only with `Options.Overwrite`, only when 4, 5, 6, 7 or 9 said "cannot be replaced")

1. Open the file for reading and writing; it must be the file that was hashed.
2. Recovery copy in the state directory: `.dtover-<inode16>-<path16>-<expect32>-<new32>-<rand8>-w`,
   written, synced, renamed to `…-o`, directory synced. The file is the raw new content, so `cp`
   recovers it without kaagaz. Any failure → `ErrNoRecovery`, nothing overwritten.
3. Last look, through the writing descriptor: hash equals `expect`; the name still is this inode;
   one more `fstat` immediately before the first write. Else the copy is removed and `ErrChanged`.
4. Write from offset 0, truncate, put back set-id bits that the write cleared (only those), sync.
5. Read back through the descriptor: must hash to `new`, else `ErrDamaged` with the copy kept.
   The name must still be this inode, else `ErrChanged` with the copy kept ("your text did not
   reach it"). Then remove the copy.

### 2.5 The residual windows, complete

Sizes are **measured** medians on this machine (`TestRealMeasureWindows`, 100 KiB file; see
`view/DECISIONS.md` for the table).

- **W1 (volumes without exchange).** From the last look at the name to the rename (one call
  boundary; a network round trip on a share) a change by another program is destroyed without
  notice: an in-place write, a rename-over, a link or FIFO put there, a mode change, a hard link.
  A write that leaves size and times alone is invisible from the moment the last hash has read
  past it. POSIX has no compare-and-rename: not closable there. **W1c:** the same for a create
  without exclusive rename. Two kaagazs saving at once hit W1 when one stops exactly there.
- **W2 (every rename-style save).** A program that opened the old file before the commit and
  writes through that descriptor after our proof (exchange volumes: after the look that follows the
  hash of what came out; rename volumes: after the last look) writes into a file that has no name
  any more. Includes a daemon appending to a file the user edits, and "truncate, then write later"
  on a file that was empty (the truncate changes nothing we could see). Undetectable.
- **W3 (overwrite in place).** From our last look to the end of our write, a write by another
  program into the file is overwritten: silently if it lands before our first byte; as a mixture
  that is reported (`ErrDamaged`, copy kept) if it lands between our writes. The route says "not
  crash-safe" before the user takes it.
- **W4 (exchange volumes).** An xattr or ACL change by another program between the last look and
  the exchange is dropped: the proof compares mode, owner, group and flags, not xattrs. A mode
  change in that gap is first kept (Displaced), and then deleted with the kept file once a listing
  finds its content redundant.
- **W5 (hostile).** A program that replaces our complete temporary file after it was bound and
  before the commit (three calls on an exchange volume) gets its file published under the name. The result says
  `ChangedSince`, the old file is kept as displaced, and nothing is written into the planted file.
  Replacing the temporary file at any earlier point is refused by the binding.

### 2.6 Leftovers: what the next open does

Looked for beside the file (and beside every link that led to it) by the hash of the entry's name,
and in the state directory by inode or path. Each is looked at (`fstatat`) before it is opened.

| Leftover | Condition | Class | Action |
|---|---|---|---|
| any | not a regular file | DisplacedOther | named; never opened, never deleted |
| any | changed less than `LeftoverAge` ago, or locked by a running save | Busy | not touched; looked at again |
| `-w`, `-c` | bytes equal what the name holds, or hash to the `expect` in its own name (the old version, which the user was shown), or an empty `-w` | redundant | deleted |
| `-w`, `-c` | bytes hash to the `new` in its name | UnsavedText | offered |
| `-w` | anything else: incomplete, or torn (a killed write can leave zeros after the text, a power loss anything; neither can be told from a prefix) | redundant: not text | deleted |
| `-c` | anything else | Displaced | offered |
| `.dtover-…-o` | name holds `new` | redundant | deleted |
| `.dtover-…-o` | name holds `expect` | UnsavedText (the overwrite never began) | offered |
| `.dtover-…-o` | name holds anything else | Damaged: "damaged or changed since" | offered |
| `.dtover-…-w` | | as `-w`: UnsavedText if it hashes to `new`, else not text | offered / deleted |
| `.dtover-…-o` | bytes do not hash to `new` (changed since it was named) | Partial | offered |

A redundant file that cannot be deleted is reported (Stuck), not hidden. **Stated:** leftovers live
beside the file, so `git add -A` commits one and `git clean` deletes one.

## 3. Attributes

| Subject | Rule |
|---|---|
| Mode, set-id, sticky | reproduced after the write (**measured**: a clone drops set-id bits, a write clears them); verified; a bit that cannot be set (set-group-id for a group the user is not in) refuses |
| Owner | a file of another owner is never replaced |
| Group | the clone takes the directory's group (**measured**); `fchown`; refusal refuses |
| xattrs, flags, ACL, creation time | carried by the clone (**measured**); by hand without clone (no ACL on macOS) |
| Entry spelling | the on-disk spelling is asked from the kernel (`F_GETPATH`) and used for every call |
| Hard links, unwritable directory, deny-delete ACL | refused; overwrite in place on request |
| Symbolic link | saved through it; a dangling link's target is created |
| Unreadable file (0200) | refused (`ErrUnreadable`): a change could not be noticed |

## 4. Durability and the power-loss model

Order: content → full sync of the temporary file → commit → full sync of the directory → read
back → "saved". The fake's model, which the crash enumeration checks against: **metadata operations
persist as a prefix, in call order, up to the last full sync of a directory; each file's content is
that of its last full sync, and a file changed since is torn.** A sync of a file does not persist
names. This is a model, wider than a journaling file system probably allows; what APFS really
does across power loss is not documented and was not tested (S10).

## 5. What the user sees (`view/document.go`)

The document holds `seen` (loaded or last saved, with hash), `disk` (last read, when different) and
"in flight". After every save result and every notification it looks at the file; the state follows.

| Situation | Strip | Offered |
|---|---|---|
| Saving / saved | `saving…` / `saved` | |
| Saved, sync not full | `saved (not confirmed on the device)` | |
| Saved by overwrite | `saved (in place, not crash-safe)` | |
| Refused: cannot be replaced | `SAVE FAILED: … cannot be replaced, only overwritten in place (why)` | `file.overwriteInPlace`, labelled NOT crash-safe |
| Refused: read-only, not a file, no space, no recovery copy | `SAVE FAILED: reason` | text and "modified" unchanged |
| File is not what was seen (found by poll, by a refused save, or after a save) | `CHANGED ON DISK` (`deleted`, `not saved`) | `file.saveOverwrite` = conditional on what was just read; `file.reload` |
| A save displaced a version | `SAVED OVER A CHANGE: the other version was kept as <path>` | `file.leftoverTake`, `file.leftoverDiscard` |
| Leftover at open | unsaved text / part of the text / DAMAGED OR CHANGED SINCE | same |
| Save outcome unknown (remote store) | `SAVE FAILED: … unknown`; then at the next read: it landed → saved; else as CHANGED ON DISK | |

No reload and no merge happens by itself, into a clean buffer either. Reload and take are the
human's transaction: one undo brings the previous text back.

## 6. Interfaces

`view/filestore/filestore.go` (`Store`, `Expect`, `Result`, `Leftover`, the typed refusals) and
`view/filestore/sys.go` (the seam under `Local`: 27 calls) are the statement. The wire request of
note 09 is `Replace(name, expect, new, content, options)`. A lost answer is `ErrUnknownOutcome`;
the client keeps the hash (R13).

## 7. Tests

| Test | What it enumerates |
|---|---|
| `TestEnumCrash` | a kill before every call of every scenario, and every power-loss state at that moment; then the next open; then saving again |
| `TestEnumOtherProgram` | 15 actions of another program × every call boundary × 7 scenarios; losses must equal W1-W5 |
| `TestEnumTwoSaves` | two kaagazs stepped against each other at every pair of boundaries |
| `TestEnumLeftoversDuringSave` | a second kaagaz listing leftovers at every boundary, with and without the age rule |
| `TestEnumErrors` | every call failing with EIO, ENOSPC, EPERM |
| `TestFakeGoldenTraces` | the call sequence of each scenario, pinned in `testdata/` |
| `TestReplayFakeAgainstAPFS` | 116 answers of the fake compared with the real kernel's |
| `TestRealKillBeforeEveryCall` | a process killed (by PID) before each call on real APFS |
| mutation run (`testdata/mutate.py`) | 38 deliberate defects; see DECISIONS for the survivors |

## 8. Rejected

Exchange then swap back; plain rename everywhere (W1 on APFS: a silently lost agent write per
5 × 10⁻⁴ commits per foreign write per second, **measured** by the attacker); automatic in place;
automatic merge of displaced content; resuming an interrupted overwrite; advisory locks against
other programs (ours is for other kaagazs only); trusting size, time or inode to skip a hash;
aging out leftovers; a fast unsynced save.

## 9. Unproven (attack here)

1. APFS across power loss (S10).
2. Linux: the calls were never run; only the logic over the fake with Linux capabilities.
3. `flock` and `LeftoverAge` rest on clocks and on local file systems; on a share both may lie.
4. The proof compares attributes it knows; xattr and ACL changes in the gap are W4.
5. Leftovers beside the file are exposed to `git`.
6. The compare view for a leftover is not built; the text is available (`LeftoverText`).

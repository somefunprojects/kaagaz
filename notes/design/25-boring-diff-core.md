# 25 — Boring Diff Core

## 1. Paint path vs. other editors

A plain editor diffs two texts and paints decorations. In kaagaz, every painted fact passes through smart layers before reaching `view`:

- **Lines & tint** (`view/editor.go:1112,1166`, `view/decor.go:96,123`, `view/window.go:435-546`): live windows (`ui/mbuf/mbuf.go:84-127`) and `Added` green wash/bars (`ui/codeview.go:234`) paint only per-item `Focuses(snap)` built in `ui/reviewcomp/project.go:2402-2573` from `changeset.Load` → `gounits.SplitWith` → `ledger` → `reviewdoc` → `merge3` carry → `checkBound` (`ui/reviewcomp/bind.go:30-80`). Copies lose tint; fixing red-without-green on `added-tint` took a 540-line `fileTint` sidecar (`ui/reviewcomp/tint.go`).
- **Line numbers & text** (`view/editor.go:1208-1221,1331`): live buffers show `i+1`; removed blocks show `−` (`view/window.go:538`). Whether text is live or an escaped `ownedCopy` (`review/reviewdoc/escape.go:65-130`) depends on `causesOf` (`Exact`/`Trail`, `EndsKept`, hidden-char/look-alike/UTF-8/CR rules at `ui/reviewcomp/project.go:2220-2286`), `Warm` (`project.go:2326`), `MaxFiles` (64), `sameEnding` (`bind.go:190`), `checkBound`, and `binaryOnly` (R81a).

**Other editors.** VS Code (`refs/microsoft_vscode/src/vs/editor/browser/widget/diffEditor/diffEditorViewModel.ts`, `components/diffEditorDecorations.ts`) diffs two `ITextModel`s into `IDocumentDiff` (`LineRangeMapping[]` + `innerChanges`) and derives decorations and view zones directly. CodeMirror Merge (`refs/codemirror_merge/src/chunk.ts`, `src/deco.ts`, `src/unified.ts`) maintains `Chunk[]` from `originalDoc` and `doc` (`Chunk.updateB`), paints viewport decorations/gutters in `decorateChunks`, and renders deletions via `DeletionWidget`. Neither puts AST units, signals, or live-vs-copy gates on paint.

## 2. Painted facts: today vs. smallest input

| Painted fact | Inputs today | Smallest input | Bugs since 2026-11-20 impossible with smallest input |
|---|---|---|---|
| Added / removed / context lines | `changeset.Load` (`gitobj`, R16/R22.5 double-read walk, `pairRenames`, `diffcore`), `gounits.SplitWith`, `ledger`, `reviewdoc` lanes/sections/`Hide`/`Kept`/`ghosts`, `bind` (`merge3`, `checkBound`, `MaxFiles`), `Warm` | Whole-file line diff of `(base text, buffer text)` per file (`ui/changediff.go:199-220`) | 6: red-without-green / stale focuses / lag (`496f82d31`, `629b64139`, `a300156e9`, `eddece94b`); `gitobj` stale packs under gc (`d1cbd5a3f`, `6345f24e9`); `wsfacts` 9,100-ref peel & memo/delta bugs (`62dcf6133`, `c1dfa3c3a`); split/sparse-index & ignore drift (`ffaf8667b`, `84e37bb70`); save-refresh drift (`28da41a15`); removals above line 1 / >64-file cap (`f56c3292`) |
| Tint and gutter mark | Per-item `Excerpt.Focuses` (`ui/mbuf/mbuf.go:108`), `RowBlock` from `Part.Old` (`mbuf.go:92`), `ShownBlanks`, `causesOf`, `ghost` reuse | Whole-file diff spans (`Added` bg + bar; `RowBlock` from deleted slices) | 4: missing green on edited/grown/lagged/cross-item lines (`496f82d31`, `629b64139`, `a300156e9`, `eddece94b`); copy fallback stripping tint on `\` or CRLF (`73753a905`, `43634edc4`); endings marked as blanks (`43634edc4`); merged-item 1.44M ticks (`d8619533a`/`4318e7024`) |
| Line numbers | Buffer `i+1` only when live (`view/editor.go:1331`); `CopyPlace` on copies (`ui/reviewcomp/project.go:2087`); `LiveLine` via nearest focus (`ui/reviewcomp/baseblock.go:146`) | Buffer line `i+1`; base line from diff hunk for removed rows | 2: review-vs-buffer line drift under unsaved edits (`4ae1a728c`); copy fallback dropping line numbers (`73753a905`, `43634edc4`) |
| Text itself (live vs. copy / binary) | Live buffer gated by `causesOf` (`Exact`/`Trail`, `EndsKept`, hidden/look-alike/UTF-8/CR rules), `Warm`, `MaxFiles`, `f.Disk` match, `sameEnding`, `checkBound`, `binaryOnly`, `Hide`/`Kept` | Live buffer for UTF-8 text (decor for odd runes/blanks); one summary row for binary/huge/deleted (`ui/changediff.go:180-186`) | 5: backslash turning 51/344 items into copies (`ccc09732f`, `73753a905`, `d0a469ea8`); CRLF/no-EOF copies (`43634edc4`, `f56c3292`); PNG hex dumps & single-side binary (`3d3d88dd5`, `2042df01b`, `347d0ded5`, `5d29e42fa`); pre-merge copy flash (`be7fcc2d`); `Warm`/copy stalls (`f90454153`) |

## 3. Moves toward a boring core (bugs prevented per concept removed)

1. **Whole-file `(base, buffer)` diff for tint, gutter marks, and removed rows** (like `ui/changediff.go`, `5614c6c44`), removing focus-derived paint, `fileTint`, `bind` paint carry, and `checkBound`'s paint gate (8 bugs / 4 concepts = 2.0). *Costs:* LF-normalized diffs hide EOL/BOM-only bytes under R81 unless badged (R81 read-back is already per-file on `a300156e9`); deleted files keep a read-only base view; 8k-line diff takes <5 ms off-UI (`ui/changediff.go:22`: 512 KiB in 9 ms) and drops per-item marker walks.
2. **Always-live UTF-8 buffers + decor for odd runes + one-row binary/huge summary**, removing `causesOf`, `Exact`/`Trail`, `ownedCopy`, `Warm`, `MaxFiles` (6 bugs / 4 concepts = 1.5). *Costs:* invalid UTF-8 and lone CR keep a read-only fallback for R81; odd-rune rendering moves to `view` decor; dropping `MaxFiles` needs viewport-driven buffer opens.
3. **`review/gitlist` + `git cat-file --batch-command`**, removing `review/gitobj`, double-read walk, `pairRenames`, snapshot store, index/ref parsers (6 bugs / 5 concepts = 1.2). *Costs:* drops R22.5 double-hash manifests (superseded by R104); git `-M` skips untracked renames and obeys `diff.renameLimit`; cuts ~720 ms ref-peeling + ~110 ms tree-hashing per load.

## 4. Reading git objects ourselves vs. asking git

R9 (2026-11-19) forbade asking git on the ledger path after three rounds leaked via filters, object-format swaps, and submodules under a hostile-agent threat bar; R16 and R22/R22.5 added SHA-256 tree manifests and double-read scan checks. Owning reader, walker, rename pairer, and index/ref parsers (~12k non-test lines across `review/gitobj`, `review/changeset`, `review/wsfacts`) incurred the table's pack/peel/index bugs, quadratic `pairRenames`, and ~920 ms per reload (review-speed measurements, 2026-12-02). Asking git via `git cat-file --batch` / `--batch-command` under R104's guards (`review/gitlist/run.go:49-50`, `blobs.go:56-306`) lets git resolve packs, repacks, alternates, multi-pack-indexes, and deltas, while narrowing the claim to R104's "as git reports it" and requiring git ≥ 2.36.

## R103 status

- **On `editor`:** Stage 0 landed (`4af5993e`, `f653336b`/`c2cb0cc43`, `63b32ce3`); Stage 1 landed (`cce9ad45`, `a2b2cb18`, `ui/gitlistpane.go:143`); Stage 2 only L1' landed (`fab66df2`/`205446927`, `ui/review.go:356-380`), L2' PARKED (`a19e0f4d1`); Stage 3 not started.
- **Still on the load path (all five):**
  1. Object reader: `review/gitobj` (`gitobj.go`, `dir.go`, `memo.go`) ← `changeset/base.go:63-170`, `repo.go:218`, `basefile.go:67-96`, `wsfacts/refs.go:409`, `ui/review.go:314,346`.
  2. Tree walk: `changeset/walk.go:308-945` ← `changeset/load.go:188,235`, `refresh.go`, `ui/review.go:326,344,346`.
  3. Snapshot store: `changeset/snapshot.go:61-172`, `basefile.go:112` ← `ui/loop.go:176`, `ui/review.go:344`, `ui/changediff.go:72`.
  4. Rename pairing: `changeset/rename.go:48` ← `changeset/load.go:629`.
  5. Index parsers: `gitobj/index.go:47-62`, `changeset/skipignored.go:416`, `wsfacts/index.go:120-165` ← `changeset/load.go`, `wsfacts/refs.go:62,80`, `ui/review.go:327,364`.
- **Why still there / blocker:** `ui/gitlistpane.go` is only a placeholder swapped out when `changeset.Load` finishes (`ui/review.go:346`). `ledger`, `gounits`, `reviewdoc`, `ui/changediff.go:74`, `ui/loop.go:176`, `embed/embed.go:1455`, and `remote/server/review.go:116` still require `changeset`/`wsfacts`. Deletion waits on Stage 2 feeding diffs from `gitlist` + `cat-file`, retiring `TakeSnapshot`/`BaseFile`, and passing R103's four big fixtures.
- **`cat-file --batch` under R104:** Already built in `review/gitlist/blobs.go:56-306` (`Lister.Blob`: long-lived `git cat-file --batch-command`, `info` size check before `contents`, R104 guards in `run.go:49-50,94-136`) beside `cat-file --batch-check` (`attrs.go:225,417`). Zero production callers today.

---

## Plan: Stage 2

### (1) Why L2' was parked — and whether that still holds

The parked branch `stage2-l2-twice` (`a19e0f4d1`) and its handover notes show both sides. **Gain:** blind re-runs cut first rows from 3,809→679 ms (`kaagaz-owner`), 2,616→569 ms (`genproto-regen`), and 25,641→1,392 ms (`genproto-apiv2`), and CPU 24–34%. **Cost:** L2' layered `changeset.Options.Lazy`, `KindPending`, `reviewdoc.Lazy`, `Session.Prepare/Install`, and `ui/reviewlazy.go` (+3,040/−225 production lines) on top of `changeset.Load` without deleting it. Eleven rounds found 32 BIGs in mid-load state (folds, marks, copy/rename pairs, fallbacks); even after Round 14 (`ca0b40bcc`) refused all state changes while loading, fresh round 9 (`acc0ee10`) found 2 lazy-only BIGs (single-pass load clearing `lazyLoading` before end-build; hidden-review fallback unrefused), and `genproto-apiv2` fell back with 0 patches applied. That reason **still holds** for incremental `reviewdoc` mutation over `changeset.Load`, and **does not hold** for a boring-core Stage 2 painting directly from `(gitlist blob, buffer)` with the smart layer swapped in whole once.

### (2) The smallest Stage 2

- **Base text:** For each `gitlist.Row` (`review/gitlist/gitlist.go:184-207`, already carrying `Path`, `OldPath`, `Status`, `Score`, `OldMode`, `NewMode`, `BaseID`), read raw base bytes off the UI thread via `Lister.Blob(ctx, row.BaseID, max)` (`review/gitlist/blobs.go:56,127`) — one long-lived `git cat-file --batch-command` process per workspace under R104's guards (`review/gitlist/run.go:49-50,94-136`: no shell, hard timeout, `-c core.fsmonitor=false`, `--no-optional-locks`, `--no-replace-objects`, `-c protocol.allow=never`, `GIT_NO_LAZY_FETCH=1`).
- **Working text:** Read from the open `view.Document` buffer snapshot (`doc.Buf.Snapshot().Text()`, or disk off-UI if unopened), mirroring `ui/changediff.go:104,199-220` (`5614c6c44`).
- **Whole-file diff paints:** Run one `changeset.DiffText` (`ui/changediff.go:204`, with Myers fallback past cost cap per the boring-first advice of 2026-11-26) on `(base, buffer)`. Paint added wash/bars (`view/decor.go:96,123`) and removed `view.RowBlock`s (`view/window.go:435,539`) strictly from that diff.
- **Smart layer boundary:** `gounits` and `reviewdoc` (sections, lanes, tags, call order) only group and label; they never decide tint, removed rows, or live-vs-copy.

### (3) `changeset.Load` fields the smart layer still needs

- `FileChange.OldPath`, `NewPath`, `Status`, `Similarity`, `Old.Mode`, `New.Mode` (`review/reviewdoc/item.go:400-404`, `review/gounits/gounits.go:218-219`): **yes** — already on `gitlist.Row` (`review/gitlist/gitlist.go:188-207`).
- `FileChange.Old`/`New` (`Data`, `Size`, `Sum`), `Content`, `Precision` (`review/gounits/gounits.go:190-243`, `review/reviewdoc/base.go:12-35`, `item.go:118-127,465`): **yes** — directly from `cat-file` blob + buffer/disk bytes (`changeset.KindOf`, SHA-256, `diffcore.Precision`).
- `FileChange.Changes` (`KindHunk`/`EOL`/`BOM`/`Add`/`Delete`/`Rename`/`Mode`/`Replace`, `Hunks`, `Old`/`New`, `OldOID`/`NewOID`) and `Units` (`review/ledger/ledger.go:71-106`, `review/reviewdoc/item.go:412`, `coverage.go:55-74`): **yes** — computed from the two texts + whole-file `diffcore.Diff` + `gounits.SplitWith`.
- `ChangeSet.Dir`, `Base`/`Target` (`Rev.Spec`, `ID`, `Tree`), `Warnings` (`review/reviewdoc/build.go:399-401`, `item.go:280-285`): **yes** — `Lister.Top`, `resolveBase` (`review/gitlist/list.go:303`), `gitlist.Result.Notes` (`review/gitlist/gitlist.go:298`); mark `Scope` already falls back from `Base.Manifest` to `Base.Tree` (`item.go:282-283`).
- `Ignored`, `IgnoredAsOf`, `LocalRulesChanged` (`review/reviewdoc/build.go:461-462`): **no** — needs one bounded git/exclude check or simplified R107 count.
- `Torn`, `Unclaimed`, `Manifests()`, `wsfacts.Facts` (`review/reviewdoc/build.go:92,399-401`, `careless.go:253`): **no (retire / Stage 3)** — `Torn`/`Manifests` are R22-only (amended by R104); `Facts.Tracked` is already on `gitlist.Row.Status`; ahead/left-work move to Stage 3.

### (4) Deletion order (one landing each; bar = the four big fixtures)

Bar: `bun-restructure`, `bun-zig2rust`, `genproto-regen`, `genproto-apiv2` (`scripts/bigrepo-fixtures:11-18`, plus `kaagaz-owner`) meeting R103's <1 s first rows, <50 ms UI callbacks, <500 MB heap (boring-first advice, 2026-11-26).

1. **Rename pairing** (`review/changeset/rename.go:48`, `review/changeset/load.go:629`): swap to `gitlist`'s `-M` pairs; zero downstream schema change.
2. **Snapshot store** (`review/changeset/snapshot.go:61-172`, `review/changeset/basefile.go:112`, `ui/loop.go:176`, `ui/review.go:344`, `ui/changediff.go:72`): switch standalone base to git (`write-tree`/HEAD under R104).
3. **Tree walk** (`review/changeset/walk.go:308-945`, `load.go:188,235`, `refresh.go`, `skipignored.go`): feed `reviewdoc` per-file from `gitlist.List` + `Lister.Blob` + buffer/disk at `ui/review.go:326-346`, `embed/embed.go:1455`, `remote/server/review.go:116`.
4. **Index parsers** (`review/gitobj/index.go:47-62`, `changeset/skipignored.go:416`, `review/wsfacts/index.go:120-165`, `review/wsfacts/refs.go:62,80`): delete once `walk.go` and `wsfacts` worktree-index scans leave the load path.
5. **Object reader** (`review/gitobj/*`, `review/changeset/base.go:63-170`, `review/changeset/basefile.go:26-106`, `review/changeset/repo.go`): migrate `ui/changediff.go:74` (`BaseFile`) and ref resolution to `gitlist`, then delete `review/gitobj`.

### (5) Effect on the review-speed measurements of 2026-12-02

- **Set a (repo — open 1,095 ms, reload 954 ms, save 952 ms, CPU 3.3 s; lines 17–19):** Deleting `wsfacts.Gather`'s peel of ~9,100 local refs and 393 worktree indexes removes **~720 ms** (lines 40–43) on cold open as well as reload (ending `gitobj.Memo` from `62dcf6133`). Deleting `walker.hashFile`'s double read of ~3,500 files removes **~110 ms** per reload/save (line 44, most of the 315 ms left after `62dcf6133`, line 67). Reading only visible/changed base blobs via `Lister.Blob` removes the remaining **~90 ms** base-blob scan (line 45).
- **Set c (8k-line file, 799 items — scroll p95 57 ms, typed key 10.9 ms UI; lines 21–24):** Painting diff marks from one file diff removes `laneTicks` → `itemTicksAt` → `Excerpt.Focuses` → `Snapshot.Marker` (97% of the 10.9 ms keystroke, lines 48–49); comment scroll jank (`ui.marksOf` 74% of 57 ms, lines 46–47) still needs revision caching separately.

### (6) Fallback during transition (two readers, with an end date)

While Stage 2 paints from `gitlist` blobs + live buffers, `changeset.Load` keeps feeding the smart layer until deletion landing #3/#5 retires it (end date: all four big fixtures pass on `gitlist`-fed `reviewdoc`). **Disagreements:** (a) git skips `assume-unchanged`/`skip-worktree`/clean-filtered matches that `changeset`'s disk walk includes (`Row.Converts`, `review/gitlist/gitlist.go:234`); (b) agent edits or `git switch` between the two reads skew file lists or `HEAD`; (c) git `-M` vs. `pairRenames` pick different rename pairs; (d) `gitobj` stale packs mark a file `Unreadable` (`d1cbd5a3f`) that `cat-file` reads cleanly. **Keeping paint right:** pin both readers to one resolved base commit OID (`resolveBase`, `review/gitlist/list.go:303`); paint strictly from `(Lister.Blob(BaseID), liveBuffer)` regardless of smart-layer hunks, lanes, or errors; for a smart-layer path absent from `gitlist`, resolve `<pinnedBase>:<path>` or draw no marks and queue a reload; for a `gitlist` file absent or `Unreadable` in `changeset`, render one boring whole-file diff row.

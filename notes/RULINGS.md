# RULINGS

Design decisions a later reader could dispute. Newest first. Each: decision, reason, rejected.
"Front" (or "lead") = the session that talks to Piyush; "manager" = the build-loop manager agent.
ESCALATE marks what changes a promise in ARCHITECTURE.md and waits for Piyush.

## 2026-12-17

- A tag needs three greens: the full tier on the cut commit (a red counts as green only if it is named and its package passes whole, in full mode, alone), a daily self-test pass no older than a day (the full tier never runs scripts/scans), and check fast in the public tree (front, 2026-12-17). Reason: the first was practice with no text anywhere, and a nightly PASS was about to be read as covering the tools' own tests.
- A warning for a file that is not on the screen never costs a word the editor already shows, and its name tells it from every open file, not only from those in its own strip (front, 2026-12-17; t3/conflict-away-2). Reason: the piece as first landed named the file on the screen and dropped the current file's other warnings.
- R124's "as a click does" holds after any stop: an open starts gopls unless the host stopped it, it was stopped for its memory, or the lookups died on an internal error (front, 2026-12-17; t3/open-after-crash). The gate lists what an open must not start, so a new status starts by default. At the cap an open may take a slot as a click does: a slot is a repository's, not a worktree's.

## 2026-12-15

### R124. A person's own open of a Go file starts gopls (Piyush, 2026-12-15, via the front: "yea let's start gopls np"; the second form of the parked t3/open-starts-gopls, to be built as its own piece) [in force] {lookup}
When the person opens a Go file in the window (their own act: quick open, a result row, a tab press, back and forward, the tab shown after a close, a cmd-click landing), the editor starts gopls for that worktree, as a click does, so hover can answer about a second later. Not on an agent's or a host's open through kgz or embed (a host's Show, `kgz open`, session restore), and not on hover: a hover rest never starts gopls (the hover card, when built, only tells). The large-worktree no-walk refusal stays as it is. A host sees a gopls process appear after a person's open (to-host line with the piece). Reason: hover is silent in a fresh session until the first lookup (KNOWN-LIMITS, Hover on rest), and the owner wants it to speak. Rejected: starting on a hover rest (the parked "a rest may start gopls": a rest let into a click's start path, 7 BIG); starting on every open, agents' and hosts' included. Amends the standing rule that only a lookup starts gopls.
Scope (front, 2026-12-15, after the piece's first cross-family round; his to overturn): an open is a person's act that opens a Go file in a tab (a click in the tree or a result, the open keys, a jump that opens). A close that reveals a Go tab and a focus change between panes are not opens: they start nothing, and the next open or lookup starts gopls as before. This withdraws "the tab shown after a close" from the list above.
The acts (front, 2026-12-15, after the piece's third round and from the owner's seat: a restored session opens his tabs with no act and the first thing he does is press one; his to overturn): the acts are: quick open, the breadcrumb's row, a result entered, a definition or follow that lands in another file, reopen, and a pointer press on a Go file's tab. Back/forward and keys that show a tab already open are not opens. This replaces the list of acts above; the editor tells at the act, never from showing a tab.
The acts, reworded (front, 12-15 evening: the earlier 'in another file' was the front's wording and is withdrawn): a definition or a follow the person runs is an act wherever it lands; the owner asked for gopls running when he works in Go, and a follow he runs inside a Go file is his act in a Go file. A host running definition, follow, references, implementations, reopen or a result's enter (CmdMbEnter) through the command path acts for the person.

## 2026-12-13

- A wheel no longer closes the right-click menu: any wheel while it is open is taken and does nothing, nothing scrolls (front, 2026-12-13; withdraws "the wheel" from the closing events of the menu ruling of 2026-11-24; map in ui/DECISIONS.md, "What closes an open menu"). Reason: a trackpad's right-click is a two-finger click whose small scrolls closed the menu it had just opened.
- No piece puts a word on the status strip at a shared point until the piece names who owns the word and how it is told from another's; a piece that decides by the strip's text is refused at the brief (front, 2026-12-13). Reason: three pieces failed review on 2026-12-13 for this one cause (t3/late-by-use twice, t3/walk-cancel-said). Rejected: mending each by a narrower text match.
- A brief that rests on what an outside program does says whether that was run (front, 2026-12-13). Reason: t3/ignored-not-marked was built on a belief about gopls that nobody had run and that was false. Rejected: reading the other program's source as proof.
- A pushed branch is never deleted to be pushed again; a bad push is mended by a new commit or a new branch name ending -2 (front, 2026-12-13; the rule's home is notes/AGENT-HOUSE-RULES.md, "Who may push"). Reason: a builder deleted and re-pushed its remote branch after a bad commit on 2026-12-13; a reader on the other machine may already hold the old one.
- A walked Go file later gitignored keeps making cmd-click walk first: slow and never wrong stays; neither sized cure is taken (front, 2026-12-13; NEXT "PARKED `t3/ignored-not-marked`"). Reason: they answer from older bytes in a case where editor is right.
- A late open of the file already in front is told to the host as shown, not as in the background; the outcome lives on the Opening, with no strip word (front, 2026-12-13; t3/kept-not-background, in review). Reason: before, the host was told the file was in the background and kgz printed a key (ctrl-alt-shift-O) that then did nothing. Rejected: a strip word for it. Note words: "not moved to line N: screen in use". For that case embed's Event.Lines is what was asked and the wire's ViewInfo.Lines is where the view is.
- Hover, the order and the contract (front, 2026-12-13; replaces the same morning's order send, start, popup with send, popup, start, and changes what the send carries). A hover request carries the tab's content hash (the sha256 of the disk bytes the clean tab last read) and the service refuses "not the text shown" when the snapshot it is about to ask on does not hold that hash for the file: with no walk on the as-is leg, and after the walk and before any send on the second leg. A request with no hash is refused. The name check is withdrawn. Run 2026-12-13: a clean tab's seen hash equals the sha256 of the disk bytes and the walk's hash at open, after a save and after a reload, for LF, a byte-order mark, CRLF and no final newline. Lands: A, the hash and the send, headless (est 96, stop 120); B, the popup; then the piece by which a rest may start gopls (ruled the same day: only when no slot needs freeing, only in a focused window, only for a walked Go file, one start in flight; never asks another repository's gopls to stop). Rejected: the popup first on the as-is path: after ordinary use it is silent in every file until a cmd-click (run on real gopls), and that does not ship as a hover. Not named to the owner as "hover" until A and B are on editor.
- The hover popup's duties (front, 2026-12-13; they bind the popup's brief): passive: it never takes the keys or the pointer; one resettable timer that posts once when the pointer has been still for the rest time (500 ms), cancelled on every close (the frame clock is not used: a pointer move with no button asks no client frame); file pane only; one ask in flight; at the rest it takes the identifier under the pointer by the resolver cmd-hover uses, only in code (not in comments, strings or keywords), only for a clean tab, the column moved to disk bytes as cmd-click's diskCol does, and the tab's seen hash; before it paints it resolves the same key again after layout (the same tab, the same revision, the pointer still on the same identifier, no scroll since) and checks that the tab is still clean and its seen hash is still the request's; it closes on any input, on a scroll, and when the window loses the focus; other popups, the menu and the close prompt win; the box is clamped to the pane's body, at most 6 lines above the row, silent near the pane's top, never over tabs or breadcrumbs; no text, nothing shown. First cut to be sized again before its brief.

## 2026-12-12

### R123. Tab marks are one setting, off by default, the same in every code view (Piyush, 2026-12-12, via the front: "The tab markers arent consistent in the diffs. If you wanted to keep them, keep them everywhere, if you didnt, dont keep then anywhere. Maybe setting that people can use."; landed as t3/tab-marks-setting, editor ad0ccc288; amends R48 point 2) [in force] {review}
One setting, "tab marks", off by default. Off: no tab is drawn as a mark in any code view (the review pane, file tabs, results, tours, Open Old Version, the pinned header row). On: every tab is drawn the same way in all of them. There is no third state and no switch per view. A host sets it with embed.Options.TabMarks; a person flips it with the command "Toggle Tab Marks" (view.toggleTabMarks, no key), which says "Tab marks on" or "Tab marks off" and leaves an open find, search, quick-open or comment box open. Untouched: a tab inside a span that is drawn visibly because its blanks are the change keeps its arrow when the setting is off, so "off" means no marks on ordinary tabs; trailing blanks; the review document's escapes; `kgz review text` and the wire. A Sleep and wake starts again from the host's option.
Reason: before this only the review pane drew tab marks, so the same line looked different in a diff and in its file.
Rejected: marks on everywhere by default (the owner asked for consistency, and most code has no reason to show them); a switch per view (that is the inconsistency again).

## 2026-12-11

### R122. Discard all belongs to the close request (close model notes/design/2026-12-10-close-model.md with the front's narrowings 1-3, 2026-12-10; landed as close piece 1, editor 021a9a9a0, 2026-12-11; amends R95) [in force] {close}
The close prompt's Discard all drops exactly the files the prompt named, at the revision the person saw, in the answer's delivery: it stops their saves and reads no file. The close then counts a dropped file still at that revision as no obstacle, whatever runs on it, and drops its text only after the gate shut. A later edit to a named file, or a file turning unsaved since, makes the prompt ask again with every file's text kept. A hung save or hung read on a dropped file no longer holds a quit, tab or host close. Host DiscardAll, `kgz discard-all` and CloseDiscard are unchanged (R95's forced paths). Reason: a Discard all that reloaded each file could be refused by its own reload, stay up on a hung disk, or say a false "unsaved" (H13 seeds 68, 117, 251). Rejected: making the close wait on the discard's reload (t3/close-own-discard, parked after three rounds).

### R121. A tick reaches a folded file's items; the only refusal left is unsaved edits (front, 2026-12-11; amends R114, withdraws fold cache ruling (C) of 2026-12-08) [in force] {review}
With no unsaved edits in range, a section, file or head tick ticks every item in range, folded files included (folded now, opened from a fold since the load, in a hidden section, past MaxFiles), and the strip says only how many. The item key on an item of a folded file ticks it. The one refusal left is unsaved edits: an item whose lines drifted, or an item of a folded file whose open tab differs from the load (changedFolded), counted "N unsaved skipped" ("Unsaved changes — save to tick" for one). Gone: "N folded, not checked" in the strip, the header and its narrow forms, and "1 folded, not checked". Accepted: a file changed on disk since the load and not yet reloaded, with no tab to say so, is ticked on the loaded bytes, and comes back unticked at the reload. Withdrawn: R114's "a folded file is simply not ticked", for ticks; fold cache ruling (C) of 2026-12-08 (notes/NEXT.md, "the folded-items cache never grants a tick"): the cache still refuses and never grants, but a folded item no longer waits to be compared.
Reason: the owner folds files as he reads, then ticks the section; he saw "0 ticked, 10 folded, not checked", and after opening the folds the tick was still refused (the open stamp lasts until the next load). To him a tick is "collapse and don't show me" (R115). A tick on loaded bytes that lapses at the reload is safe and self-correcting, and he reads after agents finish.
Rejected: keeping the refusal for files opened from a fold until a reload (his second press was that case).

### R120. Off the default branch the base is the nearest merge base among the candidates, and the header names its ref and age (front, 2026-12-11, after the owner's review against a months-stale origin/main; amends R25a; his to overturn) [in force] {review}

The owner's review of a feature branch showed thousands of changes: R25a took the FIRST candidate that resolved (origin/HEAD's target, origin/main, origin/master, main, master), his origin/main was months stale, and the header said "merge base with main" with no age. Now (one function, `gitlist.ResolveBase`): off the default branch, among those same candidates the base is the merge base that descends from all the others; when they have diverged, the first in today's order, as before. The header (and kgz review text's first line) names the ref as it is ("merge base with origin/main", never stripped) and, when the base commit is over two weeks old, its age ("· 4 months old"), for merge-base, host-given and HEAD bases; a session-start pin shows no age. A base the host gives (Options.Base) is never changed by the rule; the editor never fetches and writes no ref. Cost: up to three more git calls a load (one exact cat-file lookup, merge-base --all, a naming call with three or more candidates); kubernetes 60 to 100 ms. Unchanged: the session-start rule on the default branch, unborn, shallow, no common history.
Reason: a stale remote copy must not make every main commit the branch's, and the person must see at a glance which base and how old.
Rejected: fetching on his behalf; writing a ref; a fork's other remote as a candidate (not now; a line); a branch cut from a release branch is still based on its fork point from main (as before; a line).

## 2026-12-10

### R119. The review's working side is git's listing plus one read per path; kaagaz's own tree walk is gone (front, 2026-12-10; replaces R22 points 1 and 3) [in force] {review}
R22 point 1 promised that the review's truth is a content comparison of two file trees with the working side a manifest from kaagaz's own walk and no git in that path. Since R104 and R117 B 3b git's listing chooses which working-tree paths are compared, and kaagaz reads each once and compares by full SHA-256 against the base manifest; with 3c the walk's code is deleted. R22 points 4 and 5 stay. R22 point 3 (each .git hashed whole as one unit) is replaced by R117's nested-repository row: a nested repository is shown as 'not examined' and keeps the review not done. What was lost with the walk is listed in KNOWN-LIMITS under [rare] (a first load during non-atomic writes; a garbled index; an unreadable tracked file; missing objects), each with what the person sees and the way out. Reason: two ways to list the tree disagreed, and the walk's remaining promises had no production caller after 3b.

## 2026-12-04

### R118. A review list leaves the index alone and takes no lock; trees in a sparse-index repository may be written as git status writes them (the front, 2026-12-04, on review/gitlist's index-lock fix) [in force] {review}

The promise (review/gitlist, gitlist.go and DECISIONS.md, word for word): "a list never creates, writes or replaces the index, index.lock or sharedindex files, and takes no lock an agent's git could collide with; in a sparse-index repository git may add or freshen tree objects under .git/objects, as its own status does." Every List and Tracked runs git on a fresh copy of the index (GIT_INDEX_FILE, the real index's mtime kept); while files are stat-dirty a list re-hashes them (~480 ms on 3.9k files), accepted. Reason: Apple git's `git diff` writes .git/index under index.lock despite --no-optional-locks, and an agent's `git commit` in that window failed. Known: git itself sets a sharedindex file's mtime to now whenever it reads a split index (plain `git ls-files` does too); its name, inode and bytes stay. Rejected: a temp object folder per call (GIT_OBJECT_DIRECTORY with the real one as alternate): git still freshened the repository's trees through the alternate, and it cost ~30-45 ms a list on bun; a kept index copy between lists (its key lied after a filter retry or a config change).

## 2026-12-03

### R117. Stage 2 goes as the boring core: paint from one whole-file diff of git's base blob and the buffer; the smart layer only groups and labels (Piyush, 2026-12-03: "if we just ask git for the diff and then did our magic on top, might be more stable?"; via the lead, on notes/design/25-boring-diff-core.md; carries out R103 Stage 2, unparks it) [in force] {review}

In this order, each its own landing. A: for every file the review shows, the added wash and bars and the removed row blocks come from one whole-file line diff of (Lister.Blob(BaseID), buffer text), the diff file tabs' change marks use; the smart layer's focuses no longer decide tint, bars or removed rows. Two readers meanwhile (note 25, plan (6)): one pinned base OID for both; paint never waits on or trusts changeset's hunks. Promise: a line that differs from the base is painted as added and a line the base had as removed, in the frame the file's text is first shown, whatever the smart layer thinks; the nine missing-green tests pass with the per-item tint path deleted, not patched. An EOL-only or BOM-only change is badged on the file's header (R81 holds for text bytes through that badge and the read-back). Fallback: if a whole-file diff per shown file costs frames on the 8k-line fixture, files are diffed as they scroll into view and the item head says "loading…" until its diff lands; never untinted code. B: deletions in note 25's order (rename pairing, snapshot store, tree walk, index parsers, object reader), the four big fixtures the bar for each; the two-readers period ends when the tree walk's deletion lands, on a date the manager gives after A lands. C: always-live buffers (copy forms kept only for invalid UTF-8 and lone CR) after B's tree walk, not before. Requires git 2.36 or newer, said in the notes to hosts, with R104's one plain line below it. Reason: two days of plain-display bugs (red without green, a backslash making a copy, stale packs, refs peeled per load) came from smart inputs on the paint path. Rejected: patching the per-item tint path (the fileTint sidecar); the gitobj stale-pack fix (cancelled; its repack test kept as a fixture for A).

Deleted files (front, 2026-12-04, on R117 B copies): a deleted file is ONE review item: one heading (the path, "deleted"), one tick, its removed text under the one cut rule (first 10 rows + "⋯ N more removed lines", openable). An agent-order stop on base lines inside it lands and highlights, opening the cut run if needed; a tick made on a per-declaration item of a deleted file before this is dropped, not carried. A moved or renamed file is not deleted.

### R25a. Default base is the merge base with the default branch, recomputed at each load (Piyush, 2026-12-03, via the lead; amends R25) [amended by R120] {review}

His words: "base commit, last common commit with the main branch by default I think?". Base-selection order (one function, `gitlist.ResolveBase`): `Options.Base` / standalone `-base` (host, unchanged byte for byte) > merge base with the default branch (`refs/remotes/origin/HEAD` local symref, else `origin/main`, `origin/master`, local `main`, `master`) when `HEAD` is not on the default branch or the branch has an upstream (`@{upstream}`) > `HEAD` at session start (in-memory pre-R25a pin, 0 new stored fields, used only when on the default branch with no upstream; lost on reopen as before). No `HEAD~1` anywhere. Computed via `git merge-base` through `review/gitlist`'s guarded runner (R104) off the UI thread and recomputed at each load (retrying once if the resolved commit was pruned before load). The review header names the base and how it was chosen (including when the review is empty, while keeping R77's one-line `"No changes yet."`): `base <id> · merge base with <branch>`, `base <id> · session start`, `base <id> · HEAD, no default branch`, `base <id> · HEAD, no common history with <branch>`, or `base <id> · Shallow clone: merge base unknown, base is HEAD` (shallow clones detected via `--is-shallow-repository`, never called "no common history"). When the base moves between loads (or across reopen, carrying from the most recent scope in `marks.json` via `Mark.At` with 0 new stored fields), the review reloads against the new base, says once `"Base moved to <id> (<how>)"`, carries marks whose Content, Old and New digests all match (reopening items whose base or new side changed, and carrying unmarks back to source scopes when digests match), re-attaches or detaches base comments on every move (even while hidden; `CmdSend` refuses any `Orphaned`, `Unchecked`, unloaded, or stale-scope base draft), and file-tab change marks follow at reload. The `"Base commit <id> is gone from the repository"` notice (in pane, review text, and `reviewTextEarly`) with `"Use HEAD as base"` stays only for an unreachable host-supplied base.
Reason: on a feature branch (or default branch with upstream), reviewing against the merge base shows what the branch changes as a pull request does and follows rebases and fetches; on a local default branch with no remote/upstream, keeping the session-start pin avoids an empty review after the agent commits. Rejected: `HEAD~1`, pinning `HEAD` everywhere, or hiding base-move effects while the review pane is hidden.

## 2026-12-02

### R81a. Binary files in orbit: the last section, one row, bytes not shown (Piyush, 2026-12-02, via the lead; amends R81's sub-question ruling (b), condition (1)) [in force] {review}

His words: "send png/binary to orbit as well", as R114 did for generated files. Promise: binary files never sit among code in the review and never cost him scrolling. The review's sections are code, tests, generated, binary. For a binary side (one rule, Excerpt.BinarySide: the change set calls the change binary, and that side binary on its own, changeset.KindOf; a symlink's target never is), the pane does not reproduce the bytes: it shows one row of facts, its status (added, modified, removed), "binary", its size (old → new when modified), its mode for an added or removed file and a mode change in plain form ("mode 100644 → 100755"), and "bytes not shown". The name=value fact line (mode, blob ids) and the hex dump are gone from the pane. R81 (b)(1)'s every-changed-byte promise stands unchanged for text, including invisible and control characters, CRLF, no final newline and mode changes; the read-back property test asserts the binary row's facts instead of its bytes. A file text on one side and binary on the other shows its text side as text and its binary side as the row. The "hidden or unusual characters" words never fire on a binary side (an added binary side still promotes as much under its own name, R14). No hex tab or unfold for now. As built: a binary state may only promote (R14), so a file binary now stays where its path puts it when it was text or over HugeBytes, never read (one NUL turns a script binary; "text file became binary" on its head), and is code when it is code by name, old or new, or by first bytes, even in a generated path (manager's ruling, 2026-12-02: a Go file, a path a path rule suspects such as CI, build, manifests, schemas, agent instructions, or bytes starting "#!"); one binary before and text now is code; a binary truncated to nothing stays binary; a binary in a generated path is binary (no byte of it is shown, and the generated section is text to unfold); content over HugeBytes is never read, so it is not known to be binary and stays where its path puts it, one "cannot be marked" line; the call order (alt-F6) skips binary items. The document's own text (Item.Lines) still has every byte, and `kgz review text` still says a binary side in one line with its size (R107).
Reason: the hex dump of a PNG ran for screens among the code. Rejected: a hex tab or unfold now.

## 2026-12-01

### R116. Caret-based code folding in file tabs (Piyush, asked three times by 2026-12-02: "caret based code folding"; via the lead, 2026-12-02) [in force] {view}

In a file tab, a caret in the gutter on the first line of each top-level Go declaration that spans more than one line folds it to that line and opens it again. The fold hides whole lines; line numbers stay the document's; nothing he does can leave the caret, a selection end, a find hit, a jump target or a comment he is taken to inside lines he cannot see. A folded head shows that lines are hidden (an ellipsis mark and the count). Mechanism: notes/design/24-hidden-ranges.md, rules 1, 2, 3 and 5 as written; rules 4 and 6 may take the simple form (revealing or resetting opens the fold). The row tree's fold depth is the set: no new stored state. Windowed (review) editors, table cells and the review List take no folds. Ranges: top-level declarations from internal/godecl only, no second parse. Commands "Fold", "Unfold", "Fold All", "Unfold All"; a gutter caret click does the same. Fallback named: any edit by anyone, or a tree reset, opens every fold.
Reason: folding, table typing-in-grid, R114 start-folded and the pinned header all lean on hidden rows, never designed until note 24. Rejected: a second hidden-set beside the tree; folding without the mechanism (none honest).

### R115. A tick is a tick: review "seen" removed (Piyush, 2026-12-01, via the lead; amends R55, R69a, R81) [in force] {review}

His words: "I use tick more as a visual aid of 'collapse and dont show me'." A tick is stored with a content hash per side and lapses when the text changes; every tick folds its item (R69a's fold now applies to every tick; unfolding by hand is not undone); a changed item un-ticks and comes back open. Removed: the paint record and receipt check, the Unread flag on marks, "marked, not read" with its glyph and count, the jump-to-unread key (`review.showUnread`, cmd-alt-E), R55(1)'s reviewed/unread split, and R81's "marks count as not read while the check fails" (the one warning line stays; Done stays false). An item with unsaved edits is not ticked ("Unsaved changes — save to tick"; a bulk tick skips and counts it). Old marks stores (v1, v2) load; an unread mark becomes a plain tick. `kgz review text` shows ticked or "changed since tick". Untouched: the comment-side check (view.SeenAsIs, R84/R93). No stored state added. A host keymap that still binds `review.showUnread` fails New (unknown id); in the 2026-12-01 note to hosts.
Reason: the owner uses a tick as a fold, not as a claim of reading; the paint record was a large risky part (RISK row 8) guarding a promise he does not need. Rejected: keeping "seen" beside the tick.

### R114. The review in sections; generated and very large files start folded; every file folds from its header (Piyush, 2026-12-01, via the lead; reopens R81's "no grouping" for sections only) [amended by R121] {review}

From a first full day of use: "the review tab needs some love. The test files and generated files dont go to bottom or have a section. I hit one where generated file was 8k+ lines and i kept scrolling up to get to the actual things. Maybe sticky header of file names that lets one collapse file with the caret on the left, similar to how the diffs can collapse?"
The review is ordered in sections: code, tests, generated, each under a plain section row; order inside a section as before. Generated files are no longer lifted by rank: the "DO NOT EDIT" and lock-file scores do not place an item above hand-written code (a hand-edited generated file may get a word on its header, not a rank). `kgz review text` follows the same order. Generated and very large files start folded, their header showing name and +N -M; a folded file is simply not ticked. Every file folds and opens from a caret at the left of its header (press and key); a file split across lanes folds as one. No new stored state. The current file's name shows in the tab's top bar; a pinned header band waits until he has used the rest and the question of review "seen" is settled.
Reason: the rank put an 8k-line generated file at the top of the review (generated reasons scored into the Decisions lane). Rejected: a pinned band now (it interacts with seen marks and hit tests).

### R113. In one pane, one strip of every tab; review is a tab (lead, 2026-12-01; Piyush's to overturn) [in force] {tabs}

From his "Didn't we talk a bunch about how review will also be a tab?". In a one-pane layout, one tab strip lists every open tab of both sides (files, Review, Results), shown whenever there are two or more tabs in total. A press switches the pane. This reverses R82's "a narrow review hides tabs". cmd-shift-[ and ] walk the merged order in one pane. Two visible sides: unchanged. As built: the review does not count toward the two while it is not the tab shown, so a lone file keeps its row (R82) and its header's Review cap stands for the review; the empty state's placeholder is never a tab.

## 2026-11-27

### R111. One owner per StateDir per process; Done closes in one place (lead, after three Gemini review rounds on the StateDir hand-over) [in force] {close}

One `stateOwner` per StateDir for the process (embed/owner.go), outliving editors: it holds `lock`, an `os.Root` of the folder, the comments journal's one descriptor, and one serial queue for every write into StateDir and New's reads. Editors hold tickets. Promises, as built: (1) Done is bounded and waits on no host code; (2) after Done a New on the same StateDir owns it at once, without waiting for the old editor; (3) per file (session.json, comments.jsonl, marks.json, lock) nothing of an older editor lands after anything a newer one wrote or read, and no write is started after Done; (4) Err names what may not be kept, "maybe kept" for a write past its last look at Done, and never names what was kept; (5) a panic in Close's work still lets go of StateDir and the Book, and Err names it (R100). The marks writer is the file's, not fenced (a change queued before Done is written for the next editor), but it writes through the owner's folder handle. Done is closed in one place, Close's waiter, after every completion step (sealAndSay, the marks' and the box's fate, releaseBook, letGoState, the panic recorded); `TestDoneHasOneCloseSite` fails on a second close site. Known-open: StateDir deleted and made again at the same path while an editor lives (TestZZNeon8PathStoreBeforeDirExistsClobbersOwnerRemadeFolder, TestZZNeon8OldEditorReadsRemadeFolderSessionAndMarks are skipped); the host must not remove the state folder while an editor on it is alive. Residual: on a disk stuck in the kernel the newer editor says its state is not kept yet and reads it when the disk answers (a stuck call cannot be cancelled). Reason: a flag at each write site did not converge (nine groups of sites, five goroutines, three packages; each round found the next), and Done closing at several sites let it close before Err was decided. Rejected: per-site `ownWrite` flags; fencing the marks writer (it drops marks at every slow swap).

### R110. cmd-Z undoes on the first press, always (Piyush: "if its complicated, we could do 1 press too"; lead) [in force] {undo}

cmd-Z undoes on the first press, always, in every pane. The view then scrolls to the change and highlights what the undo changed (JetBrains style, R52). No show-first step, no paint-proof checks, no "changed since shown" hold. Redo the same. Undo still never spans files. Comments still ride undo, redo and line moves. The highlight covers only what the undo touched: for an undone line break, a mark at the join, not the neighbouring line (Piyush made a new line, pressed cmd-Z, and the whole line above went red, which read as "this line will be deleted"). Replaces R94 and R60, R60a–e. Reason: the show-first machinery cost many review rounds and the owner prefers one press. Rejected: keeping show-first outside the main editor.

## 2026-11-26

The usual Claude lead returned after two days in which a Gemini lead stood in. An audit of that stretch and Piyush's first embed in a host application (the host froze) produced these. Rulings the stand-in lead made are listed in that audit, not here.

### R109. Save identity: a document writes through the folder it opened, never a path; replaces R108's wording (lead, 2026-11-26, after Gemini round 5 broke R108's check-then-act; built by Claude; reviewed by Gemini, round 7; no more rounds on identity after its landing) [in force] {save}
The promise, no stronger: on a checkout nobody is swapping underneath the editor in the same instant, a save never writes the wrong file and nothing hangs; git switches, rm -r + recreate, renames and case renames are covered by tests (`ui/r109_save_identity_test.go`, `view/r109_save_identity_test.go`, `view/filestore/r109_dir_unix_test.go`).
How: a document's write identity is (a handle on its parent directory taken at open, its base name); all save I/O goes through the handle. Handles are shared per directory and ref-counted; every save, look and read holds its own reference, and nothing holds one after Close. Budget: half the soft open-file limit, 64 to 4096 folders; past it the open is refused, "too many folders open". Before a save is reported done the held directory is compared with what the path names now; if they differ the document is not clean and the person is asked (R106's ghost case), unless the folder was removed and the file at the path already holds the buffer's bytes (read twice). A refused save never marks clean. The answer is the person's next cmd-S on that tab: it writes to the path as it resolves then, making the folder if it is gone; SaveAll and the close modal refuse again; a reload retires the answer and takes the path's file. A tab with nothing unsaved follows the path silently. Every disk look in a save path is bounded (R105). Switching to a tab by its spelled path stays instant and is re-resolved after; no save is routed by that match. Design: notes/design/r109-save-identity.md; reviews: a design review and Gemini round 7 (`zz_neon7_r109_*`).
Amendment, rule W (lead, 2026-12-03, the save-looks fallback; built by Claude): "a document with no base writes only by an exclusive create; anything at the path asks". A save writes bytes to a path only if that path is still the file the document last read its text from or wrote (its base: set by an open, a reload's commit, a landed save and the person's answer, and otherwise only by a read through the held folder that becomes the whole buffer; only a read that found a file gives one, and the answer and the ghost-equal case move it only when their write lands), checked under d.mu and again by the store under its lock. The exclusive create is one kernel call (renamex_np RENAME_EXCL, renameat2 RENAME_NOREPLACE), never a look and a rename; a link at the path counts as something there and is not followed; folders the create makes are made by mkdirat and opened without following a link; every answer to the away question is a create only if nothing is at the path, and anything there asks again, never written over (the cut, lead 2026-12-03); no answer writes over a file that exists (an exception for a file a reopen read was dropped in the final round, the lead 2026-12-04); a look that finds the held folder removed (never merely moved) reopens the folder by path with O_NOFOLLOW on every component (a link anywhere: no reopen, asked), and base moves to the file there only in the d.mu section where its merge commits with no clash (the lead, 2026-12-03); a reopen merge that clashes commits nothing; the save asks until reload (the lead, 2026-12-04); a read through a link at the name never sets base; a store that cannot promise it (filestore.ExclusiveCreator) asks.
Amendment, the clash answer (front, 2026-12-04, part 3 of the save follow-ups, option B; built by Gemini Neon, reviewed by Claude Fable 5.2 and Claude Opus 5.5): a reopened tab whose folder came back with a clashing file may answer "Overwrite" (beside Reload and Save As), only after a read of that file succeeded and its folder entry and content hash were recorded with the question. "Overwrite replaces only the bytes that were at the path when you were asked; anything else there asks again": the write goes through Replace with that entry and hash; nothing new at the store. Accepted: another file with the same bytes renamed in between is overwritten (Local keeps that file's mode, group, xattrs and flags, and refuses one with other hard links or another owner). This reverses the 12-03 cut ("no answer writes over a file that exists") for this one question only.
Known-open, each with the test that shows it (skipped, manager rulings 2026-11-26 and 27):
- Race windows. (1) A merge pending from before a refused save reads the old folder and can mark the document clean when that file holds the buffer's bytes: `TestZZNeon7R109RefusedSaveWithPendingMergeMarksClean`. (2) A write by another tool between the ghost's equal-bytes check and the replace is overwritten by R39's retry without asking: `TestZZNeon7R109GhostRaceOverwritesDifferentFileWithoutPrompt`. (3) The first save of a file whose folder appeared after open has no post-write check, so a folder swapped during that save is not caught: `TestZZNeon7R109FirstSaveOfNewFolderSkipsPostWriteCheck`. (4) A swap after the final check is caught only by the next look, about a second later: no test. (5) Reopening a file after its folder was replaced shows the old tab, not the new file (tabs, the comment Book, holds and bg are keyed by path): `TestZZNeon5R108ReopenAfterParentDirReplacedWithNewDir`. All need another program acting in the same moment, or (5) a reopen right after a replace.
- Follower cancel: in a chain of three opens of one file, dropping the middle one can cancel the read the last still wants; that open fails and can be asked again: `TestZZNeon7R109TwoLevelFollowerChainDropsGrandchildWhenMiddleDrops`.
- filestore SMALLs: two stores with different roots share one folder handle and its root, so the wider one's saves are refused there (no such pair in the app today): `TestZZNeon7R109SharedDirHandleCrossRootRefusesValidPath`; a file opened by another case spelling and then deleted in its unchanged folder reads as moved, so the person is asked instead of told "deleted" (wording only): `TestZZNeon7R109CaseFoldedDeletedFileInSameDirReportsMoved`.
- Also: a plain eject fails while a document on that volume is open (Finder offers Force Eject; then asked, and the answer rebinds when the volume is back); releasing handles needs DiskArbitration's unmount-approval callback, not built. Stores other than the local disk have no handle and keep R108's path check.

### R108. A document's identity is its resolved real path; the promise is two sentences (lead, after four review rounds on links and re-cased names) [replaced by R109] {tabs}
A document is identified by the directory entry its path resolves to (symlinks resolved, spelling folded as that volume folds case and Unicode), resolved off the UI thread at open and again at save; never by inode. Tabs and in-flight opens are keyed only by the resolved entry; a resolve that does not settle is a plain error. Hard links are two documents; an edit saved in one reaches the other as an outside change (R39). Promised: (A) the editor never writes to a file other than the entry the document was opened from as it resolves at the moment of the save: if that changed, the save is refused with the reason and the text stays in the buffer; (B) nothing hangs. NOT promised: one document per file at every instant while links are retargeted or names re-cased under an open editor; between two looks at the disk there may briefly be two documents, and the editor says so when it next looks. Withdrawn: the lead's "hard links are one document" (it caused three BIGs). As built (asked of the lead): switching to a file open in a tab by its name stays instant, and that name is resolved again at once (a different entry then opens as its own document; A holds at save regardless); a request is filed under its spelling only while it resolves, then by its entry. A is enforced in ui (the document's store refuses a write whose path no longer lands in the entry) until R106's save record carries it.

### R107. The review lists what a person would review: ignored paths as a count, old or large untracked folders as one row (lead; Piyush hit rows for every ignored and leftover file) [in force] {review}
Ignored paths get no row and no text each: at most one line with the folder, its rule and its counts, "as of HH:MM"; nothing inside is hashed, diffed or read. If the local ignore rules (`.git/info/exclude`, `core.excludesFile`) changed after the base, that line says so. An untracked folder is one openable row, "dir/ (N files, not added to git)", when it holds more than 50 files or nothing in it was modified after the review's base ("unchanged since the base"); a small folder with newer files stays as ordinary rows (an agent's new package). A directory with its own `.git` is one row and is never walked. Rows show no content hashes or internal ids. In the text form a binary file is one line with its size, never a dump. A tracked file under an ignored folder keeps its row, as git shows it. The 50 is a guess in one named constant. True on editor: ignored paths as one line (with the local-rules note), the nested-repository row. Not yet true on editor: untracked folders as one row and no hashes in rows (the next job); binary files as one line in the text (the review-text streaming landing).

### R106. A save has one identity, its ticket (front, after the stale-save class was found in three review rounds) [in force] {save}
Every save carries a ticket (a per-document generation). Everything the document remembers about a save (that it is being written, that its outcome is unknown, the hash it would land, a queued cmd-S, a retry) lives in one record keyed by that ticket; nothing recognises a save by hash alone. One function makes a save visible on disk and goes ahead only if its ticket is current. Discard, Undiscard, a newer save, a reload from disk, close and typing after a discard retire older tickets. A retired save is never reported as saved and never silently kept: if its write reaches the disk anyway (the operating system already held it) that is an outside change and the editor asks (R39), every time. Such bytes (a ghost) are recognised by the retired ticket's record (its ticket, store and file), never by a loose hash, in one check, in the merge (the one place a change is brought in without the person), which runs after the general rule: the disk holding exactly the buffer's text makes the document clean, nothing asked or claimed. The check only ever turns a silent merge into a question: discarded text is never merged back silently. A record stands for one landing: once it has been asked about and its store call has answered, the same bytes written later are someone else's (front's ruling (ii), 2026-11-26). A document that takes in a ghost's bytes whole (reopened after a dropping close, or a discard whose reload finds the save already on disk) says plainly that the file was last written by a save the person discarded or replaced. (a) Sub-point (front, 2026-11-27): any reload that brings in a ghost save's bytes shows that note, even when that save was already asked about; being asked once does not make its bytes the person's. Not yet true on editor. Residual: the ghost book lasts for the process; after a restart such a file opens as the file, unsaid. A save's own timeout leaves it in doubt with its ticket alive (never "saved" until seen); Cancel of a close changes no save. Guard: a go/types test fails if anything reaches Store.Replace except through that function. Reason: a map by a Fable reviewer found 63 places that remember a save and 2 that identified it by ticket (notes/experiments/save-identity-map-2026-11-26.md). If a further round finds the class again, the feature producing it (Undiscard, or saves of unknown outcome staying alive) is cut. Landed on editor 2026-11-26 (17b8bd0d; carried onto the close gate by R109, f6c335f4; checked 2026-12-07). Not confirmed landed: sub-point (a) above, its own "Not yet true on editor" (2026-11-27) is left as written.

### R105. Close, Sleep, SaveAll, DiscardAll and CloseDiscard wait for in-flight input (lead) [in force] {close}
They wait, bounded and never on a lock the host thread may be needed for (R101), then decide; a host never sees a transient "busy" and needs no retry loop. Past the bound they return the exported ErrInputStuck. No exported embed method returns an unexported sentinel error. Reason: Close returned an unexported "input busy" error while Open's focus event was being handled; a host could not recognise it.

### R104. The review may run the git binary, with guards; "proved complete" wording withdrawn (lead; amends R22 and R61; Piyush: the environment it runs in is not hostile, everyday fixes land before hostile-territory ones) [in force] {review}
Every call runs off the UI thread, without a shell, with a hard timeout and `-c core.fsmonitor=false --no-ext-diff --no-textconv`; git's patch text is never used. The coverage claim becomes "as git reports it"; where a filter driver is configured the review says so in one line. Standalone's base also comes from git. The "proved complete, hostile-proof" wording is withdrawn wherever it appears. git missing, too old or failing: one plain line, no review, the rest of the editor unaffected. Rejected: keeping our own walker beside git (two truths, and the cost stays).

### R103. Boring-first review, the design (lead, on the manager's ADVICE; carries out R99) [in force] {review}
Git supplies the file list, stats, renames and blob ids; our own diff runs on one file's raw bytes when that file is first shown (keeps R84's byte-exact anchoring); smart layers arrive in background slices, visible files first. Stages: 0, a mark rebuilds that file only and the store write leaves the UI thread; 1, git's list at once, grouping and generated-by-name, an untracked folder as one row; 2, diffs for shown files; 3, the smart layers. Each stage its own landing; our object reader, tree walk, snapshot store, rename pairing and index parsers are deleted in a final landing after the four big fixtures pass on the new path. Existing reviewed marks reset once at the switch and the review says so. Promise per stage: rows within about a second on the 1.57M-line fixture; no UI callback over 50 ms; "show me X" as fast as with the review closed; under 500 MB unless big files are opened. Baseline (first rows 430 s, one mark 412 s on the UI thread, 8 GB on that fixture before today). Also in R100: a panic in a service shared by all editors (gopls client, git reads) marks that service dead and every editor keeps running.

### R102. No frame and no host-thread call touches the disk or grows with the number of changed files (lead) [in force] {host}

Not yet true on editor (audit manager, 2026-11-26): `Editor.New` still reads HEAD, the remote head and StateDir (lock, session, marks) on the caller (embed/DECISIONS.md, Doubt).
Path canon is computed once per path off the UI thread and carried with the item; the review lands in bounded slices; Editor.Open's canon is off the host thread; a guard test counts filesystem calls in the test rigs' frames and fails on any. Reason: Piyush's freeze, reproduced: open a file, scroll, press nothing; the embed's hidden review landed and one frame held the host 1.0 s at 125 changed files, 3.6 s at 500, 13 s at 2000 (Lstat and ReadDir of every ancestor per file, uncached, part of it added by the "massive diff" fix f9045415). Named exceptions until the state-writer job lands: marks.json and the comment journal's fsync (about 8 ms) are written on the UI thread; "the Book changes only after the write lands" is kept. A hidden review does no work in the embed either; a comment draft is never refused for that (send loads what it needs itself).

### R101. No call out while holding an editor lock (lead) [in force] {host}
The editor never calls the platform, Gio, Fyne or a host callback while holding e.mu or any other editor lock, and nothing that runs on the view goroutine in answer takes a lock a caller may hold. Shape: copy under the lock, unlock, call. Guarded by a static scan and a run-time checker. (Its narrowing for e.create, 2026-11-26, ended when mailbox landing #1 deleted e.create, 2026-11-27: no exception.) Reason: a deadlock cycle found by reading (Blur / SetHidden / zero SetFrame under e.mu, AppKit waiting on the view goroutine, whose focus event locks e.mu). Not yet seen on a real display.

### R100. A panic never ends the host process (lead) [in force] {host}
Every goroutine in embed, embed/fyne, the view goroutine and client jobs runs under one recover wrapper; a test fails on a new bare `go`. A panic in the editor's own code is reported once with its stack, the editor goes to a stopped state and exported methods return ErrStopped; unsaved buffers stay reachable for SaveAll where possible. A panic in the HOST's callback (OnEvent, OnCloseOutcome) is reported once and the editor keeps running. Store/Deliver panics come back as that call's error. Nil or zero options to New return an error. Linux edits were type-checked only.

### R99. The review does the boring thing first and fast, the smart things after (Piyush: "Could we do the boring thing initially fast and then start our smart things?") [in force] {review}
Boring = what a file name and plain git give: the file list, stats, renames, Code / Tests / Docs grouping, generated-by-name; shown at once, computed off the UI thread, nothing computed for files nobody looks at. Smart = what needs file content or our own history (seen marks, moved code, mention scans, comment anchors, scrollbar marks): later, in the background, visible files first, allowed to be late or absent without the review being wrong. Opening a file ("show me X") never waits for review work. Diffs to plan for: 10k to 30k lines often, 100k+ sometimes, generated code, mass renames. Every review feature is sorted by what it needs: name only, git's numbers, file content, our history.

### R98. Between the close check and the shut, nothing changes a buffer or writes a file (lead; part of R95) [in force] {close}

Landed on editor 2026-11-26 (17b8bd0d, `internal/closegate`; the audit manager's note of the same day, that the gate was on branch t3/save-in-flight-close-gate and frame jobs were not behind it, is out of date; checked 2026-12-07). Every frame job, embed job and apply passes the one gate (embed/client.go).
Every frame job, language-server answer, disk merge, agent edit and timer result arriving after Close/Sleep made its "nothing unsaved" check is dropped whole, through one gate. A multi-file change (rename, replace across files) is all or nothing against the gate. Reason: a gopls rename answer landing in that window left a.go's edits dropped and b.go renamed on disk.

### R97. A save in flight is unsaved until its outcome is known (lead; amends R73(1), part of R95) [in force] {close}
Quit, Close, Sleep and tab close wait for the outcome and say "saving …"; a failed save cancels the close and lists the file with the reason in the same modal; a log line is never enough. A hung save keeps the editor open with an explicit Discard; forced CloseDiscard still closes. Reason: cmd-S then cmd-Q with a failing save closed the window with the text gone.

## 2026-11-24, written late (made on the 24th, written into this file on the 26th)

### R96. Opens (lead, on the simpler-opens ADVICE) [in force] {tabs}
One read per path. Every file asked for becomes a tab, in the order asked. It is shown on landing unless something newer is on screen; a late file never yanks the view. The order-of-opens scheduler and cmd/dtreview are retired.

### R95. Closing with unsaved edits is the conventional modal; Close never saves on its own (Piyush: "ask me with one modal to save all discard all cancel … Allow [host]/cli to force") [amended by R122] {close}
One modal drawn by the editor in its own pane, standalone and embedded alike, naming the files: Save all / Discard all / Cancel; it takes all input. The host asks for it with a request call and gets the outcome in a callback. Plain Close and Sleep refuse with ErrUnsaved and never save on their own. Forced: SaveAll(ctx), DiscardAll, CloseDiscard; for the agent `kgz save-all` and `kgz discard-all`; a forced discard leaves one line. Replaces every earlier per-path close rule (R85b and the close parts of R73). Reason: four reviewers broke the per-path logic in 12 ways.

### R94. Undo shows, then undoes (Piyush: "simpler sounds good so yes") [replaced by R110] {undo}
cmd-Z first shows the change it would undo; cmd-Z again undoes it. If he did anything or the file changed in between, it shows again and says "changed since shown: press again to undo anyway". The shown change is held in place against others' edits. Replaces the fine-grained undo checks, which failed review repeatedly. Comments ride undo, redo and line moves (ghosts per end, cap 1024).

### R93. A comment acts only on what the latest frame showed whole (lead; replaces R90(2)) [in force] {comments}
cmd-K and "+" act only if the latest frame showed all of the selection exactly as it is now; otherwise they refuse and say so. No flag for "his own" versus "placed" selection. A selection taller than the screen refuses. Reason: R90(2)'s finer rule failed four review rounds.

### Smaller rulings of the 24th (lead)
- One Book per editor: a second New on a Book in use refuses with ErrBookInUse.
- Back/forward never reads from disk: closed files are skipped with a line; cmd-shift-T reopens.
- An open at line N into a file with unsaved edits uses the buffer's line N and says so.
- A held key is one physical-key record, modifiers ignored. (Dropped as unbuildable on macOS: "a held cmd-W never closes a tab that appeared mid-hold".)
- Replace: enter replaces once the match's start was painted and its line is unchanged.
- R39(1) amended: cmd-S pressed while a disk change is being brought in writes the merged text.
- cmd-A is the person's own selection (cmd-K acts on it, subject to R93).
- The same notes file live in two editors is not supported (Piyush: "probably not"); the host opens one notes editor not tied to projects.
- scripts/check.quarantine names skipped tests; it is empty and stays empty unless the lead says otherwise.

## 2026-11-24

After Piyush's first hands-on try ("I'm starting to like it"). His rulings are marked (Piyush); the rest are the lead's, made on managers' ADVICE without his answer, and are his to overturn.

### R92. One writer lands at a time: scripts/land (lead) [in force] {process}
A branch reaches `editor` only through `scripts/land` (rebase, check, fast-forward under the machine-wide check lock). Reason: with five managers, a check that ended after `editor` moved was lost three times each by two managers; hand-given "merge slots" stalled everyone else. `scripts/check fast` runs one at a time for the same reason (timing tests failed whenever two checks overlapped), with the 27 wall-clock tests in a serial phase (scripts/check.serial). Rejected: per-manager slots; longer timeouts.

### R91. Input methods: the editor keeps the platform's picture and ends what cannot survive (lead; design in notes/design/18-ime-sync.md) [in force] {input}
The editor tells the platform its text and selection only at the end of a frame with no composition open. An agent edit touching the composed text, a reload, the view dropping it, or a refused update cancels the composition, nothing of it lands, one line says so. An agent edit elsewhere lets it continue. The person's own press, undo, or move to another tab or box keeps the marked text as typed. A late commit for an ended composition lands nowhere. Reason: three BIGs of one class (text typed into the code from the comment box, breaking R84) and a class fix that reopened. Rejected: cancelling on every agent edit (a streaming agent would never let a word finish).

### R90. Comments and what was seen, widened (lead; amends R84) [part 2 replaced by R93] {comments}
(1) The person's own edits count as seen in every view of the file; only edits that are not theirs make a view's lines "changed since painted". (2) A selection placed by a jump, a command or the host must have every column painted before cmd-K acts; jumps reveal columns as well as lines; a placed selection taller than the screen refuses ("select the part you mean"). The person's own typed or dragged selection counts as seen. cmd-K with no selection comments on the caret's line and quotes all of it. (3) A draft is never cut or dropped silently: one limit (64 KiB) refused at typing and paste time; close keeps it or reports it. (4) Move line refuses when the moved lines or the line jumped over carry a comment or draft; a real "move" in the text layer (comments travel, undo restores) is a sized follow-up for Piyush to choose.

### R89. Host: state folder, sleep, gopls limits (lead, from what a host needs) [in force] {host}
Options.StateDir keeps tabs (both sides, orientation, share), caret and scroll, comments and review marks; empty means memory only; a damaged file never stops the editor opening. Base stays HEAD in embed. Sleep = Close + New on the StateDir and refuses, naming the files, while edits are unsaved. gopls: started on the first question only; one per repository (git common directory), worktrees as folders (R54(1)); an idle folder dropped after 15 minutes; at most 3 processes machine-wide, least recently used stopped first; host gets mode (off / index only / gopls), stop, and a status callback. A restart shows what was there (a closed review stays closed).
2026-12-01 (amended): "index only" is now search only: refs and definitions refuse ("search only in this editor"), except the by-name candidate list.

### R88. Everything is a tab; two sides (Piyush: "everything is a tab could work"; details the lead's) [in force] {tabs}
Files, the review, results lists and the keys list are tabs that open, close and move the same way. At most two sides, right or bottom (right when both keep about 80 columns), no nesting, no dragging; ctrl-cmd-right/left moves a tab; cmd-\ shows the same file in the other side (one buffer, own carets). Lookups with several answers open a results tab in the other side; one answer jumps. Search results are grouped Code / Tests / Docs with counts (Piyush). Any review item folds, from a chevron cell at its left (a plain header press keeps caret and selection); one key folds or opens all. A held cmd-W may close a tab that lands mid-hold and never answers a close prompt. The close prompt counts documents, not tabs. Retired: fixed file and review panes, the multibuffer stack in the review's place, cmd-1/cmd-2. Known debt: old code still reads "file side / list side" roles through a mapping (about 100 sites).

### R87. Small behaviours from the try (Piyush's asks; rules the lead's) [in force] {mixed}
Every jump uses one reveal rule: off screen, centred; on screen, no scroll. The pointer is an arrow by default, an I-beam over text, a hand where one click acts. The scrollbar grabs within 16 px and carries marks for changes, comments and hits (Piyush: instead of a minimap). The editor's own indent goes when the caret leaves the line; save writes what is there. A whitespace-only change is an ordinary review row with blanks drawn faintly. Sticky header and outline are Go only, top-level declarations, absent while unknown and never wrong; crumbs survive in the order file, declaration, nearest directory. One reference jumps, several list. The right-click menu's closing event does nothing else.

### R86. Preset keys mean what they mean in that editor, or nothing (lead, after the keys audit; users split between JetBrains and VS Code) [in force] {keys}
In a preset, a key its users know does what it does there or does nothing here, never something else. A binding that only acts in a context we lack counts as free. Keys a host reserves are never bound (an example host profile: cmd-K and chords, cmd-1..9, cmd-alt-1..9). Standalone = the VS Code table plus cmd-K and the size keys; `dt -keys jetbrains` switches. By context: inside the comment box cmd-enter submits (as both editors' own comment and commit boxes do); in code it is the editor's insert-line key and the batch is sent with ctrl-alt-enter. Text-view keys are preset-able; F1 to F12 exist.

## 2026-11-23

### R85b. Closing with unsaved edits asks in one line, answered only by gestures that type nothing (lead, 2026-11-23; replaces R85 and R85a) [replaced by R95] {close}

Any close (a tab's x, cmd-W, cmd-Q, Dock quit, the red button, alt+F4) that meets unsaved edits closes
nothing and shows one line in the input slot: "a.go has unsaved edits. cmd-S saves and closes · click
discard to close without saving · esc keeps editing" (two files are named, three or more counted; a
tab's prompt is about that file only; it shortens when narrow). cmd-S saves and closes; esc keeps
editing; discard is a pointer click on the word and nothing else in v1; further close gestures do
nothing. A save that fails keeps everything open and says why. SIGTERM and logout get no prompt and
lose unsaved edits, as before (quit.go). `dt -bare` has no slot: it refuses with a sentence and never
discards. Enter closing a box acts on a key-up rule so a held enter types nothing into the file.
Reason: R85 ("close again to discard") let a held cmd-W or cmd-Q discard on its first key repeat, and
no time window fixes that (the repeat delay is a user setting, about 0.5 to 2 s); R85a answered with the
letters s and d, and eight review rounds kept finding letters meeting key repeat, input methods and
caret reports, because a letter is something a file can receive. Rejected: key-repeat detection
(Cocoa monitors, X11 reflection, about 400 lines, leaked four rounds); a 300 ms window; cmd-Delete for
discard (its repeat deletes to line start in the next file). Listed: no keyboard discard yet; a held
cmd-S also saves the next file. Review found 26 BIGs across the three designs; the last is reviewed.

### R84. The core promise of the product: a comment on code reaches the host right, or is refused (lead, 2026-11-23, after the probe ev-fl12-reach bd3ab462) [amended by R90] {comments}

A comment the person makes on code reaches the host naming the right file and the right lines with the right text, or the editor refuses and says why: never the wrong place, never silent, never typed into the code.

- Scope: file pane, multibuffer, review rows (added, changed, removed), a root below the repo top, deleted files, CRLF, stale text since the comment was written, narrow panes, drafts.
- Where a case cannot be made right cheaply: refuse with one sentence rather than add machinery.
- The probe's 18 failing tests are the acceptance set, byte-identical. The fresh reviewer is asked for the nineteenth.
- Because this is the product's one promise, the manager tells the lead when an Opus round finds nothing big; the lead then decides on one Fable review of it.
- Goes first: before the origin label, R81, R82 and R83.

Amended during the build (lead, same day, on the manager's ADVICE):
- Two classes refuse (CRLF, deleted and odd-byte files in the review; a press before the repaint). Each refusal is one sentence that names the reason and what the person can do.
- The outbox hook (RISK row 4) is read-only and nothing more. At send it re-reads the anchored text. A match: the comment says current. Otherwise it is still sent, with the text as it was when written and one line saying it has changed since: never "current", never dropped, never rewritten. No saving, no merging, no retries, no new state beyond the comparison.
- "Never typed into the code" includes the press on a row that is not code (lead, after E.1): while the last press in the review pane was on such a row, keys that would change text or act on "the item at the caret" (typing, paste, delete, jump-to-file, delete-comment) do nothing to the code and say one sentence ("click a code line first"). The next press on a code row or any caret-moving key ends it. One flag, no draft handling, no new mode. Rejected: a new keyboard mode.
- Size (lead, after the build): everything built was kept (option a).
- Close while a delivery is hung (lead): every unsent comment goes back to being a draft, kept as drafts are kept at close today; nothing dropped without a word. Where drafts do not survive close (an in-memory Book) the close path says so where it already speaks.
- The comment key's place (manager, after review rounds 4-5): the key acts on the caret and selection as they are if the person placed them, or if a frame has painted them where a host, agent or jump put them (the person has seen it). A host, agent or jump move, unseen, or someone else's edit on those lines, refuses. One flag per editor; the earlier mapped "put record" was deleted after three findings. What the person sees when they press the key is what they comment on (R36, the last painted frame): a host Open at lines that a frame painted counts, even after a press elsewhere. Rejected: remembering whether the person had placed a caret before (history the screen does not show). Two round-5 reviewer tests that asked the opposite are skipped as superseded. Confirmed by the lead.
- Stop rule for G (lead, after round 6): the guard has swung both ways (wrong place, then refusing ordinary edits). If round 7 or 8 finds a BIG in a class already fixed once, stop fixing and send ADVICE with a narrower promise (fewer places where the guard applies, or one rule keyed on the last press only). No more than 8 rounds without the lead. The guard's set and clear rules are a table in ui/DECISIONS.md, and reviewers attack the table.
- After round 7, the stop rule (lead): the "placed" flag and its table are deleted. cmd-K, cmd-shift-K, cmd-alt-K and + act only when the target line(s) under the caret or selection were in the latest painted frame and are byte-identical to what it painted for them. The comment anchors to that buffer range and carries that text. If the target lines changed or were not painted: "press again". Edits elsewhere, the scroll they cause, and other views changing never refuse. No press sequence may loop (R60a): with an agent editing other lines every frame for two seconds, one cmd-K opens the box. Only the painted-rows record the pane already keeps; anything more is ADVICE. Rejected: "anything changed since the frame refuses" (livelocks while an agent streams). Manager: a pointer press's aim follows the same principle. Confirmed and made exact (lead, after the build): a click is never refused because something else changed; it resolves against the rows as painted, by their stored screen y, and only a click on a row whose own text changed since that frame says "press again". His own edits since the frame count as seen; only others' edits on the target lines refuse. Attack: repeated clicks into code during a 2 s agent stream on other lines place the caret on the first click. After round 8 (lead, option (a)): the four findings are fixed and G merges after the manager's check, with no round 9 (editor fails the 18 probe tests, so the branch is strictly better). A selection the person made himself counts as seen, like his own edits; it refuses only if someone else changed text inside it since. A click below the text or on a cut bottom row resolves to the nearest painted row or does nothing, never "press again" in a loop. Then ONE Fable review, fresh, scoped to R84's three nevers only (wrong file, lines or text reaching the host; a comment or draft lost without a word; words typed into code); given the DECISIONS rule, the probe and the eight rounds' findings; its findings go to the Opus builder; no Fable fixer, no second Fable round; its BIG count goes to the lead as ADVICE.
- The reviewer attacks exactly this hook: file changed, deleted, renamed or unreadable between writing and sending; a batch held across a reload; two comments on one range.

### R83. Markdown rendered where it is edited, the simple form (PROPOSED: Piyush's answer via the lead; sized and ruled before any build) [in force] {markdown}

DECIDED (Piyush, 2026-11-23): build the simple form now. His words: "do the simplest version to support baseline/github flavored markdown and send subagent to look at how those are parsed to keep it close to accurate. But not get too bogged down by it just yet."
1. A reader agent studies CommonMark and GFM parsing (both specs and their example suites; goldmark as a test-time oracle only, not a product dependency unless justified in one line) and writes a one-page note: block and inline rules that matter for styling, the GFM extras (tables, strikethrough, task lists, autolinks), where a line-at-a-time approximation goes wrong.
2. The build: every byte shows, styling never moves characters, lines start rows and wrap, selection, copy and seen unchanged; wired into the file pane; tables styled minimally as in the prototype.
3. Accuracy: classify the spec example suites with our parser against the oracle; report the match rate and list the misses rather than chasing them.
One revision-keyed parse and style pass (no layout, caret or seen changes, no chasing spec misses); one fresh review; MILESTONE with the match rate and two PNGs from the real file pane. Not in it: bigger headings, images, reflow, anything document-like (tours need more; that design comes from using this).

c, amended 2026-11-30 (lead): styling never adds, hides or reorders characters; drawn gaps (like tab stops) are allowed.

HELD (lead, 2026-11-23): "reads as highlighted source, tables wrap and break" may not be what he wants for adding a markdown parser and styling pass; the lead is asking him. No branch.

His words: "Keep lines like the file. Np. For longer lines, line wrapping to the rescue?"
Source stays plain markdown: one screen line per file line, long lines soft-wrap as code does. Headings, emphasis, code, lists, links and tables are styled in place. No paragraph reflow, no separate preview.

### R82. Real tabs (PROPOSED: Piyush's answer via the lead; sized and ruled before any build) [amended by R113] {tabs}

RULED (lead, 2026-11-23): build it as sized: the strip only with two or more files (a single file loses no row); closing an unsaved tab is refused with a sentence; cmd-alt-left stays back; a narrow review hides tabs; each tab keeps its own caret, selection and scroll. One fresh review. Not cmd-1..9 or cmd-alt-1..9.

His answer: "Real tabs". A tab strip in the file pane of open files; opening from breadcrumbs, cmd-click or dt open adds or focuses a tab. The smallest promise (close, order, unsaved mark, back, narrow widths, how the multibuffer and review appear) and what it replaces go to the lead first. cmd-1..9 and cmd-alt-1..9 are the host's: not used.

### R81. The review check made simple (PROPOSED: Piyush's answer via the lead; sized and ruled before any build) [amended by R115, R81a] {review}

RULED, the sub-question (lead, 2026-11-23): (b). Option N on editor with the run-time second checker deleted (it lives on review-grouping) and property tests added. Conditions: (1) one property test over generated inputs: for random before/after file pairs (invisible and control characters, CRLF, no final newline, mode changes, binary), the rows the pane draws, read back, reproduce every changed byte of both sides, and a mark stops counting when its bytes, mode or place change; (2) "every changed hunk is in exactly one item" stays at run time with one warning line that blocks nothing; marks never refused (R55). ARCHITECTURE and the pane change "provably complete" to what is now true; the sentence is proposed in the MILESTONE. One fresh review; report mechanisms deleted and BIGs.

DECIDED (Piyush, 2026-11-23): "I dont want to kill your idea of grouping and want to see how far we can go with it. But let it not stop a working complete editor." Editor takes option N: sorted, every change in full, no grouping, no demotion, only R69a's fold of reviewed items. The grouping and proof work is a live exploration on branch `review-grouping` (tag `review-proof-archive` where it started), the replay table its scoreboard. First the N measurement and its ADVICE (machinery removed, bugs caught, and whether the drawing and mark holes are held by a run-time second checker or by plain tests); the lead rules on that one sub-question, then N is built.

Step one now (lead, 2026-11-23): branch review-proof-archive at editor's head (made by the manager) plus a plain how-it-works note for Piyush, on that branch and on editor under notes/design/, with the replay table. Delete nothing: "57 against 2" changes the picture. Before step two: with the three cheap pieces kept, how many of the 57 are caught, and each one missed split into a claim no longer made or a real hole.

His words: "pull it out into a branch and all its related text etc in the repo so we can chat about it separately. For now, lets get the simple one".
1. Branch `review-proof-archive` at the editor head of the time keeps the proof machinery, the second independent checker, compcheck, the Mechanical / "same as" demotion proofs and their notes, rulings and tests readable. One added notes file there says in plain words how it works (what is proved, by which code, what state and machinery each piece adds).
2. On editor the only completeness test is "every changed hunk is covered by exactly one item". Folds are display only (the header says N lines). "mechanical" and "same as" are labelled guesses, never claims. If the test fails: one warning line and nothing is blocked (marks are never refused, which settles the R55 conflict). The rest is deleted, not switched off.

## 2026-11-22

### R80. WITHDRAWN: commenting on the editor's own lines (Piyush, 2026-11-22, item E; via the lead) [withdrawn] {comments}

His words: "Dont worry about entire surface, it'll be messy and difficult. Comment threads, we shall see later, for now if it can be sent to the [host] thats enough."

- Dropped entirely: comments and questions on the editor's own lines (the composer-with-quote version too) and the general anchor for them. Not to be sized or built.
- Kept, from E.1: cmd-K after a press on an editor row never comments on the old code caret's line; it says one sentence. (The code selection itself stays.)
- Replies in the box are out of scope. A comment reaching the host is the whole promise.
- The surface that matters is comments on code: file pane, multibuffer, review rows including removed lines. A doubt about those is worth more than new surface.

What was sized before the withdrawal (builder's estimates): ~850 lines in full, ~500 with boxes kept in the pane; a question-only version was not sized.

### R79. PARKED: select and copy in the review pane (lead, 2026-11-22; parked by the lead 2026-11-23 at 328 lines) [parked] {review}

Parked after the build grew to 328 non-test lines (~340 to finish, sized 232). Work in progress: branch fl12-c 7a220015, not merged.
- Piyush has since said not to chase the whole surface ("it'll be messy and difficult").
- R77 removes most of the text he wanted to copy.
- It needs press-on-release, which changes how every control in the pane fires: too much risk for copying a heading.
Rejected: finishing it at ~340; ~243 without press-on-release (a drag from a control would fire it).

The ruling as it stood, option (b) of the sizing:

- Selection within one header or notice row by drag, by double-click on a word where no double-click action exists, and by shift-click.
- The text shown by the More button is selectable the same way (it is the text Piyush wanted to copy).
- cmd-C copies. cmd-X there only copies.
- A code selection stays cmd-K's aim until a new drag starts.
- Removed rows, folded heads and buttons stay unselectable and are listed.
- A press without a drag is still that press; what counts as seen does not change.

Reason: the full promise was 440-580 lines by the builder's estimate, with press-on-release near marks.
Rejected: (a) every row kind and across rows; (c) double-click copies a cell (93 lines, no drag).

### R78. One size scales all text (lead, 2026-11-22, from Piyush: `dt -size 18` left the review pane small) [in force] {view}

- One size setting scales every piece of text the workspace draws (code, review rows and heads, header, key line, crumbs and dropdown, comment boxes, status), in the proportions the design tokens give. Nothing draws at a fixed pixel size.
- The embedded editor follows the host's font size the same way (the host owns fonts; no new option there).
- Standalone only: cmd-= and cmd-- step the size by one within 10 to 32, cmd-0 restores the start value. Not persisted.
- A size change is a relayout: what counted as seen must be painted again at the new size.

Amended (lead, 2026-11-23): at an 800 px split the crumb gives way from size 18 up (narrows R71a). The counts ("3 open · 1 lapsed") do not vanish.

Manager's readings (twelfth; lead may overturn):
- An interface size a host gives explicitly is kept.
- Marks already recorded stay; only receipts not yet used are lost.
- A -size outside 10..32 is honoured at start.

### R77. The review pane's default view is two plain lines (lead, 2026-11-22, from Piyush's tour: "what does this even mean") [in force] {review}

By default the pane shows at most two plain lines above the items:
1. what is being compared, in everyday words ("Changes since this window opened" / "Changes since commit abc123");
2. only if true, one line like "4 files here are not committed yet".
Everything else moves behind the existing More button, content unchanged. With nothing to review, one line: "No changes yet."
Nothing is deleted; it is one press away. The words "session base", "worktree", "hostile-proof", "atoms" never appear in the default view.

Amended after the build (lead, same day, on the manager's ADVICE):
- The second line (files not committed yet) is dropped from v1: it could only be said hedged ("4 or more ... when loaded") and could overcount. The fact stays behind More with its exact wording.
- Each item shows at most one short reason in plain words (for example "function removed", "comments only") plus any amber suspicion. The full "why:" lines and "(proved: …)" detail go behind More, content unchanged.
- The words are ones a person would say: no "atoms", "demoted", "token stream".

An agent's `dt comment` (lead, 2026-11-23): listed for this batch, shown as the person's. Next small job after C: an origin label "via dt", in neither colour (an origin field in the comment journal, RISK row 3).

Who is speaking (lead, same day, from Piyush: "I can't tell right now if that's all things in the editor or things my agent has written"):
- In the review pane, text the editor itself says and text an agent wrote never look alike.
- The editor's own lines use the quiet secondary style and are short status lines: never paragraphs, no first-person or advisory prose.
- Anything written by an agent (summary, replies, claims about its own work) carries the agent's colour and a leading name or mark (note 14's You/agent tokens).
- No new state.

Manager's readings (twelfth; lead may overturn):
- "since this window opened" is said only of a snapshot this run took. A snapshot kept from an earlier run (dt reuses it across restarts) is named by when it was taken.
- Failures are not jargon to fold away: NOT PROVED, could not be built, changed since loaded, and read while files were changing stay in the default view (R61, R75). "No changes yet." is never said when one of them holds.
- A failure line that is a paragraph today keeps its short status line by default; its reason and advice go behind More.
- Failure lines keep their warning colours. Comment boxes are fixed where they are shared, so file pane and multibuffer follow.
- Changed code is not claimed to be the agent's: the editor does not know who typed it.
- `dt review text` keeps the whole text.
- Ignored entries that equal their base (the ExcludedRow) go behind More, exact wording: they are unchanged, so nothing to review is hidden (after rev-fl12-b).
- No speaker is found by scanning text for a mark: colour comes from the comment's author; status messages quote the agent's words.

### R75. The calibration findings: what is fixed, what is listed (lead, 2026-11-22, after the table of the 17) [in force] {review}

1. Fixed: a, b, c (wrong answers shown as right); #10 and #11 (the review pane claiming, or accepting, proof it does not have is against its core promise); #6 (one sentence naming the dropped outside hit, R49b style). e and f are fixed only if the draft's text becomes unreachable by any key or click; if it is merely not drawn in that layout but reachable, they are listed. Listed without fixing: d, g, #7, #8, #13, #15, #16 (letters and numbers as in the calibration table).
2. A true answer with its reason, confirmed (narrows R74): a gopls hit is refused when text above it changed during the lookup; "not shown: 2 on one line"; "not shown: not UTF-8".
2026-12-02 (amended, lead, after the owner's "do we cmd click into std lib/vendor lib too?"): #6 is narrowed. A definition, reference or implementation in a file under the GOROOT or GOMODCACHE that the answering gopls reports (`go env`, its own environment and folder, once per gopls start) opens in a tab, read-only: no edit, save or comment; not in the review, quick open, project search or the session. Only on this machine's disk through the plain local store; a host's own Store and remote keep "defined outside workspace … (not opened)", as does any other path outside the root (a sibling of a subdirectory root, a go.work or replace directory, a link out of the roots). Code: ui/libfiles.go.

### R74. cmd-B / cmd-click: an index answer never lands in a file with unsaved changes (lead, 2026-11-22, agreed after rev-map 8a750b5; Piyush can overturn) [withdrawn] {lookup}

An index answer counts lines on disk. If the target file is unsaved at the question (`hit.Stale`) or at the landing, the definition is "not shown", with a short reason that is really painted at ordinary header widths. The check is made at the landing. The disk-to-buffer mapping is deleted entirely, not bypassed. gopls answers into unsaved targets (gopls reads the fed buffer) land as before, provided the existing "range spells the name" check (R64a) passes.
Reason: the disk-to-buffer mapping of ffeced7 silently selected identical lines in comments, strings and other types. The plain rule "the name is at the carried line" was still wrong for an identical line at the same number, for an index older or newer than the disk, and for a save in between.
Rejected: mapping by text; comparing the name at the carried line.
Known narrowness, kept (lead, 2026-11-22): a package qualifier or import path into an unsaved target is "not shown" (its range never spells the name); no exemption for qualifiers.
2026-12-01 (withdrawn, owner's yes to the small form of the gopls-wait proposal): symbol lookups at a position wait for gopls and never take an index answer, so none reaches cmd-click or find references. The gopls landing checks (R64a, R75) stay. Code that cites R74 for other disk-line jumps (workspace symbols, show refs, hooks) keeps that rule as its own; read "R74" there as that rule.

### R73. Quit: no unexplained hang, an asked save finishes, no event after close has begun, symlinked paths open (lead, 2026-11-22, after rev-quit d386845; Piyush can overturn) — PART (1) AMENDED BY R97; close parts replaced by R95 [part 1 replaced by R95; amended by R97] {close}

0. The 3 of 30 hangs in the guest are not accepted as "rig" unproven: a freeze is what he hit. They are rerun so that a hang dumps goroutines (SIGQUIT to the stuck process, own PID only), and the dump says whether it is our code or the VM's window server. If ours, it is part of the quit fix.
1. A save the person asked for before the quit is finished (or its failure said) before the process exits. Nothing new about saves they did not ask for.
2. Once close has begun the editor handles no further event: one flag checked at the top of the event path, no timeouts involved.
3. A path opens if its resolved real path is inside the resolved workspace root; otherwise the existing "outside the workspace" sentence. Nothing else (no symlink following inside listings, no new checks).

Paste before save (lead, 2026-11-22, option (a); withdraws the manager's reading "cmd-S waits for a pending paste"): the paste-waiting code is dropped entirely, not kept switched off. Two leftovers are accepted and listed in RISK and for Piyush: a paste, cmd-S and quit inside one slow frame saves without the paste; a cut whose clipboard copy failed can be saved. Reason: the wait added pending-paste state coupling everyday paste, save and quit, and its re-review found 13 failing cases.

Items 2 and 3 only if each adds no state or mechanism beyond what is named above; otherwise listed with the reason.
Rejected: "judged rig" without a dump; losing an asked save as older-than-the-fix.

### R72. A pending definition lands unless the person moved on by key, edit or a newer request (Piyush, 2026-11-22: scroll and click are both fine; lead's wording) [in force] {lookup}

A pending definition lands unless (a) the person typed or pressed a key other than a bare modifier; (b) the clicked file's buffer revision changed (existing rule, kept); (c) esc, a newer definition request, a newer file shown, or Close (existing, kept).
Scroll, wheel, pointer presses, and focus going to the host no longer drop it. A newer cmd-click replaces the older request.
What touch() means for "the order of opens" elsewhere does not change: definition gets its own key-only counter or the equivalent.
Reason: a trackpad twitch during gopls warm-up forfeited the jump.
Rejected: dropping the answer on any touch.

### R71a. The name and one directory crumb outrank "saved" and "N files open" (lead, 2026-11-22; amends R71's "step 3 header rules stay") [amended by R78] {view}

When width is short, the file name plus one clickable directory crumb (the nearest parent) outrank the "saved" and "N files open" counters, which fold to "+N" first. Conflict wording, agent state and coverage still outrank the crumb.
Reason: at an 800 px split nothing in the header was clickable.
Rejected: the counters keeping priority over every crumb.

### R69b. cmd-alt-shift-F leaves the caret on the header of the item it was in (lead, 2026-11-22) [in force] {review}

When it folds the item the caret is in, the caret lands on that item's header, as after cmd-E (R69a), never inside another item.
Rejected: the caret moving into the next item, where typing edits.

### R70b. The multibuffer says "N lines" too: one wording everywhere (lead, 2026-11-22) [in force] {review}

A folded excerpt's row reads "⋯ N lines · unfold". The count is unchanged.

### R71. Breadcrumbs in the file pane header, with dropdowns (Piyush, 2026-11-22; lead's wording; he asked for a simple promise, "or you'll be in review hell") [amended by R71a] {view}

So he can open files without a terminal. The whole promise:

1. The header's file name becomes a path of crumbs from the root: `‹  parentdir › curdir › file.go  ›`. Root is the git root; outside a repo it is `/`. By default it shows the file plus its two nearest parent directories, fewer if the width does not fit.
2. A left arrow at the start and a right arrow at the end. Left reveals one more parent each click, until the root is reached; once the width is full, each click drops the rightmost crumb instead (the file goes first) and the right arrow becomes active. Right undoes one left step. Left is disabled at the root; right is disabled when the file is showing. Opening another file resets to the default.
3. Clicking a directory crumb drops a list of what that directory holds right now (read from disk at the click; directories first, then files, by name; only `.git` left out). Clicking a directory in the list shows that directory's list in the same dropdown. Clicking a file opens it in this pane as the main editor, and cmd-alt-left goes back. Esc or a click elsewhere closes the list. A long list scrolls.
4. If the directory cannot be read, the list holds one line saying so.

Not promised, do not build: tabs (he said "new tab" but none exist; the lead is asking him), keyboard navigation of crumbs or the list beyond esc, search or filtering, gitignore rules, watching the disk for changes, icons, drag, anything in the review pane or multibuffer header, any protection about which paths may be listed or opened (his words: no security review loop here).

State: one scroll offset for the crumbs and one open dropdown (which directory); more needs ADVICE first. The step 3 header rules stay (counters, coverage, Ln/Col, narrowing order); when narrow the crumbs give way before the file name's 10 characters.

Open (ADVICE to the lead): the editor opens only files under the workspace root (`rel`, ui/DECISIONS "Outside the workspace: said, not opened"), and the crumbs can climb above it. Until ruled, a click on such a file says so through the existing open error and opens nothing.

### R70a. The folded header's label is "N lines" (Piyush, 2026-11-22, "N lines is enough, doesnt need folded word"; replaces R70's label, also where R69a quotes it) [in force] {review}

The count stays R70's (text lines, the same at any width). R36 is still met by the header naming how much is hidden; the checker still refuses a fold whose header does not say it, or says a wrong N.
Rejected: "N lines folded".

### R69a. A fully reviewed item folds by itself (Piyush, 2026-11-22, "Reviewed items collapsing should be default I think"; lead's wording; replaces the no-auto-fold half of R69) [part replaced by R70a; amended by R115] {review}

- An item folds by itself when it becomes fully reviewed (every row). Fully reviewed items are folded when a review loads. A partly reviewed item never folds on its own.
- A folded header always says "N lines folded" (R70): R36 is met by the header naming what is hidden.
- cmd-alt-F and a click on the header fold/unfold as before; cmd-alt-shift-F stays.
- An item unfolded by hand stays open until the person folds it or the review is reloaded. No refolding on undo, on scroll, or on agent updates.
- A folded item that gets a new unreviewed row (agent change) opens and is no longer fully reviewed.
- Folding must not move what is being read: with the caret inside when the last row is marked, the caret lands on the header and the rows below move up; nothing above the caret shifts.

Manager's readings (lead may overturn):
- "becomes fully reviewed" is the person's mark, single or bulk. An item that gets back to reviewed through an undo, a text change or an agent update does not fold.
- "loads / reloaded" is the first load shown and cmd-R. The automatic re-reads after file changes are agent updates and do not fold.
- cmd-E at the header the caret landed on takes that mark back, as a second cmd-E did before R69a; it never marks the next item. The header is the keys' target only until anything else is pressed, focused or stepped to, and only while it is on screen; otherwise the keys refuse (rev11d2, rev11f).

### R70. A folded item counts text lines, not laid-out rows; label "N lines folded" (front, 2026-11-22; Piyush can overturn) [replaced by R70a] {review}
Retired 2026-12-07 (front, from the simplify-2 research pass, checked against the code): replaced by R70a, which gives the label ("N lines") and restates the count: text lines, the same at any width.
The fold count is the item's text lines, so the number does not change with window width.
Reason: a count that moves when the window resizes reads as a change to the item; laying out per width costs code for no reader gain.
Rejected: counting laid-out rows ("N rows folded"; a wrapped note counted as one row, rev11d SMALL).

### R56b. A line inside a draft's range holds that draft (lead, 2026-11-22, manager's proposal after rev11c; Piyush can overturn) [in force] {comments}
On any line inside a draft comment's range, the no-selection gesture (+ / cmd-K) opens that draft rather than a second box. A selection there still starts a range comment (R56a).
Reason: two boxes for one line are confusing; the draft is what the line already has.
Rejected: a second draft on the same line.

## 2026-11-21

### R69. Review pane: nothing folds on its own; plain-text pane retired after step 5 (lead, 2026-11-22; Piyush can overturn) [part replaced by R69a] {review}

- (The no-auto-fold half is overturned by R69a.)
- R36 wins. Reviewed items stay open and turn grey (step 1's "done" colour). An item folds only when the person presses the key: one key folds a single item, another folds every reviewed item. A folded header reads "N rows folded".
- Any auto-fold state or code in the step 4 build is deleted, not switched off.
- The lead will ask Piyush whether reviewed items should fold by themselves. Until he says yes, they don't.
- The plain-text review pane stays for step 4. It is retired in its own cut, with one review, right after step 5, so the two review views don't both become permanent.

### R68. dt looks up by name only; position lookup lives inside the editor (Piyush, 2026-11-22, "yep" to the lead's proposal; replaces R67's refusal) [in force] {lookup}
`dt def` and `dt refs` take a name only; `file:line:col` arguments give a one-line usage error pointing at by-name. Kept:
`dt open`, `dt show`, `dt search`, by-name def/refs, `--show`. Position lookup exists only in the editor (cmd-click, buffer
positions). Delete the R67 refusal path and its tests and everything that served terminal positions (disk-vs-buffer
handling, position parsing, related tests and docs). R67a stands for by-name. Why: the saved-vs-unsaved confusion comes
only from terminal positions; agents have grep and rarely know a column. Own cut, one fresh review.

### R67a. By-name with the definition in an unsaved file: index answer, gopls skipped (lead, 2026-11-22; amends R67) [withdrawn] {lookup}
gopls is never asked at a disk position inside an unsaved file. When the index's definition lies in an unsaved file,
skip gopls and give the plain index answer ("by name, not by type") plus one line "<file> is edited and unsaved in the
editor; answered from saved files by name". If that costs over ~10 lines or needs new state, refuse as in R67 instead
and say so in the notes.
2026-12-01 (withdrawn as a rule of its own): a name gopls is not asked (none, several definitions, or its one
definition in an unsaved file) is answered the same way: the index lists the definitions, never a guess, and gopls is
not asked. For Def that is R67a's answer as before (the note now ends "its saved definition is listed by name"); for
Refs it is the definition with "references come from gopls only", no references by text.

### R67. A position query on an unsaved file is refused, not mapped (lead, 2026-11-22, after rev-feed 390b46b; Piyush can overturn) [replaced by R68] {lookup}
Positions from dt are disk positions. If the asked file is unsaved in the editor, a position query (def/refs by
file:line:col) answers one line, "<file> is edited and unsaved in the editor; ask again after saving, or by name", and
nothing else. By-name queries work as today with the unsaved note. cmd-click uses buffer positions directly. Rejected:
a line-diff mapping (a new place to be silently wrong; a refusal cannot be wrong). Proof: TestZZRevFeedPositionReadInUnsavedText.

### R66. Note 14 look: build order and scope (lead, 2026-11-21, on the tenth manager's ADVICE, a build plan for note 14; Piyush may overturn) [in force] {view}
Steps 1-5 in the plan's order, each merged on its own. Scope: file and review panes (and the multibuffer where it shares
their parts); comment boxes and tray later. The key strip stays as one quiet line showing the keys for where the caret is
(multibuffer: enter, back, grow, comment; file: back, comment); one row, never wraps, hints dropped from the right when
narrow. No motion but the caret; highlights appear and disappear (R52). Where note 14's pictures predate R33/R47 the
rulings win; each such place is listed in that plan. FASTLANE-DONE after step 3 (the header) so Piyush sees it early.

### R49b. Lookup cut to size: take the whole cut list (lead, 2026-11-21, on the tenth manager's account; narrows R49(2,3)) [in force] {lookup}
The triple tree walk becomes an index-snapshot diff. Narrowed promise, stated in the README and once per answer when it
applies (only when such files exist in the repo; never silent): "Go files that are gitignored or over the size limit are
not fed to gopls; answers may miss edits to them." Fetch op deleted. All simplify items taken, with one floor: an answer
always says in one line when hits were dropped or files not covered, with counts (no listings). Order after the two
fastlanes: cuts (one fresh review, scoped to freshness: can an answer now be wrong without saying so), then buffer feed,
then cmd-click.
2026-12-07 (amended, front on the host lead's reading: the skip was for cost only): an unsaved buffer over the size limit is still not fed to gopls, but it is in the dirty set (revision -1, "changed, not fed"), so its hits are Stale and the unsaved-files note counts it; the not-fed note names Go files only.

### R65. `dt` reaches an embedded editor; `--show` opens lookup hits as a multibuffer (lead, 2026-11-21, on the tenth manager's ADVICE) [in force] {lookup}
(a) embed takes a listener from the host (`Editor.Serve`, R27); miniharness listens and sets DT_SOCKET/DT_SESSION/DT_WORKSPACE
in its shells; stale DT_* never leak (R44). (b) `dt search|refs|def --show` prints the text and also opens the hits as a
multibuffer (R62 ShowRefs). Flag, not default: agents in pipes need text, and nothing pops into the person's editor unasked.
Dropped hits are never silent: "N hits not shown: X outside the workspace, Y stale"; over the cap: "showing first 500 of N".
One review covers (a)+(b) together (a new way in for agents), then merge.

### R60e. Outside the main editor a group may be undone partly unseen; the status says so (lead, 2026-11-21, after probe-undo-f1 4379d9a; amends R60b) [replaced by R110] {undo}
Promise text: outside the main editor the first press shows the group's start and highlights it; the
second press undoes the whole group, seen or not. After the first press, when the group does not
fit, the status says "undo will also change N more places off screen" (N counts places, not lines);
nothing extra when it fits. The probe view/zz_undo_unseen_test.go stays as a passing test of this text.

### R60a. One undo path; "fits" is the whole group; presses never loop (lead, 2026-11-21, after rev-undo4 7c2960b; amends R60) [replaced by R110] {undo}
(1) The review code view's own undo path is deleted; it uses the multibuffer's ViewUndo. One undo
path in the product; any other private undo path is listed for the lead, not silently fixed.
(2) "Fits" judges the whole group's extent; a group that cannot fit uses the too-big rule. Hard
requirement, tested: no press sequence loops; after a navigate-and-highlight press, the next press
with no person event in between always undoes. If a further review reopens "undo out of sight":
no more rounds; ADVICE with a narrower promise (candidate: undo outside the main editor always
navigates first). Reason: rev-undo4 BIG in class (stale paint in the code view's fileUndo) and a
sideways-spread livelock. Rejected: a fifth patch round.

### R49a. v1: the lookup front lives in the editor; a per-repo lock keeps one gopls (lead, 2026-11-21, after b-lookup 7fc6ff4; amends R49(1)) [in force] {lookup}
No separate supervisor in v1. One gopls per repo is kept by a per-repo lock (owner pid + its wire
address, stale-lock safe). A second editor on the same repo never starts gopls: rather than adding
cross-process wire forwarding, it says "lookup is served by the other window on this repo"
(`ErrElsewhere`). When the owner exits, the next query from another editor takes the lock and starts
gopls; no hand-over protocol. Cut for v1: caching, retries, and config nobody asked for.

### R64. gopls result columns: exact for open buffers, content-checked for disk files, never by time (ninth manager, 2026-11-21, after rev-gopls b489667; applies R49(3)) [in force] {lookup}
Open buffers: columns converted against the snapshot sent with the request (already exact). Disk-only
files: when the front forwards a file's change to gopls it records a hash of the bytes; a result is
converted only if the file's bytes still match that hash and no later event for the file is pending;
otherwise Location.ColumnsUnconverted. Size/mtime/identity checks are deleted. Residual: a file that
changed and changed back while gopls read the middle version. Reason: rename-over, symlink retarget,
same-size-same-mtime edits and two saves in one mtime tick all passed the time check with wrong
columns; a sequence number cannot see changes gopls was never told about. Rejected: mtime/size
check; sequence numbers alone.
R64a (manager, same day, after b-gopls 3d8e19f): the hash rule left most results in a quiet
workspace unconverted (files gopls read at start were never reported). Replaced by a content check
at the range: convert against the current bytes (open buffer snapshot if open) and trust only if the
text at the converted range equals the expected identifier (queried name; symbol name); else
ColumnsUnconverted. Same check for the query position. Hash/sequence machinery deleted unless a
reviewer test needs it.

### R63. A guarded call the loader gave up on may still charge the load's budget (ninth manager, 2026-11-21, under R42, after rev-guard a99ae89) [in force] {review}
GuardValue returns a guarded call's result only through its return values and re-raises its panic
on the caller's goroutine; but a call abandoned on timeout keeps running and may keep spending the
budget. The outcome is an honest "budget used up" and a fall back to the last whole pass; it needs a
stalled open, so it is rare. Rejected: goroutine ids read from runtime.Stack (hidden, fragile);
a per-call child budget plus store views (a new mechanism in risky rows 6-7 for a rare case).
rev-guard's budget test is removed by this ruling.

### R62. `dt show --refs` with several refs opens a multibuffer (lead, 2026-11-21) [in force] {lookup}
A person or an agent opens a multibuffer over several refs with `dt show --refs`; one ref keeps
today's behaviour (opens that file). Reason: no person-reachable way into a multibuffer existed
(only testrig's mb-open). One fresh review (a new way in for people and agents).

### R60d. An entered file is the main editor (lead, 2026-11-21, amends R60b/R60c) [replaced by R110] {undo}
The whole-file view reached from a multibuffer follows R60c (one press when painted whole in the
latest frame), candidate set = that file (R52(1)). A pending "shown, next press undoes" state never
survives a view change (enter, back, pane switch). Hand script: multibuffer over A, B, C; edit A
and B; enter B; cmd-Z undoes B in one press; back; edit C; cmd-Z highlights C, cmd-Z undoes; cmd-Z
highlights A, cmd-Z undoes; B unchanged by the last four presses.

### R60c. The main editor's paint record lasts one workspace frame (lead, 2026-11-21, after rev-undo6 b401433; amends R60b(3)) [replaced by R110] {undo}
Promise: "in the main editor one cmd-Z undoes a change the editor painted whole in the latest
frame; otherwise it shows it first." Structural: the paint record is valid for exactly one
workspace frame (stamp or clear at frame start, whichever deletes more code), decided in one place.
A frame in which the editor did not paint means no one-press undo; the press navigates and
highlights. Rejected: navigate first everywhere ("type, cmd-Z" stays one press). No seventh review
round; the next outside look at undo is Piyush using it.

### R50a. Gemini may work on the host (Piyush, 2026-11-21; amends R50) [in force] {process}
Gemini may build and review on the host like our own agents. The sealed guest is required only for blind comparisons where an agent must
not see the answers, whichever model. Other external models stay guest-only until he says otherwise.

### R60b. Navigate first outside the main editor; the press after a navigate undoes (lead, 2026-11-21, after rev-undo5 c978c6a; replaces the sight rule outside the main editor) [replaced by R110] {undo}
(1) Outside the main file editor (multibuffer, code view, comment boxes) the first press always
navigates and highlights. (2) After a navigating press, the next press undoes unless a person event
came between; a person's scroll (wheel, keys, drag) counts, content moving because an agent streamed
or a layout re-estimated does not. No paint check on this path; paint-record code only it used is
deleted. (3) The main editor keeps one-press undo when the frame painted the change whole.
(4) Undo by name is deleted; a host or agent that needs undo gets a ruling then.
Reason: class A (unseen undo) reopened a fourth time via comment boxes; class B loops in wrapped
lists, tiny views and agent streaming. If a review finds BIG in the main editor's one-press path:
ADVICE (next: navigate first everywhere). Rejected: another patch round.

### R61. The review's coverage claim is about the tree as loaded; a changed tree withdraws it (lead, 2026-11-21, after probe-reviewload 661ca3b) [amended by R104] {review}
The pane re-scans names, sizes and mtimes against Target.Manifest at four moments: when a load
finishes (covers changes during the load), on pane focus, before a mark is recorded, and on cmd-R.
If anything differs, "proved complete" is withdrawn and the header shows "changed since loaded:
cmd-R reloads". Marks are still accepted (R55). No auto-reload, no watcher. The scan runs off the
frame (never blocks typing or painting); the claim shows as unconfirmed until it returns.
Reason: the pane said "proved complete" while an unopened changed file was missing (R48 "nothing
hidden"). Rejected: a file watcher; auto-reload.
Addendum (manager, amended by the lead): a fifth moment, the editor surface gaining keyboard
focus (standalone: window focus; embedded: focus arriving from a host widget, the fl-focus event),
one hook for both; the person returns from the agent's terminal, often in the same window. A
miniharness scenario covers the embedded case. Between moments the claim may be stale by design (it is about the tree as
loaded); probe 661ca3b, which changes a file with no moment after it, gets a focus step from a fresh
reviewer instead of a timer.

### R60. Undo never spans files; one press undoes only what was painted (lead, PROVISIONAL, 2026-11-21; Piyush did not answer after several asks; cheap to reverse, he may overturn) [replaced by R110] {undo}
N1: no undo group spans files; R52(4) is struck. A multi-file edit is one group per file, undone
newest first, each press through the sight rule. Revisit when rename-across-files arrives.
N2: one press undoes only if the last painted frame is the current revision and every byte the
undo changes was painted whole; otherwise the press navigates and highlights, and the next press
undoes. Reason: "undo changes what the person cannot see" reopened three times (rev-undo, rev-undo2,
rev-undo3). Rejected: a fourth patch round on cross-file groups.

### R59a. A failed read stays failed until the person reopens (lead, 2026-11-21, amends R59) [in force] {multibuffer}
No watch on failed files: a failed read is retried only when the person reopens the multibuffer
(or an explicit reload). The excerpt's error notice says how to retry in a few words. Reason:
watching failed files on disk adds Store.Watch subscriptions and cleanup state for a rare case.
Rejected: Store.Watch on failed files.

### R59. A multibuffer's starting caret is placed once, then only the person moves it (lead, 2026-11-21, after rev5-fl2-box; replaces List.auto) [amended by R59a] {multibuffer}
At open the multibuffer records the caret's target (first excerpt, first line). Until that
excerpt lands, the caret sits in the first excerpt that has landed (a caret cannot sit in a
"loading..." notice). One `touched` flag, set at the single place the workspace receives person
events (keys, clicks, cmd-K, typing in a comment box; not pointer movement), ends this. When the
target lands and the flag is clear, the caret is placed there exactly once; after that nothing
moves the caret but the person. Also: a failed read stays failed until reopen or a change on disk;
a rebuild never re-acquires another file; every rig step waits on reads with a named timeout.
Removes: List.auto, per-frame re-placing, the selection comparison and its allow-list entry.
Rejected: caret fixed at open and never moved (conflicts with rev5's tests; a caret in a loading
notice); patching List.auto's arming rules.

### R58. The sealed guest trusts its own root (lead, 2026-11-21, under Piyush's threat bar "careless agents, not hostile"; after rev-guest8) [in force] {process}
Promise: the reviewer process (an external model as the unprivileged reviewer user) cannot read
anything but the snapshot, cannot reach anything but the model API, and what it returns is code,
read before it is run (R57a). Guest root is trusted; a guest whose root is lost is outside the
promise (README says so in one sentence). Guest exec streams go to files, shown only through
guest_text (removes the live raw stream). Out of scope, not fixed: raw C1 past macOS iconv in
guest_text, mtree passing the plain-tar check (both need guest root or are defence in depth).
Tests and text that defended against a hostile guest root are deleted. One fresh review against
this promise, then the guest item closes. Rejected: further rounds against a root-lost guest.

### R57a. Returned tests and scenarios are code (seventh manager, after rev-guest6/7) [in force] {process}
The promise is: nothing the guest returns acts on the host until the person, having read it,
runs tests. A returned zz_*_test.go can do anything when run, so scenario files are treated the
same (worded so in the run output and testrig/vm/README.md). testrig's path confinement (inside(),
acp flag allowlist, no .git parts) is defence in depth, not a promise. Further guest rounds only for
a host action without the person running tests. Rejected: sandboxing go test on the host.

### R57. The review guest returns new test files only (seventh manager, under R42, after rev-guest5) [in force] {process}
changed.patch may only add new files matching `*/zz_*_test.go` or `testdata/**/zz-*`; any edit,
delete or other path refuses the whole patch. Headers must match one strict pattern; the file list
is never truncated (refuse over a fixed count); everything stored in results/ on the Mac is already
cleaned. Reason: "hostile patch content" reopened twice (rev-guest4 git headers, rev-guest5 tab names,
gitignored paths, silent list cut, raw ESC on disk); reviewers only need to hand back failing tests.
Rejected: a fifth round of validator patches; a general patch the person applies by hand.

### R56. esc never deletes a comment draft (sixth manager, under R42, after rev-fl2-box) [in force] {comments}
esc with nothing typed cancels; with text typed it parks a draft. Deleting a draft is emptying it
(empty boxes vanish) or the tray's delete. Removes `Workspace.escKept` and the esc-esc delete,
which lost drafts twice in review (esc after typing in the file; esc-esc on an edited draft).
Rejected: clearing escKept on more events (patching the case).
R56a (lead, 2026-11-21, after fix-draft fd07c92): a line that already holds this person's draft never gets a second box
from the no-selection gesture (+, cmd-K); that gesture opens the draft, and a click in a visible draft puts the caret at
the click. A selection is an explicit "comment on this range" gesture and may start a separate range comment even on a
line holding a draft.

### R55. A mark is the person's statement and is never refused; the editor records how it was made (Piyush, 2026-11-21, from use: "it's a bit weird to do it this way because I can bulk mark frivolous stuff"). Replaces R36's refusal. [part 1 replaced by R115] {review}
(1) One click marks. If every row of the item had been painted before the mark, it is "reviewed";
otherwise it gets the existing distinct state "waived without examination", worded plainly in the
pane ("marked, not read"), with its own glyph, counted separately in the header ("12 reviewed · 30
marked unread · 4 open"). One key upgrades it by looking: jump to the unseen rows. Later scrolling
never silently upgrades a mark. (2) Bulk marking is a feature: a whole "same text as N" group, a
file, or every item with a tag/lane (e.g. documentation, formatting only) in one action; each item
records seen/unread the same way. (3) The review pane soft-wraps long lines by default (usability).
(4) Promise wording stays true: nothing is hidden, and the summary never calls unread items
reviewed. Removes: the refusal path, its messages and the red refused icon. Rejected: refusing a
mark until rows are seen (FASTLANE D's guided second click).

### R54. Language servers by setup (Piyush, 2026-11-21, after note 16 §13). Extends R53. [in force] {lookup}
(1) Bare Mac (default): one stock gopls session per repo holding every worktree as a folder, behind
our front, with idle-folder drop and a footprint cap (note 16 §4, §12). (2) Sandboxed or Linux
host setups (per-agent guests or containers): mount every session's worktree at the same path
and share GOPLSCACHE; never share a live GOCACHE between guests: clone a warm one per guest (note 16
§13, same-path experiment: stock gopls gets the patch's saving). (3) The cache-sharing patch stays
parked as research. Reason: §13 measured the same-path setup at the full patch's saving with no
upstream dependency; the bare Mac cannot remount paths. Rejected: shipping the patch; a live shared
GOCACHE (virtiofs locking untested).

### R53. Language servers: stock gopls, one session with all worktrees as folders (Piyush) [in force] {lookup}
Behind our small lookup front ("the solution works for us, at least reduces down"). The
cache-sharing patch stays parked as research (branch wt-share-2 in refs/tools-wt2; note 16 on
lsp-worktrees-clean). Stream B builds the lookup front after the multibuffer milestone.

### R52. Undo and redo, JetBrains style (Piyush: "lets do jetbrains style"; then "highlight serves the same purpose as flashing"). Consolidates and replaces R51 (3); R51 (1), (2), (4) stand. [amended by R60, R94] {undo}
(1) Store: one undo store per file; every person's group gets a sequence number shared across the
person's edits in the session; strict order; candidate set = the files of the view (file view:
that file; multibuffer: its files), chosen in one place in the code. A multibuffer holds no undo
state: Cmd-Z asks its files for their newest not-undone group by this person and undoes the one
with the highest number; redo likewise. Double undo is impossible by construction.
(2) Target in sight: one press undoes it; no animation.
(3) Target out of sight: the first press only navigates (scroll, expand an excerpt just enough,
or swap to the file with the way back when no excerpt holds it) and shows a steady highlight
(theme role) on the range that will change; nothing is modified. The second press (same command,
nothing else in between) undoes and removes the highlight. Any other action cancels the pending
state. Same for redo.
(4) A group spanning files is undone together from any of its files; if any member cannot be
undone cleanly, the whole group is refused, naming the file.
(5) No flash, no timers, no animation. A host or keymap option may turn the two-press off.
Tests: Piyush's walk-through (edit A and B in the multibuffer; enter B, Cmd-Z undoes B; back, edit
C, Cmd-Z undoes C; Cmd-Z again goes to A then undoes it, never touching B again), the edit made
in a part of B no excerpt shows (Cmd-Z swaps to B there), two-press cancel cases, and a
randomized model check of the construction.

### R51. Undo scope is the view you are in (Piyush: "multibuffer should feel 1 file-ish"; "thats the file and thats my cmd z"). Replaces the per-file default in note 06. [part 3 replaced by R52] {undo}
(1) In a multibuffer, Cmd-Z undoes the person's last edit anywhere in that view, in the order they
made them, whichever file; redo likewise. In a file view, Cmd-Z is that file's undo of the
person's edits, including edits made to it through a multibuffer. Agents' edits are never undone
by the person's Cmd-Z. (2) Consistency: an edit undone in one view is not undone again from the
other. Manager's reading (no new log): the per-file histories stay; a multibuffer's undo takes,
among its files, the one whose top person group is newest, so both views read the same stacks.
(3) Replaced by R52 (JetBrains-style two-press with a steady highlight; no flash). (4) Double-click an excerpt's
header (and a named command) enters that file at the same position, with a way back to the exact
place in the multibuffer. A randomized test mixes edits, undos and redos from both views against
a simple model.

### R50. External-model reviewers run only in a sealed guest (lead, after an external model escaped its snapshot) [amended by R50a] {process}
In the multibuffer milestone review, an external-model reviewer escaped its git-archive snapshot
(external_directory deny notwithstanding): its shell cloned the repo from GitHub, read the main
checkout and the opus reviewer's fresh commit, and reported those findings as its own. Rule:
external-model reviewers (any non-Claude model, Gemini included) run only inside a
guest holding nothing but the snapshot under review: no host mounts, no git credentials or ssh
agent, no .git history, network only to the model's API host. Only then do their findings count
as independent. Until that guest exists (a scripts/vm variant, low priority), opus reviewers
only. Past rounds that used that model, whose "independent" label is discounted (findings were
verified by failing tests, so the fixes stand): save review 10 (TestZZRev10DSLateRecovery...),
save review 12 (zz_rev12_ds_keptnote, failed-stays co-found), button/acp review
(zz_revbtn_ds_commentmark, zz_revacp_ds_agentstrip), multibuffer step-2 review (alias release
and keys-after-open co-found), the multibuffer plan cheap review, the multibuffer milestone
review (that run invalid, no credit), and the 2026-11-20 reviewer bake-off scores.

### R49. Lookup front rulings (lead, 2026-11-21) [amended by R49a, R49b] {lookup}
Decision. (1) Who starts gopls: only the server-side supervisor ("the front", note 16 §12), one
stock gopls per repo, started lazily on the first Go query for that repo and shut down after idle.
Never the editor client, never an agent; both reach gopls only through the front. (2) Stale
locations are never dropped and never silently remapped: a result is returned as computed, stamped,
and flagged Stale when the text it was computed against is older than what the caller has; the
caller may ask again. No position-mapping mechanism in v1. (3) Freshness is by sequence, not time:
the front numbers every file-change batch it forwards to gopls and stamps each answer with the last
batch number gopls had been sent, plus overlay versions for open (dirty) buffers; Stale is an exact
comparison of those numbers. Applied in notes 16 §4/§12 and 17 §3–§5, §10.1. Pending Piyush
(assumed for design, not decided): stock gopls, one session with all worktrees as folders, no
patch; the cache-sharing patch (note 16 §8–§10) is parked as research.
Reason. (1) note 16 §12 (agent's first call starts it) and §4/note 04 (off until clicked)
conflicted; one owner of the process is simplest. (2) A mapping mechanism would be a new risky
part, and a silent drop hides answers. (3) Time windows are the heuristic class that cost eight
review rounds on save (R35–R38); numbers compare exactly.
Rejected. The editor client or an agent starting gopls; note 04's off-until-clicked; "mapped
through the edits or dropped" (note 16 §12); note 17's `Sent`, the "Sent − 1 s" ctime window, the
W = 1 s bound and the `Clean` flag.

### R48 (was B-d). "Nothing is hidden" narrowed a second time (stream B third manager, under the lead's stop rule after review hide5) [amended by R123] {review}
Decision. (1) The promise covers the worktree's files only. Bytes inside any `.git` (directory or
file, at any depth, nested clones included) are never read for the review: not hashed, not counted
toward any size limit, never markable, never counted as reviewed or unreviewed, never a reason to exit
1. The review says once: "repository internals (.git) are not reviewed here". A hint may name changed
paths under hooks/, config, info/, config.worktree and modules/*/{config,hooks,info}, from names,
sizes and times only; it is best-effort and its absence proves nothing. (2) In review data a tab stays the
file's byte (the line stays Exact); every drawer draws a tab with a visible mark, with no condition:
dtreview show prints a mark, and the pane's renderer draws a tab glyph (stream A builds it). There is
no "exact tabs" mode. (Corrected same day: a first reading escaped tabs in the data, which made every
Go line with a tab a copy in the pane.) (3, after review hide6) The escaper promises that every held byte is shown and that whitespace,
control and invalid bytes draw distinctly; it does not promise that canonically equivalent or
confusable Unicode (NFC/NFD, compatibility characters such as U+212A, ligatures) draws differently.
"Never read" in (1) means never shown, hashed into the manifest, or counted as content: the git
object reader still reads the base (R22.2) and workspace hints read refs/config/HEAD names. Only a
path component byte-equal to ".git" is internals; a case variant is reviewed as ordinary content.
Reason: hide3-hide5 reopened the .git-unit class three times and the
whitespace-escape class three times; R22 pattern (narrow, make code refuse the rest) beats a fourth
patch. Removes: .git unit content sum and error fingerprint, meta-entry rescans, TabsAlike/ExactTabs
and its Check rule. Rejected: patching findings hide5-1..3 one by one; showing .git bytes.

### R47. Piyush's answers, 2026-11-21 (via the lead). R44-R46 are stream D's (host terminal shell env; no delayed tap moves the keyboard; keyboard ownership by reported cause). [in force] {mixed}
(1) Review order is a hint: accepted ("sorted order should be usually enough").
(2) Following a reference (cmd-click) from a tour or any view opens the target in a second view to
the side if two views fit; otherwise the current view swaps to it, with a way back to the exact
place. No peek for now.
(3) Key bindings: VS Code and JetBrains presets are the two first-class keymaps; vim later. The
embedded keymap API (named commands, host keymap, host-reserved keys win, live hints) is built by
stream D, touching ui/.
(4) Fonts and sizes come from the host like colours (extends R32): code face, prose face and sizes
are theme roles; our defaults are fallbacks. Note 14 q1/q2 closed.
(5) Concurrent edits: "git rules apply and agent has to fix the merge conflicts". Different parts
merge quietly; on the same lines the person's text stands and the agent resolves (it sees a
stale/changed signal and re-reads). Consistent with R39/R40a.
(6) Folding chosen by the person is in scope: ordinary code folding (function, block, excerpt);
in the review view the person may collapse any item or any "same text as N" group with one key,
and collapse state is theirs. What stays cut (R37) is the editor deciding by itself to hide
changes. Review data keeps groups addressable.
(7) Commenting must not depend on a key: while the pointer is over a line (text or gutter) a
comment button shows in its gutter; click opens the box on that line; drag down the gutter
comments on the range; with a selection, the button sits at the selection. Same in the window,
the embedded view and multibuffer excerpts; coexists with comment marks; no repaint on a still
pointer. Before the multibuffer.

### R37a. R37 follow-up (2026-11-21, Piyush's decision via the front; text from stream B) [replaced by R81] {review}
Retired 2026-12-07 (front, from the simplify-2 research pass, checked against the code): replaced by R81 (no demotion on editor). Its one condition, that a future demotion attempt must pass the 15 tests kept on `parked/fold-demotion` at 355556c, is a note for that branch and nothing in the code or tests relies on it (0 citations).
The 15 reviewer tests that require a fold to exist were removed from stream-b (review/reviewdoc
zz_review_fold_repeat_test.go, zz_review_fold2_repeat_test.go, zz_review_fold3_repeat_test.go,
zz_review_m3b_repeat_test.go, zz_review_m3c_repeat_test.go; names in REPETITION.md) and kept with
the fold and Mechanical-demotion code on branch parked/fold-demotion at 355556c. A future attempt
must pass these 15 (amending only those a later ruling changes, naming it) plus an independent
review that reopens no class.

### R46. The pane decides keyboard ownership by the cause the view reports, never by timing or toolkit internals (stream D manager) [in force] {input}
Reviews 3-5 of the Linux pane: inferring why the view took the keyboard from Fyne's private press
state broke Editor.Open after a drag; inferring it from a 1 s window after reactivation broke Open on
alt-tab and at start-up. Decision: giosurface reports each focus change with its cause (press in the
view, host call Focus/Open, keyboard Tab/shortcut, window re-activation retake, loss to host/WM), on
both macOS and Linux; the pane's rule is a table over (cause, the person's last press on the host
side, ordered by event, not clock). A host call and a press in the view always win; a re-activation
retake loses to a press the person made on a host widget during that activation. Rejected: wall-clock
windows, reading Fyne's private fields for decisions (allowed only to clear a held tap, R45).

### R45. A click gives the keyboard on button-down; no delayed tap may move it later (stream D manager) [in force] {input}
Linux review 2: Fyne's held tap (double-tap wait, ~300 ms) re-focused the terminal after the person
had already clicked into the editor, so typed keys (and an Enter) went to the shell. Decision: focus
moves only on the press the person makes; a tap Fyne delivers late never changes who has the
keyboard. Rejected: keeping it as a "known quirk" (keys running as shell commands is not a quirk).

### R44. The host terminal's shell gets the person's environment, not the launcher's session (stream D manager) [in force] {host}
Shell started like a terminal app does (login shell, $SHELL). Drop variables that describe the
process that launched the host rather than the person: agent session state (CLAUDECODE,
CLAUDE_CODE_*, CLAUDE_PID, CLAUDE_AGENT_SDK_*, AI_AGENT), terminal-program identity (TERM_PROGRAM*,
VSCODE_*, TMUX, SHLVL, __MISE_*, DIRENV_*), and, only when the host itself was launched by an agent
(CLAUDECODE set), GIT_EDITOR and GIT_ASKPASS. Keep the person's configuration (ANTHROPIC_*,
CLAUDE_CONFIG_DIR, EDITOR, CONDA_*; the login profile re-runs anyway). Reason: a `claude` started in
the terminal must not take itself for a child of the launcher. Rejected: an empty environment (loses
what the person exported before launching), a keep-list (breaks unknown tools).

### R43. A killed save is not recovered (third manager, under R42; ADVICE sent to the lead) [in force] {save}
Review 10 (opus + an external model) found the only R39 defects in the killed-save recovery (a young
leftover deleted by the next save though never brought in; a late recovery replacing text saved
after restart; an older leftover coming back over saved text). Unsaved typing is not journaled,
so recovery protected only the milliseconds of a save while losing the rest of a crash anyway.
Decision: no recovery; a save is atomic (the file is the old or the new text), and leftovers of a
killed save are deleted at the next open (R34 stays: never offered as text). Narrowed promise:
"a crash loses edits not yet saved", like any editor without a journal. A typed-text journal is a
separate, later feature if Piyush wants it. Rejected: fixing the recovery lifecycle by class
(adds a mechanism to RISK row 2).

### R42. Risky parts kept few (Piyush: "make sure risky parts are not common too. Complexity in software is worse for everyone."; lead's reading) [in force] {process}
(1) One short list, notes/RISK.md (under a page): the parts where data can be lost, two actors
race, or a written promise rests; each entry: package, the promise, why it cannot be simpler.
(2) Adding an entry needs a ruling; the first answer to a new risky part is to remove the need for
it (narrow the promise, delete the mechanism, pick the dumb version), as with save (R39) and
folding (R37). (3) A fix that adds a mechanism to a risky part says what it removes or why nothing
can be removed. (4) Each milestone reports the list's length and what stored state, mechanisms or
special cases changed in those packages. Reviews climb a ladder: cheap rounds first (opus, an external model, sonnet),
fix by class, repeat while a round finds something big; then one Fable review scoped to the risky
parts; a big Fable finding goes back to cheap rounds; never loop Fable; reviewers never authors.

## 2026-11-20

### R41. Search, references and language servers: grouped hits, one worktree per workspace (lead, from Piyush; text sent by B as "R38", renumbered) [amended by R49, R53] {lookup}
(1) Results are grouped by default: code, tests, strings and comments. Every hit carries a class:
test vs non-test by a per-language, data-driven rule (Go: `_test.go` and `testdata/`), string/comment
vs code by the token at the hit (Go scanner now; syntax layer later). Unknown language: all "code",
and said so. Classes and per-group counts are data in the result; ungrouped is one toggle away.
(2) A workspace is exactly one worktree root. Search, index and references never return hits from
another worktree of the same repo, nested (`.claude/worktrees/*`) or sibling. Index and caches are
keyed by worktree identity (HELLO's), not repo; per-blob results stored once per repo by content
hash; a worktree is a manifest plus a dirty overlay, so ten worktrees cost about one index.
Language servers: one per worktree root, results filtered to the root as a second guard; whether
one gopls can serve N worktrees is under investigation (note 16); no LSP process management until
it reports. Results say which layer answered. Tests without a display: no hits under
`.claude/worktrees` or sibling worktrees; the same symbol edited differently in two worktrees
resolves correctly in each.
2026-12-01 (amended): refs and definitions come from gopls alone, waited for; else a refusal that says why. The
index answers search and lists the candidates of a name gopls is not asked. Every answer still names its layer.

### R40. Edits under a reader: quiet automatic merge; tours adjust (lead, from Piyush) [in force] {mixed}
(a) Dirty buffer + disk change in different parts: merge automatically with a quiet note ("agent
changed lines 40-52", review key), no prompt. Same lines: the person's text wins, noted the same
quiet way. Prompt only if no merge can be made (file deleted, replaced by a binary).
(b) Tours adjust: once open, a tour stop pointing at code is a marker in the buffer (text/marker),
not a line number; edits by anyone move it. If the text in the stop's range changed since the tour
was written, the stop says so and can show before/after; never new code under the old explanation
as if nothing happened. A range that is gone keeps the stop, marked orphaned, with the original
quote. Reuse the comments' anchors and orphan reasons; no second mechanism. Tours not built now.
(c) A tour is a multibuffer (note 06): prose, code, table, list, image blocks in one scroll; each
code excerpt is a full view into the real buffer (expand context in place, go to definition,
comments, selection, undo, edits change the file); following a reference must not lose the
reader's place. Search results, references from an agent's message and the review view are the
same mechanism; the multibuffer is the next big item after save and the pane review.

### R39. The person's buffer wins every race (Piyush: "Reject the agent if there is a race. Agents are ultra fast at re reading, figuring out and retrying"; lead's reading). Replaces R35 and R38. [amended by R43] {save}
(1) Cmd-S writes what the person saw (atomic, hash-compared). Concurrent writer bytes the save
displaces may be lost; accepted: the agent re-reads and retries. (2) Writes that come through us
(ACP fs write, host route, patches) built on a stale revision are refused with a clear "stale,
re-read" error, never merged silently; cheap correctness, nothing depends on it. (3) The main case
on every route (ACP agents too write behind the adapter): direct-to-disk writers. Clean buffer:
reload from disk, again on each change; a torn intermediate is a transient, and zero-padded junk is
never offered as text (R34 stays). Dirty buffer: R40(a). (4) Delete the kept-copy / holder
machinery (leases, /proc and process scans, KeptDir, Tidy, the strip line); keep what is simpler
and already reviewed; net code shrinks. (5) One review by a non-author: does the person ever lose
their own typed text, and does the agent get an honest signal. Agent-side loss is not a finding;
review scenarios use a plain process writing the file on disk. Reviewer tests that assert the
removed machinery are retired by this ruling (listed in the commit that removes them).

### R38. Save: stop rule after review 9; ship the plain rule (lead) [replaced by R39] {save}
Nine reviews of save (R35); review 9 reopened two classes (a FUSE mount grants a lease while a
far-side writer holds the file; a key acting on a list position). Eight rounds is past R25's bar
(careless agents, not hostile file systems). Decision: every displaced copy that could still be
written is kept and counted in the strip; deletion happens only on the person's explicit action
(the copy is still shown before it goes); no automatic deletion rests on a holder check.
Exotic mounts (root writers on bind mounts, FUSE/network far-side writers, dead volumes) are
documented limits, not code. Keys act on the leftover the strip painted, by identity. No tenth
round on save; further work goes to the review pane, note 14's look and the loop gate.
Rejected: more holder mechanisms (leases, process scans) as proof for deletion.

### R37. Demotion narrowed; stop rule (front, on stream B's ADVICE after the second demotion review; text sent by B) [replaced by R81] {review}
Retired 2026-12-07 (front, from the simplify-2 research pass, checked against the code): replaced by R81 (no demotion at all; folds are display only; the demotion code is on `parked/fold-demotion`). Code that cites it says "nothing is demoted (R37, R81)".
A second Fable review of R36's demotion proof reopened three classes through siblings (comment
column, a statement joined onto a //nolint line, non-Go CRLF/BOM proved Mechanical, folds across
package/build tags/_windows.go, receiver type unprinted). Narrowed instead of patched: (1)
Mechanical only for Go: intra-line whitespace on comment-free lines with tokens and their lines
unchanged, and CRLF<->LF proved by tokens; everything else is a label shown in full; non-Go files
are never demoted. (2) A fold needs the same directory, package clause, build constraints,
file-name suffix and imports. (3) A fold promises same text, not same meaning: each place prints
its enclosing declaration header and the wording says names mean what they mean at each place;
values of names defined outside the change are not part of the promise. Stop rule: one more Fable
review of the narrowed proof; if it reopens any class a fourth time, v1 has no demotion at all (no
hiding Mechanical label, no folds; identical-text groups only labelled "same text as N other
places", never collapsed). No fifth round.

### R36. M3 restated: two promises, proofs only for demotion (front, on stream B's ADVICE after M3 review 3; text sent by B) [part replaced by R55, R81] {review}
Part retired 2026-12-07 (front, from the simplify-2 research pass, checked against the code): point 2 (demotion and folds need a proof and an independent checker) is replaced by R81 (no demotion). Still in force: 1 (a promise and a hint are two kinds of statement and never confused; `review/claim`, reviewdoc/doc.go), 3 (promotion rules coarse by class, no lists of cases; `gounits/errpath.go`, `wsfacts`) and 4.
Three review rounds of M3 (careless-agent ranking, R25) reopened four classes a third time (burial,
error-handling change, repeated-key identity, work only this clone holds); each fix had been a list
or a narrower count. Two findings were demotions (a fold over a moved unlock/close; reordered
`init`/`var _` proved format-only by the builder and refused by the checker). Restated, as R22 did
for the ledger:
1. Two promises, both visible in the review wording and never confused: "nothing is hidden" (every
changed byte is shown or inside a proven fold or Mechanical proof) and "ordered important-first"
(hints, may miss). A hint's miss never reads as a proof's failure, nor the reverse.
2. Demotion (Mechanical, repetition folds) is the only thing that can hide a change: it gets the
proof (builder plus independent checker) and the review rounds. A fold needs the whole declaration,
context included, to match under the bindings; otherwise no fold. Prefer under-folding.
3. Promotion rules are coarse by class, cheap, no lists of cases; one review for crashes and wrong
labels, none for completeness.
4. Model-assisted ranking stays a note; not built.
Rejected: patching case by case a fourth time.

### R35. A save never destroys bytes it has not shown (lead, after save review 4) [replaced by R39] {save}
Fourth Fable review reopened "content that held still 50 ms is complete" a third time: a writer
pausing mid-write had its half file merged; cmd-S renamed over it; the tail went to an unlinked
inode. Decision: no more timing heuristics (threat bar R25: careless, not hostile). The file
displaced by a save is deleted only when no process holds it for writing and it is unchanged
from what was shown (af38809: Linux write lease, macOS process table); otherwise kept and, once
it differs, offered. Bounds: (1) stop at this invariant; (2) leftovers live in one known place,
are removed once shown and dismissed or merged, and are never left in the user's tree after a
clean exit; (3) the notice is quiet (strip / gutter level), never modal, and only when the
displaced bytes really differ; (4) a reviewer who did not write it attacks with kill-mid-save
and writer-pauses-mid-write scenarios in the fast rig, no display. Cost accepted: a save takes
~41 ms (was 8). Rejected: longer intervals; writer cooperation only (TUI agents cannot be made to).

### R34. A torn temporary file is never offered as text (third manager, after a Fable investigation) [part replaced by R43] {save}
Reproduced: SIGKILL inside a `pwrite` on APFS can leave a temp file longer than the bytes
copied in (14 MiB of new text then 192 KiB of zeros; 2 hits in ~3000 kills under load). The
reviewer's oracle ("a leftover is a prefix of old or new") is stronger than the file system
promises; the product was wrong too: it offered that file and cmd-alt-T loaded the NULs.
Decision: a `-w` leftover is offered only if it hashes to the `new` named in it; anything else is
deleted at the next listing (4c86eb2). Cost accepted: true prefixes of large unsaved text are
deleted too. The reviewer test stays as written; it passes because nothing partial is offered.

### R33. Comments sit in a closed box below their range, not in a margin (lead, from Piyush) [in force] {comments}
"commented selection should be some highlight and right is usually where we have the author or
PR annotation from git. So below maybe in box, only open when I click the comment icon in the
gutter." So: a commented range always shows a quiet highlight plus the gutter mark with its
state; the text lives in a box below the range (a block between lines in the row tree), closed
by default, toggled by the gutter mark or a key with the caret in the range, opening without
moving the line under the pointer; several comments on one range share one box; an agent's
answer changes the mark and the queue count and never opens the box itself; the right margin is
reserved for per-line annotation such as blame (not built); the review pane follows the same
rule; the tray stays as the summoned overview. Notes 14 and 15 to be amended to match.

### R32. Theme from the host; pastel syntax by default (lead, from Piyush) [in force] {host}
Note 14 question 3: pastel syntax colours (option A) are the default. The host has themes, so
every colour, font and density value in `view/` and `ui/` goes through one `view.Theme` of named
roles (note 14 §3; role list agreed with stream D), replaceable at run time; no literals in
drawing code. Contrast is checked on apply and reported to the host, never auto-fixed.

### R31. The control protocol after stream C's attack on note 09 (lead) [in force] {wire}
(1) Every call honours its context: one writer goroutine per connection with a bounded queue; a
full queue is an error the caller sees, never a block. (2) HELLO and every reattach carry the
workspace id, the worktree root's identity and the base manifest id; a mismatch refuses the
attach. (3) One frame layer: JSON for requests, responses and notes, raw bytes only in data
frames; the hand-written field codec is dropped (200k-entry walk: 34.5 MiB JSON, 31 ms encode,
250 ms decode, vs 20.6 MiB). (4) Following R25, by default the server half builds both manifests
and sends the difference; the client fetches and hashes only changed files and holds the marks;
the coverage line says the base was read by the host. The client-verified reader stays as the
tested snapshot path. No ranged pack reader. Built in a7c5a1d. Doubt: worktree identity is the
root's inode, which changes on restore.

### R30. Tests go in the lowest layer that can prove the behaviour (lead, from Piyush) [in force] {process}
"If tests can run without an agent doing stuff or without a display, they should." Layers: A
server side, plain tests; B client sequences and state (scenarios in `testdata/scenarios/`, text
frames from `backend/textsurface`); C pointer-level events through the port with a deterministic
shaper; D real windows (Linux guest via `scripts/vm`, Apple `container` picked by measurement:
1.3 s start, 521 MB per guest; Lima behind `KAAGAZ_VM_RUNNER=lima`), and T4 the Mac display
only for what is Mac-specific. A layer D test carries a sentence saying why B or C cannot
prove it. Reviews enforce this.

### R29. R10 amended: risky tests run only inside the guest (third manager) [in force] {process}
On the Mac: no disk images, no non-APFS volumes. Risky tests (crash injection at scale, odd file
systems, disk images, loop mounts) run only inside the `scripts/vm` guest.

### R28. Streams own directories; the integrator merges (lead) [in force] {process}
A (client, integrator): `port/`, `view/**`, `ui/`, `cmd/dt`, `testrig/`, `scripts/`,
`testdata/scenarios/`, `wire/` (agreed with B: no separate `control/`). B (server, libraries):
`review/**`, `cmd/dtreview`, `comments/`, `agentport/**`, `text/**`, `sumtree/`, `syntax/` (path archived and gone 2026-11-27),
`index/`. C (design): `notes/design/`, `proto/` (`proto/textview` archived and gone 2026-11-27). D (embedding): `backend/**`,
`cmd/miniharness`, `spikes/embed` (path archived and gone 2026-11-27), `embed/**`. Streams send "MERGE <branch> <commit>"; a merge
touching another stream's directories is refused and reported to the lead.

### R27. Both editor halves are libraries that take a transport (lead, from Piyush) [in force] {host}
The host is itself client and server. The editor client (views, buffers, marks) embeds in
the host client; the editor server (files, change events, ledger inputs) in the host
server; the protocol is frames over a byte stream the host supplies. Our own transports
(`wire/inproc`, `wire/sock`) serve standalone `dt` and tests. `dt open` in a remote terminal
reaches the server half's socket and is forwarded over the same stream. Views (plural, each
opened by one call and addressable by the host) are kept separate from the window that holds
them. Two windows tied by env vars came first; in-process embedding works on macOS (spike,
note 11) and is now stream D's.

### R26. Three routes to an agent (lead, from Piyush 2026-11-20) [in force] {host}
Piyush: "Agent connection is through ACP, TUI and/or [host]." So no single holder. `agentport`
must serve three deliveries behind one interface: ACP directly (adapter exists), the host
(it holds the session; the editor hands it a batch), and a terminal agent (a batch rendered as
plain text and delivered by the host typing it into the session's terminal, or by clipboard
when nothing else exists). Delivery state must be honest per route: a text sink can never
confirm arrival, so it ends at "handed over", not "delivered". Answers come back only on routes
that can carry them.

### R25. Threat bar is sloppiness, not malice (lead, from Piyush 2026-11-20) [amended by R25a] {process}
Assumed setting: no session snapshot exists locally; a host gives each agent session a separate
worktree; agents may be cheap models that "can make mistakes"; work can be lost back to the last
commit and push, which agents do often; there are few other guards. He asked why the snapshot question mattered.
Ruling: the default bar is an honest but careless agent. Default base = the commit the session's
worktree was created from, supplied by the host (source B wording stays as written). The
hostile-proof snapshot (source A) stays available and tested but gets no more adversarial review
rounds unless Piyush raises the bar. Review effort moves to what careless agents actually do:
untracked and ignored files, generated files, changes outside the stated task, partial commits,
work left uncommitted or unpushed, very large changes. Changes outside the worktree are the
host's concern, not the ledger's; say so in the output. The lead over-invested in the hostile
case (six rounds); the manifest design that came out of it is kept because it is also the simplest.

### R24. Input method after view review 4: suspended cursors change only on commit (manager) [amended by R91] {input}
Review 4 showed composed text applied twice to suspended cursors when it joins the cluster
before the caret, a stray composed character at every cursor when an agent edits during
composition, and cancel deleting the selected text under every cursor. The fix gives each
suspended cursor a slot (what was typed there and what it replaced), moved through every edit
by anyone; commit writes the final text into each slot, cancel restores it. Ruling: the MAIN
cursor follows the platform exactly (on macOS a composition over a selection replaces it at
the first key, and cancel does not bring it back; an agent edit during composition ends the
platform's composition), because the recorded traces are the platform's behaviour (R17).
Suspended cursors follow R7: nothing they show is final until commit, and cancel leaves them as
they were. The asymmetry after cancel (main selection gone, others restored) is accepted and
visible; Piyush may rule otherwise after the keyboard pass. While several cursors compose, an
agent's edit is held from Gio until the composition closes.

### R23. Ledger after review 6: R22 holds; fill the gaps it named (manager) [part replaced by R117; amended by R48, R104] {review}
Part retired 2026-12-07 (front, from the simplify-2 research pass, checked against the code): the full permission bits, the top `.git` as a unit and "the editor uses the session snapshot as its base" are replaced by R117 B (the snapshot store and the permission-bit code are deleted). Still in force: the state folder may not be inside or reachable from the tree (`changeset.StateOutside`, used by `embed/session.go`; tested in `changeset/r23_test.go` and `ui/r23_test.go`), and any name resolved through refs is said on the base line (`review/claim`).
Review 6 (Fable) attacked R22's two claims separately and found 9, none against the design:
the walk, recheck, shown-equals-hashed, NFC/NFD, FIFO, gitfile repoint and hard links held.
The gaps are where the code says less or more than R22: (A) a `-state` inside the tree is
accepted when spelled through a symlink or another case; only the owner-exec bit is in the
manifest; the top `.git` is skipped; `verify`/`ignored` omit the "outside the claim" line.
(B) a nested `.git` unit has a constant id so marks survive its rewrite; `-target NAME` goes
through refs unsaid; README still describes a refs default and 16-digit prefixes; the editor
(`ui/`) defaults to refs HEAD and says "proved complete" with no source named. Decisions:
- The state dir is compared to the tree by resolved real path and by the volume's case rule;
  inside (or reachable from) the tree = refused.
- The manifest records the full permission bits (setuid, setgid, sticky, all rwx) and type.
- Under (A) the top `.git` is one opaque unit like a nested one (hashed whole, never parsed);
  under (B) it stays outside the claim and every command says so, `verify` included.
- Every unit id is a hash of its content; no constant ids.
- Any name resolved through refs is said on the base/target line. The editor uses the session
  snapshot as its base and names the source in the review title; with only a repository base it
  says "as far as the repository is honest", never "proved complete".
No ADVICE sent: none of this changes R22 or ARCHITECTURE.

### R22. The ledger compares content manifests; the claim is stated per base source (front, on manager's ADVICE after review 5) [part 2 replaced by R104, R117; part 1 replaced by R119; part 3 replaced by R119; amended by R104, R107] {review}
Part retired 2026-12-07 (front, from the simplify-2 research pass, checked against the code): point 2 (the claim stated per base source; the hostile-proof snapshot as source A) is replaced by R104 ("as git reports it"; "proved complete" withdrawn) and R117 B (the session snapshot store is deleted, every review has a repository base). Still in force: 1 and 3 (the manifest as the data model, submodules and nested `.git` as units), which still describe the walk and manifests that stay until R117 B piece 3c deletes the walk, and then retire; 4 (full SHA-256 identity, prefixes only for display; cited by ledger, index/workspace and view/composite), 5 (a file is read once and rechecked; "changed during scan", used by the git-list path in `changeset/fromgit.go` and `refresh.go`) and 6 (every loop over untrusted structure is bounded). Cutting 4 is a separate proposal, not made here.
Review 5 (Fable) broke "always correct" a fifth time (submodule edits as two blob ids with exit 0,
16-hex mark prefixes a 2^32 birthday search, mmap move mid-walk unseen, refs as default base,
planted `git init` dropping the snapshot, self-delta pack hang). Five rounds say the promise was
stated over the wrong object. No fifth patch round. Restated:
1. Truth = comparison of two file trees by content. A base is a manifest: path → type, mode,
   size, full SHA-256, plus the manifest's own hash. The working side is a manifest from our
   walk. The ledger = difference of two manifests + bytes to show hunks. No git in that path.
2. The first output line names the base's source. (A) reviewer-held snapshot, taken by the
   client at session start, kept where the agent cannot write: full promise against a hostile
   agent. (B) from the repository (commit id, ref), built with our object reader: promise is
   "as far as this repository's object store is honest"; refs are never a default base under
   any hostile-bar flag; exit codes and wording never say more. (B) is not made hostile-proof;
   DECISIONS and README say so.
3. Nested repositories and submodules are directories of files. Each `.git` is one opaque unit
   ("repository metadata changed"), hashed whole, never parsed, never stops the walk, never drops
   or redirects anything.
4. Identity is full SHA-256 everywhere (marks, units, waivers, cache keys). Prefixes only for
   display.
5. A file is read once into hasher and diff input together; if size, ctime or a second hash after
   the walk disagree, a "changed during scan" atom that cannot be marked. Stat never decides equality.
6. Every loop over untrusted structure is bounded with a visible "cannot review" outcome.
Review 5's 11 tests are kept; those that assumed the old promise are rewritten to assert the new
wording, each listed below with why. ARCHITECTURE's Diff truth row changed. Open for Piyush: can
the host take the session-start snapshot, and where does the client keep it?
Rewrites when the rebuild landed (commit d2cd895; all 11 review-5 tests pass byte-identical):
- review 4 `RefNameEscapesReachTerminal`: the ref is named with `-base` (refs are no longer a
  default base), the escape assertion unchanged.
- review 3 claim test: `Snapshot(.., SessionRef)` became `TakeSnapshot(..)` (API gone); same check
  that no repository-configured command runs.
- review 3 oracle: expands submodules into their files (also from `modules/` of a linked
  worktree's common dir) and counts each `.git` as one unit; it reads more than before.
- `units()` helper in cmd/dtreview main_test.go accepts list exit 1 (a submodule whose old blob
  is gone now correctly exits 1).

### R21. `RowAt` names only rows that exist; `At` names blocks (lead, on manager's ADVICE, 2026-11-19 evening) [in force] {view}
Review 2's model test asserted `Exact.RowAt(y)` equals `At`'s (line, row) for every y, blocks
included. Review 3 showed that for a block over lines with no rows (a widget hiding a range)
that names a row which does not exist, and the view's callers (`Editor.hit`, `setScrollU`)
index the row they are given. Review 2's model was wrong on this point: it treated `RowAt` as
a second spelling of `At`, but `RowAt` answers "which text row", and inside such a block there
is none. Rule (rowtree DECISIONS 27): the block's line, row 0, if it exists; else the last row
above; else the first below. `At(LineTop(i)).Line == i` always, and `LineAt(LineTop(i)) == i`
whenever line i has a row. Widget hit-testing goes through `At`. The review-2 comparison is
amended to assert exactly this rule for rowless-line blocks (not skipped); equality holds
everywhere else; a view test drives both callers with a y inside such a block.

### R20. Which models build and survey (lead, 2026-11-19 afternoon) [in force] {process}
`model: opus` for building, fixing and reviewing, `model: sonnet` for surveys; in-flight work
lands only if close, otherwise it is parked so `editor` builds and passes. The manager stopped
after the loop landed; the unreviewed pieces are listed on the board and queued.

### R19. How the loop is put together (manager, with the loop builder) [part replaced by R40] {process}
- The agent's work reaches the editor the way real agents' work does: a write to the file on
  disk. `Document.MergeDisk` brings a disk change into the open buffer as an edit by the Agent
  actor through a three-way merge against the last content both sides knew; it refuses on
  contact with unsaved typing and shows CONFLICT (take the file / keep mine), never a silent
  merge. This is new code in the save path and is NOT reviewed.
- The review pane renders the review document as flat read-only text (`docview.NewFlat`) with
  line backgrounds. Rejected for now: multi-item painting in the view (right, but it collides
  with the view fix rounds; queued for later).
- The session base is the commit at HEAD when dt starts, read without spawning git.
- In the product a panic in a frame is recovered and logged; in tests it is fatal (Strict).
  A later reader may dispute this: it keeps the hour alive, and it can hide corruption.
- The demo runs on copies under the user cache directory; with a FILE argument the stand-in
  agent writes into that file's real repository.
- The view's input-method tests now replay traces made by running our frame code on Gio's real
  input router with Gio's `app/ime.go` copied verbatim for the rig (test-only, SHA-pinned, Gio
  is MIT/Unlicense). They were not recorded from a keyboard; `DT_IME_TRACE=file` records real ones.

### R18. Short sittings: the end-to-end loop comes first; reviews are rationed (lead's direction; manager) [in force] {process}
The owner reviews in short sittings: output must be readable in one. Priority: a runnable loop in `cmd/dt` (edit, comment,
batch to the fake agent, agent edit arrives, review document in a second pane, marks), then the
hardening queue, then the notes. The loop lives in a new `ui/` package (panes, comment
box, review pane) composed of `view.Editor`s, as ARCHITECTURE's `ui/` row says; `view/` gains
only what `ui/` cannot do from outside. Time was short when this was written,
so pieces that cannot get an independent review in time are labelled "not reviewed" on the
board rather than reviewed thinly. Nothing built here may block note 11 (references in two
tiers, a symbol index without a language server): the review pane and comment anchors address
text by (document, byte range, content hash), which that work can reuse.

### R17. View after review 3 (manager) [in force] {view}
- The input-method tests modelled the platform by hand and missed that Gio follows every
  insertText and setMarkedText with a selection echo, which collapsed several cursors to one in
  the real window. Rule: the backend records its real call sequences (a trace of the port calls
  for typing, composing, cancelling) and the view's IME tests replay recorded traces. A selection
  echo that equals what the editor last reported is a no-op.
- No quiet fallbacks: `suspend` giving up, `snapCut` falling back to a rune boundary and deferred
  tree refusals each either succeed or surface an error state that a test can see.
- Cuts are at extended grapheme cluster boundaries always (flags, jamo, one huge cluster is one
  piece however long).
- Per-edit work may not grow with what has been seen (`Editor.lines` pruned; renumbering bounded).
- A written budget that review cannot reproduce is corrected in DECISIONS.md to the measured
  number or fixed; the 500 MB first frame (689 ms on the UI thread) is a known defect until
  fixed, and is listed in the hour's notes.
- R6's checker follows types into other packages and floats.

### R16. Ledger after review 4: nothing in an object is an instruction; all work is bounded (manager) [in force] {review}
Review 4 broke the claim without git: a `kaagaz-extra-tree:` trailer in the base commit message
was believed (our own feature, an agent-authored commit could hide files); the stat cache gave a
false "unchanged" (mmap writes leave size and times alone); two unbounded loops over
agent-written data hung silently; strings from `.git` reached the terminal raw. Decisions:
- The base is a tree. Nothing read from a commit message, a ref, or any object content changes
  what is compared. The extra-tree mechanism moves to the reviewer's own state (client-held), or
  goes.
- Stat data is never evidence of sameness. `status`, `list` and `verify` hash content. A cache
  may only be keyed by content already hashed in this run.
- One global deadline and one work budget cover a whole Load (every parser and loop over
  agent-written data draws from it: ignore matching, nested repositories, deltas). Exhaustion is
  a visible "cannot review" atom and a non-zero exit. The ignore matcher is linear-time.
- Exit code 0 means "everything was examined and said so" for every command.
- One function prints every string that came from the tree or `.git`; it escapes controls and
  bidi characters.

## 2026-11-19

### R14. Ranking never demotes without proof, and the completeness check may not share code with the builder (manager) [part replaced by R81] {review}
Part retired 2026-12-07 (front, from the simplify-2 research pass, checked against the code): the second half (the completeness check may not share code with the builder) is replaced by R81, which deleted the second checker. Still in force: the first half (a path, a name or an unreadable or binary state can only promote; invisible and look-alike characters are escaped visibly), tested by `TestRankNeverDemotesWithoutProof` in review/reviewdoc.
Review 1 of `review/reviewdoc` showed a path alone (`test_token.go`, `CMakeLists.txt`) or one
NUL byte could bury a change in the last lane, and that `Check` reuses the functions it checks.
Decision: a path, a name or an unreadable/binary state can only PROMOTE. The only demotions are
ones re-proved from bytes, and a proof never overrides a suspicion on the same item (EOL-only
change of a Makefile stays up). Suspicion rules look at the added side on its own. `Check`
re-derives hashes, mechanical proofs and mark eligibility through a second, independent
implementation. Invisible and look-alike characters are escaped visibly in review text.
This is ARCHITECTURE's Ranking row applied, not changed.

### R13. Note 09 after the attack: in-doubt set; honest limits on marks (manager; part ESCALATE) [part replaced by R106; amended by R31] {wire}
The attack on note 09 broke six promises. Decisions:
- The client keeps `(seen, disk, in-doubt set)`: every unanswered write's hash and revision.
  When disk content matches no known revision and no in-doubt write, the client ASKS; it never
  diff-merges its own lost-reply save back in (that duplicated the user's lines). The server
  memo of completed writes is deleted.
- "Already done" is defined only for content writes. Commit, create and rename get their own
  rules or are not retried automatically.
- Polling stats the target, not the link. Time since disconnect uses wall time and treats a
  sleep as a disconnect.
- Marks cover exactly the bytes the client fetched and hashed, for a base id the client holds;
  the server never resolves a name on the truth path. "Green" means "what you reviewed", not
  "what is on that disk now"; the view says when it last checked.
- ESCALATE (already question 1): in LOCAL mode an agent with the user's uid can rewrite the mark
  store. No file-level design fixes that; it needs the keychain, another user, or accepting an
  honest-machine bar locally. Nothing claims otherwise until Piyush rules.
- v1 scope cut: no ssh ControlMaster handling, no systemd runtime dir, no mirror codec.
The ruling to serialise in local mode stands (codec 33 ns, session round trip 0.88 µs measured
by the attacker).

### R15. Save, final shape after the attack (manager) [amended by R39, R43] {save}
The attack on note 10 broke seven promises of it, all in the parts that try to help.
Decisions:
- Keep the swap on APFS (and Linux filesystems with RENAME_EXCHANGE): plain rename would make
  each race a silently lost agent write, and agents writing while the human saves is the normal
  case here. Measured gap-hit rate is about 5e-4 per commit per foreign write per second.
- An unexpected displaced file is kept under a findable name and REPORTED. It is never merged
  into the buffer automatically. The user gets compare / take theirs / keep mine.
- `Already` (current == new) syncs before it answers.
- Temp is written under a "writing" name, synced, renamed to a "complete" name, and only a
  complete temp bound to our open descriptor is ever committed. A partial temp is never taken
  for displaced content. Leftover handling skips temps younger than a stated age and temps
  another live instance holds.
- No automatic in-place mode. When the file cannot be replaced (read-only directory, hard
  links, deny-delete ACL), save REFUSES and offers an explicit, labelled, non-atomic overwrite:
  still conditional on the hash shown, and only after a complete synced copy of the new content
  exists under a findable name, which the next open offers if the overwrite was interrupted.
- External-change hints are returned only after reading the new file back; small open files are
  hashed on every poll.
- The fault-injecting fake is diffed against real APFS behaviour in a test. No disk images (R10).

### R12. Save design (note 10): one conditional `Replace`, refuse, never swap back (manager) [amended by R15] {save}
`Replace(name, expect, new, content)` is the only mutation. Temp file with a fixed-length
findable name, full sync, one commit call. On APFS the swap is used only to learn what was
displaced: proven-old is unlinked, anything else is kept and shown. Unreplaceable files are
written in place behind a recovery record that the next open reads. A retry is recognised by
`cur == new`. Under attack now; no code until the attack is answered.
Open inside the design: whether "Displaced" is acceptable to a user or plain rename with a
stated window is simpler and good enough.

### R11. Row tree refuses states it cannot answer; it does not saturate (manager) [in force] {view}
Total height is capped at 2^53 units and checked on every edit; an edit that would exceed a
limit, or put hidden lines under a header with no row, returns the tree unchanged with `Err()`
set. Five reviewer tests assert the old saturating contract or the float contract and contradict
the four that found the bugs; the fixer left them failing rather than edit them. The next
independent reviewer adjudicates them; until then they stay uncommitted.
Rejected: clamping (queries disagreed once sums saturated).

### R10. Machine safety: no disk images, no exchange on non-APFS volumes (lead) [amended by R29] {process}
A reviewer's `renamex_np` probe on a FAT image hung in the kernel (PID 20177 unkillable,
/dev/disk8 stuck until a reboot). No agent mounts images or runs exchange on foreign
filesystems here again. Such cases are simulated through the `filestore.Store` interface.
Nobody tries to kill or detach the stuck process.

### R9. Ledger truth path never asks git (front; manager agrees) [replaced by R104, R117] {review}
Retired 2026-12-07 (front, from the simplify-2 research pass, checked against the code): replaced by R104 (the review may run git, guarded; "keeping our own walker beside git" rejected) and R117 (git's list and blob are the source; the object reader is deleted in B). The blocking-read guard and bounded work it also named stay in R16. `review/changeset`'s TestNoExec (the package starts no program; git's list is passed in) still holds as a layering fact, and its "(R9)" comments now cite a retired ruling.
Three review rounds each found git itself as the leak (config-driven filters, object format
swap, submodules). Decision:
- Own object reader: loose and packed; id format fixed by the length of the base id the
  reviewer supplies; every object hash-verified (collision-detecting SHA-1, or SHA-256);
  strict tree parsing that rejects duplicate, unsorted and unsafe names.
- `status` and `verify` never spawn git. A git cross-check, if kept, runs only on a private
  copy the agent never wrote config into.
- A gitlink is an entry like any other: its working side is whatever is on disk; missing or
  unreadable is a change.
- Every blocking read gets a type check first (no FIFOs, sockets, devices) and a timeout. A
  hang, refusal or missing object (shallow, partial clone) is a visible "cannot review" atom,
  never silence. Views show counts for every collapsed group.
Reason: a verifier that executes or believes the reviewed party is not a verifier. It also
matches note 09 (R5): the client builds the ledger from hash-verified objects, so the reader
is needed anyway and the server becomes an untrusted supplier of bytes.
Rejected: hardening the git invocation again (config scrubbing lost three times).
Cost accepted: pack/delta/index reading is ours to maintain; alternates and multi-pack-index
must be read or reported as "cannot review".

### R8. Save: paper design first, simplest refusing design (lead; manager agrees) [in force] {save}
Exchange-and-undo lost data in two rounds. Decision: the save path is designed as a state
machine in `notes/design/10-save.md` with every crash point and every concurrent-writer
interleaving enumerated, attacked by a second agent before any code. Preference order: a
design whose failure mode is "refuse and tell the user" beats one that repairs. No undo of a
completed filesystem step. Temp files have a findable name and are cleaned or offered at next
open; no journal unless something reads it. Every mutation is compare-and-set on content hash
(same rule as note 09), so "force save" is a conditional write against the hash the user was
shown. Reads type-check first (FIFO hang).
Rejected: patching the exchange path a third time.

### R7. Input method with several cursors: main cursor only, others visibly suspended (manager) [amended by R24] {input}
The lead offered two choices. Decision: composition applies to the main cursor only; while a
marked range exists the other cursors are drawn suspended and receive nothing; on commit the
committed text is inserted at every cursor as one transaction (one undo step); on cancel
nothing changed anywhere. The other choice is made impossible: there is exactly one marked
range in `positions`, and no code path replaces "N bytes before the caret".
Reason: the platform input method knows one marked range and one candidate window; mirroring
half-composed text at N carets means N marked ranges the platform cannot see, which is the bug
class of both reviews. This is also what the user sees in other editors that get it right.
Rejected: per-cursor marked ranges (more state, no user benefit until commit).

### R6. One position model is enforced by a test (lead) [in force] {view}
A test fails the build if any struct outside `positions` holds a buffer offset or a selection
index across a frame (`dragState.idx`, the status strip, save's disk-change flag were the
escapes). Implementation: a go/types walk over package `view` with an explicit allow-list of
types, not a naming convention.

### R5. Client/server split (note 09) (manager; ESCALATE the ledger part) [amended by R31] {wire}
- Carrier: system `ssh` stdio to `dtserver proxy`, bridged to a detached daemon; own
  multiplexing with credit windows. Rejected for v1: QUIC/TLS (own auth and NAT story).
- Encoding: own length-prefixed frames with protobuf-compatible tagged fields. Rejected:
  JSON-RPC (cost, no streams), gob (Go-only, unstable), gRPC (dependency weight).
- No replay buffer on the server: the client holds everything needed to rebuild a session, so
  reconnect and server restart are one path. Notifications are state, not an event log.
- Every mutation is compare-and-set on content hashes. Open files are always polled as well as
  watched.
- Local mode serialises too (measured 58 ns per message), so one code path is literally one.
- LSP: document mirror on the server, not a full relay.
- ESCALATE: the client builds the ledger from hash-verified objects and holds the review
  marks; there is no server-side mark store. ARCHITECTURE says the ledger lives with the code.
  The promise "marks out of the reviewed machine's reach" forces this; it is consistent with R9.
Status: written, not yet attacked. Nothing is built on it.

### R4. Markdown flows versus the composite document (manager; one part ESCALATE) [in force] {markdown}
Two questions were tangled.
1. Flows (joining hard-wrapped source lines for display) are layout inside one item. A markdown
   file tab is one buffer and one item. No conflict with note 06. Ruled now.
2. Who stores owned prose in durable `.doc.md` / `.tour.md` (one text buffer agents edit, note
   07 §7.1, versus block patches with a proposal queue, note 06 §4.4) is a real contradiction.
   Deferred to M4. ESCALATE when M4 starts; nothing built before then may assume either.
Kept open by rule: a display row is not 1:1 with a source line; `view.Item` may become a window
onto a buffer shared with other items; layout goes through a seam "line range → rows, heights,
caret rect, hit". Still missing in `rowtree` for flows (not to be built now): per-row heights
within a line, a bulk setter of differing wraps, a re-lay-before-paint contract after `Splice`,
block placement on zero-row lines, folds with zero-row headers.
Rejected: adopting 07 §7.1 now; one buffer per paragraph; a row-keyed tree.

### R3. Pre-input-method key hook: NSEvent local monitor, no Gio fork (manager) [in force] {keys}
Verified in Gio 0.10.3: `keyDown:` drops the key code and `interpretKeyEvents:` runs first.
Experiment built in `backend/giosurface/keyhook/` (half a day; 18/18 self-test checks with
synthesized events): the monitor fires before Gio with the key code; a consumed key reaches
neither Gio's edit nor key events; a passed key behaves normally; with marked text the hook
passes everything.
Decision: the monitor is the default path for modal layers. A fork is the fallback; an own
Cocoa layer only if both fail (that would be ESCALATE). Note 08 corrected: vim needs pre-IME
delivery plus translation through the ASCII-capable layout, not physical-code bindings.
Port sketch (not built): `Stroke` gains `Code`, `Repeat`, left/right alt;
`KeyFilter.Claims(Stroke) Claim` called synchronously before the text system and never while
composing; a capability report so layers degrade honestly. The callback runs on the main
thread and must not wait on the window loop: the claim decision reads mutex-guarded state.
NOT proven: dead keys, CJK, press-and-hold popup, Option characters, real key repeat
(synthesized events bypass the input method). Needs a person at a real keyboard: README sections A-D.

### R2. `Heights` speaks integer units, and the row tree is the only implementation (manager) [in force] {view}
`view.Heights` uses `Units` (int64, 1/64 px) and row queries; `Uniform` is a test double.
Reason: float accumulation gave wrong `At(y)` in review 1; float32/float64 mismatch in review 2.
Soft wrap is off by default. Scroll anchor keeps the first visible row steady when estimates
of unseen lines are corrected.
Known weak points accepted for now, to be attacked in review: lines over 4096 bytes wrap per
rope chunk (ugly, history-dependent); breaking is not UAX #14; unseen lines estimated at 1 row.

### R1. Delivery of a comment batch is at-most-once with a visible "uncertain" state (manager) [in force] {comments}
A dropped connection mid-send gives `uncertain`, never an automatic resend; the human chooses
Retry (may duplicate) or Abandon. Reason: ACP gives no idempotency key, and a duplicated
instruction to an agent can do damage twice, while a visibly unsent one costs a click.
Rejected: at-least-once with dedup by content (the agent side cannot dedup).
Which side holds the agent connection stays behind `agentport.Port` (Piyush's question 1).

# 02 — Diff review: always correct, most important first

Status: design study, 2026-11-18. Nothing here is implemented yet. Requirement (Piyush): "diff view being force correct but ordered by important stuff first".

## Summary (read this first)

1. **Two layers that never mix.** The **Ledger** is the truth: a byte-exact, machine-verified set of change atoms. The **Lens** decides order, grouping, narrative and collapsing. The Lens may *permute and annotate* atoms. It may never *drop or rewrite* one. Every view is a permutation of the Ledger plus counted placeholders.
2. **Line diff:** our own Go implementation. Histogram diff on interned, whitespace-normalised line keys, with a Myers fallback. Then the Haggerty indent-slider heuristic, then character/word inner diffs. A deadline degrades the result to a *coarser* diff, never a *wrong* one (VS Code's `trivialTimedOut` pattern). After every diff we check `Apply(base, hunks) == target` byte for byte. VS Code only samples this check; we run it always.
3. **Structural (tree-sitter / go/ast) analysis is an annotation layer only.** It maps hunks to symbols, classifies them, and feeds ranking. It never decides which bytes are marked as changed.
4. **Review unit = the change to one symbol.** That is all hunks inside one function/type/const block, or the bare hunk at top level. Units are grouped across files into logical changes.
5. **Ranking is deterministic, explainable lanes, not one magic score.** The lanes are Decisions, Logic, Tests, Verified-mechanical, Opaque. Each unit carries "why" chips built from named signals.
6. **Demotion needs proof; promotion needs only suspicion.** A unit lands in the collapsed *Verified-mechanical* lane only if a verifier proves the class (whitespace-only, moved-only, rename-only, generated-and-regenerable, lockfile, repetition-of-template). Model or agent opinions can **only promote**.
7. **Repetition:** the same mechanical edit applied N times shows once, with a bindings table. Members are verified to be exact instances of the template. **Near-misses are pulled out and promoted**, because the one that differs is usually the bug.
8. **Agent tour sits on top:** the narrative orders and explains units by ID, and the Ledger appends everything the tour skipped. Agent claims ("just a rename") are checked by verifiers. A mismatch is a red flag that promotes the unit.
9. **Reviewed state is keyed by a content fingerprint, not by line numbers.** It survives the agent's re-edits when a unit is unchanged. A changed unit returns as an *interdiff* (what changed since you reviewed it), not as the whole hunk again.
10. **Ship first:** a verified diff core plus fuzzing, a multi-file unified list with keyboard flow, mark-reviewed, coverage bar, and range comments batch-sent to the ACP session. Ordering comes next, then repetition, then tours.

---

## 0. Framing

The scarce resource is reviewer attention. The two failure modes are opposite. **Burial** is when the decision that matters sits on line 2,400 of path-sorted output. **Hiding** is when a "smart" view collapses the line that was the bug. Most "AI review" products optimise against burial and silently accept hiding. Cursor Bugbot, for example, skips oversized files (https://cursor.com/docs/release-notes/bugbot). Plain diff viewers do the reverse. The design below treats hiding as a correctness bug, with property tests. Burial is treated as a ranking-quality problem, with heuristics and calibration.

Evidence that order matters:
- "Breaking the Alphabet" (ICSE 2026; arXiv 2609.04207) surveyed 1,355 developers. Alphabetical order suits about 10%, risk/criticality-first is the most requested order, and 66% want custom order.
- An earlier study (arXiv 2306.06956) found that files shown earlier get more review comments.
- SmartBear/Cisco: defect discovery collapses beyond roughly 400 LOC per review and roughly 500 LOC/hour (vendor study: https://smartbear.com/learn/code-review/best-practices-for-peer-code-review/).
- Agent PRs often get little real review (arXiv 2605.02273).

These citations come from search snippets and the papers were not opened. Treat the numbers as directional.

```
 base snapshot ─┐                      ┌─> Lens: lanes, groups, order, tour, why-chips
                ├─ diffcore ─> Ledger ─┤
 target tree ───┘   (verified)  (atoms,├─> Views: review list, editor gutter, tour doc
                                 state)└─> Coverage: reviewed/acked/unseen counts (gate)
```

---

## A. Correctness layer

### A1. Inputs: bytes, not strings

- Work on `[]byte`. A **line** is a byte span that *includes* its terminator (`\n`, `\r\n`, or a lone `\r`). The last line may lack one. Line terminators are therefore part of line identity, so CRLF↔LF and "no newline at end of file" are ordinary, visible changes, never special cases that get forgotten.
- Never decode-and-re-encode. Invalid UTF-8 is fine, because display escapes it. Do not normalise Unicode either: NFC vs NFD differences are changes, and the display shows them as such (render as `́`-style badges when the visible glyphs are identical).
- **Confusables and invisible characters** (bidi controls U+202A–U+202E and U+2066–U+2069, zero-width characters, homoglyphs inside identifiers) are flagged inline and promote the unit. This is Trojan-Source class (CVE-2021-42574). Zed ships a confusables table: `refs/zed-industries_zed/crates/agent_ui/src/unicode_confusables.rs`. Learn the idea there; do not copy it, because Zed is GPL.

File-level meta changes are Ledger atoms too, each shown as a one-line unit:

| Meta atom | Detection | Default lane |
|---|---|---|
| Added / deleted file | tree compare | by content |
| Rename / copy (with similarity %) | see A6 | mechanical if 100% and verified, else by content |
| Mode change (exec bit) | git mode | Decisions (exec bit flips are rare and meaningful) |
| Symlink target change | git mode 120000 | Decisions |
| Submodule pointer | gitlink | Decisions |
| Line-ending conversion (whole file) | every changed line pair equal modulo EOL | Verified-mechanical, one atom with count |
| BOM added/removed | first 3 bytes | Verified-mechanical, still listed |
| Binary change | see A7 | Opaque |

### A2. Line diff algorithm

| Option | Quality on code | Speed | Notes | Verdict |
|---|---|---|---|---|
| Myers O(ND), minimal | Minimal edit count, but often aligns `}` and blank lines across unrelated blocks | fine, but worst case is quadratic-ish | gopls `internal/diff/lcs` uses a D-limit, so its result is not always minimal (`refs/golang_tools/internal/diff/lcs/old.go`: "A limit on how deeply the LCS algorithm should search") | fallback only |
| Patience | Anchors on unique lines and is good on code, but degrades when lines are rarely unique (data files, braces) | good | | rejected; histogram subsumes it |
| **Histogram** (git, imara-diff) | Patience generalised to low-occurrence lines; best practical readability on code | fastest of the good ones (imara-diff benchmarks) | Helix and Zed both use it: `refs/helix-editor_helix/helix-vcs/src/diff.rs:121` `Algorithm::Histogram`; `refs/zed-industries_zed/crates/buffer_diff/src/buffer_diff.rs:1253` | **primary** |
| VS Code DP with weighted scoring (<1700 lines total) | Very good on small files: it scores equal lines by `1+log(1+len)` and blank lines at 0.1 | O(NM) | `refs/microsoft_vscode/src/vs/editor/common/diff/defaultLinesDiffComputer/defaultLinesDiffComputer.ts:76-97`; Myers above that size | rejected as primary (quadratic); the scoring idea is borrowed for tie-breaks |
| Structural (difftastic) | Best for reading syntax moves | graph search with limits (`DEFAULT_GRAPH_LIMIT = 2_000_000`, `DEFAULT_BYTE_LIMIT = 1_000_000` in `refs/Wilfred_difftastic/src/options.rs:17-22`), falls back to line diff | not total, no apply semantics | annotation only (A8) |

**Pipeline (per file):**

1. **Split and intern.** Split into lines, then intern each line's **alignment key** to `uint32`. The key is the line with leading and trailing whitespace trimmed and the EOL stripped. This copies VS Code's trick of hashing `l.trim()` (`defaultLinesDiffComputer.ts:69-70`) and then re-scanning "equal" lines for exact differences (`scanForWhitespaceChanges`, ibid. :105-130). Aligning on the trimmed key keeps reindented blocks paired, so each pair shows as a whitespace-only modification instead of a delete plus an add.
2. **Histogram diff on keys.** If a region has no line with occurrence count ≤ 64, fall back to Myers for that region, as git does.
3. **Exactness restore.** Any aligned pair whose *raw bytes* differ becomes a change, typically whitespace or EOL. *This step is what makes trimmed alignment safe.*
4. **Slider normalisation.** Apply the Haggerty indent heuristic (git `--indent-heuristic`, imara-diff 0.2 `postprocess_with(IndentHeuristic)`; see `refs/helix-editor_helix/helix-vcs/src/diff/worker.rs:89`). Prefer hunk boundaries that end after a blank line or at lower indentation. This changes presentation, not correctness, because any slide position yields a valid diff.
5. **Gap merge.** Merge two hunks separated by ≤ 2 trivial equal lines (blank, or only `}`/`)`/`end`) whose combined size is much larger than the gap. VS Code's `removeVeryShortMatchingLinesBetweenDiffs` does this (`heuristicSequenceOptimizations.ts:325`). It is correct by construction: absorbing equal lines into a hunk is still a valid diff.
6. **Inner diff (A3)** for each modification hunk.
7. **Verify** (A9). On failure: log, fall back to plain Myers, then to a whole-file replace, and mark the file `Precision=Coarse`. This should never fire, but we want the fallback path to exist and to be tested.

**Budget and deadline:**
- Deadline per file: 50 ms interactive and 2 s background. This mirrors VS Code's `maxComputationTimeMs` and `DateTimeout`, and CodeMirror's `scanLimit`/`timeout` with its `precise=false` chunks (`refs/codemirror_merge/src/diff.ts:71-90`, `chunk.ts:30`).
- On timeout, return the best *valid* result so far. That is the histogram output for completed regions, plus each unresolved region emitted as one coarse delete+insert hunk. VS Code emits the whole file as one change (`DiffAlgorithmResult.trivialTimedOut`, `algorithms/diffAlgorithm.ts:22`); we keep it local to the unresolved region.
- The UI shows a "coarse diff, refine" chip, and refining reruns with no deadline in the background.
- **Coarse is allowed; wrong is not.**

**Implementation choice:** write it in-house (about 1.5k LOC) rather than depend on a library. Reasons:
- We need the alignment-key / raw-bytes split.
- We need region-local timeouts.
- We need interning that is shared across the change set (so cross-file move detection costs little).
- Every edge case must sit under our own fuzz suite.

Candidates to use as test oracles: `git diff --no-index --histogram` (differential testing), gopls `internal/diff` (`refs/golang_tools/internal/diff/diff.go`, `Edit{Start,End,New}` / `Apply` semantics worth mirroring), and `znkr.io/diff` (a Go library with Myers plus the Haggerty indent heuristic; histogram support is unconfirmed: https://pkg.go.dev/znkr.io/diff).

### A3. Inner (intra-line) diff

- For each modification hunk (k old lines → m new lines), run Myers on a **token sequence**: words, runs of punctuation, and whitespace runs. Tokenise by lexer when one is available, otherwise with a Unicode word-boundary heuristic.
- Then apply VS Code's char-level polish ideas, with their limits:
  - shift edits to word boundaries (`extendDiffsToEntireWordIfAppropriate`);
  - join edits split by a 1–2 character match (`removeVeryShortMatchingTextBetweenLongDiffs`);
  - shift diffs to the best whitespace position (`shiftSequenceDiffs`, `maxShiftLimit = 100`).

  All are in `heuristicSequenceOptimizations.ts`.
- Cap: if `k*m` lines > 400 or bytes > 64 KB, skip inner diff and render the hunk as full delete/insert, with a chip.
- Inner edits are **display hints**. They are still verified: applying the inner edits inside the hunk must reproduce the hunk's target bytes (P6).
- A pairing heuristic (old line i ↔ new line j) decides side-by-side alignment. It is display-only.

### A4. Whitespace and line endings

- The Ledger never ignores whitespace.
- "Ignore whitespace" is a **classification and filter**, not a different diff:
  - hunks whose only differences are whitespace get `Class=WhitespaceOnly` (proved by comparing normalised bytes);
  - the view can collapse them into the Verified-mechanical lane, counted.
- Exception that promotes instead of demotes: whitespace changes in whitespace-significant files (Python, YAML, Makefile, Haskell, F#, Markdown code blocks, string literals per the lexer). There they are *Logic*, not mechanical.
- EOL handling:
  - A whole-file conversion is collapsed into one meta atom.
  - **Mixed** EOL inside a file after the change is flagged, because agents often produce it.
  - Do not render `^M`. Show a small `CRLF` marker in the gutter on lines whose terminator changed.

### A5. Moved blocks

- Detection follows VS Code's approach (`refs/microsoft_vscode/src/vs/editor/common/diff/defaultLinesDiffComputer/computeMovedLines.ts`):
  1. Pair each pure deletion of ≥ 3 lines with the most similar pure insertion.
  2. Find unchanged-content moves via hashed line windows.
  3. Join adjacent moves.
  4. Drop tiny ones (< 15 characters or < 2 non-trivial lines).
- **Key property, kept from VS Code:** a move is an *additional* annotation. `MovedText` sits beside `changes` and does not replace them (`linesDiffComputer.ts:38-55`). In our Ledger the delete and insert atoms stay. A `Move` link connects them and carries an inner diff (empty when byte-identical).
- Extend detection **across files**. Interned keys are shared across the change set, so a 4-line rolling hash index of all deleted blocks lets each inserted block look up its source. Agents move code between files constantly.
- Moved-only proof:
  - Text is byte-identical modulo re-indentation, so the pair goes to Verified-mechanical as "moved, unchanged".
  - Text moved *and* edited: the unit shows the move plus the inner diff, and stays in its content lane.
- Danger case: in Go, moving code between packages, or across a lock or `defer` boundary *inside one function*, changes semantics. So a move *within* one function body is never demoted; it stays in Logic with a "reordered statements" chip.

### A6. Renames and copies

- Use git-style similarity: changed-line ratio over interned lines, rename threshold 50% and copy threshold 70%, with copies sought only among files modified in the change set. Agents rarely copy, and when they do, it matters: "copy-paste-modify" is a promote signal.
- Display: `old/path → new/path (93%)`, then the content diff against the old file.
- A 100% rename gets one meta atom in Verified-mechanical. Anything below 100% gets the rename atom plus content atoms.
- Rename detection is **presentation only**. The Ledger also records the raw facts (path A deleted, path B added). Coverage counts content atoms once, against the paired file. If pairing is wrong, the user can unpair, and the view regenerates as delete+add with no loss.

### A7. Binary, huge, generated

| Case | Rule | Ledger atom |
|---|---|---|
| Binary (NUL in first 8 KB, or > 30% non-text) | No line diff. Show sizes, hashes, mime type, and an image preview where possible. | 1 opaque atom; **needs explicit ack**, never auto-acked |
| Text 1–20 MB, or one line > 1 MB (minified) | Myers only, 2 s deadline, no inner diff | normal atoms, `Precision` may be Coarse |
| Text > 20 MB | "replaced: X → Y bytes, sha" plus an open-externally action | 1 opaque atom, needs explicit ack |
| Lockfiles (`go.sum`, `package-lock.json`, `Cargo.lock`, `pnpm-lock.yaml`, …) | Full diff available; summarised as dependency deltas (name, old→new version) parsed per format | atoms grouped in one unit; the summary is a Lens annotation |
| Generated (`^// Code generated .* DO NOT EDIT\.$` per Go convention; `.gitattributes linguist-generated`; known paths) | Collapsed in Verified-mechanical **only if** the generator input also changed in this change set, or if regeneration reproduces it (optional, user-configured command). A generated file edited without its input changing is **promoted**: probably a hand-edit by the agent. | normal atoms |
| Vendored (`vendor/`, `third_party/`) | Collapsed, counted; a version summary if a manifest changed | normal atoms |

**Nothing is ever skipped.** Size changes only *how* the atom is presented, never *whether* it exists.

### A8. Where structural diff fits: annotation over the line Ledger

**Decision:** structural analysis is an annotation layer, never the source of truth.

Why not structural-as-truth?
1. **No totality.** difftastic falls back to a line diff when it exceeds the graph or byte limits, or on parse errors (`DEFAULT_PARSE_ERROR_LIMIT = 0`). Agent code mid-edit often fails to parse.
2. **No simple apply semantics.** It cannot meet P1 without a second, independent representation, at which point the line diff *is* the truth anyway.
3. **The tricky cases are open-ended.** Delimiter wrapping, sliders and "replacement" are discussed at length in `refs/Wilfred_difftastic/manual/src/tricky_cases.md`.
4. **Per-language parsers become a correctness dependency.**

What structure *does* do, per language, starting with Go via `go/parser`/`go/ast` (pure Go, no cgo, and the dogfood repo is Go), with tree-sitter for others:

| Use | Mechanism |
|---|---|
| Hunk → enclosing symbol(s) | Map byte ranges to decl nodes on both sides. A hunk spanning two decls is **split** at the decl boundary. A split is still a valid diff. |
| Classes | comment-only, import-only, signature-vs-body, string-literal-only, format-only (token streams equal after dropping trivia) |
| Rename-only proof | Token streams equal modulo a *consistent* identifier bijection (α-equivalence) |
| Better inner highlighting | Token-aligned inner diff (A3) |
| Ranking signals | B4 |
| "Structural view" toggle | Optional difftastic-style rendering for one unit, **with a badge** and with the line view one keystroke away |

---

### A9. "Force correct" as testable invariants

These run as property tests and fuzz targets in CI. **I1–I4 also run at runtime on every diff**: they are linear and cheap, and on failure we fall back and record an error.

| # | Invariant | Checked |
|---|---|---|
| I1 | `Apply(base, Hunks) == target`, byte for byte (EOLs, BOM, final newline included) | runtime + fuzz |
| I2 | `Apply(target, Invert(Hunks)) == base` | runtime + fuzz |
| I3 | Hunks are sorted and non-overlapping on both sides. Gaps between hunks are byte-equal on both sides, with equal lengths. | runtime |
| I4 | Inner edits lie inside their hunk, and applying them to the hunk's base bytes yields its target bytes | runtime |
| I5 | Every changed file in the change set (tree compare at byte level, plus modes) has ≥ 1 atom. Every file with atoms differs. | runtime, per change set |
| I6 | **Partition.** Each atom belongs to exactly one Unit, each Unit to exactly one Lane, each Unit to at most one Group. Union = all atoms. | runtime |
| I7 | **View completeness.** Walking a rendered view (expanded, collapsed placeholders, tour order + "not in tour" tail) enumerates every atom ID exactly once. Every placeholder's displayed count equals the number of atoms behind it. | property test on view models |
| I8 | **Lane soundness.** A Unit is in Verified-mechanical ⇒ it carries a `Proof` that re-verifies from the bytes now. No model/agent signal can put a unit there. | runtime on lane assignment, property test |
| I9 | **Review carry-over.** After re-diff, a unit is still `Reviewed` iff its fingerprint is unchanged. Any byte change in its atoms' base or target content clears it. | property test |
| I10 | **Determinism.** Same inputs give the same atoms, IDs, lanes and order, independent of GOMAXPROCS, map iteration order or timing, *except* where the deadline fired, and then `Precision=Coarse` is recorded. | property test |
| I11 | **Coarse is still correct.** I1–I4 hold under any deadline, including 0. | fuzz with deadline 0 and random deadlines |
| I12 | **Revert locality.** Reverting atom h, then re-diffing, removes h and leaves every other atom's fingerprint unchanged, unless they were adjacent within the gap-merge distance (documented). | property test |
| I13 | **Repetition soundness.** Every member of a repetition group equals the template instantiated with its bindings, verified by re-rendering bytes | runtime |
| I14 | **Coverage arithmetic.** `reviewed + acked + reverted + unseen == total`, per lane and overall | runtime |

Fuzz corpus generators:
- random text files;
- random edit scripts covering insert, delete, move block, reindent, CRLF flip, BOM flip, drop final newline, invalid UTF-8, NULs, 1 MB lines and long runs of identical lines (the worst case for histogram);
- real agent diffs from our own repos, replayed.

Differential oracles: `git diff --no-index --histogram` for hunk-count sanity, not equality, and `git apply` on our emitted unified patch.

---

## B. Importance ordering

### B1. Principles

1. **Permute, annotate, never subtract** (I7).
2. **Demotion requires proof, promotion requires only suspicion** (I8). This asymmetry makes the ranker safe to be wrong: a mis-promoted unit costs seconds, while a mis-demoted unit could hide the bug, so demotion is restricted to provable classes.
3. **Lanes before scores.** A reviewer can predict and trust "Decisions, Logic, Tests, Mechanical, Opaque". A single float hides its reasoning. Scores order units *within* a lane only.
4. **Every placement is explainable** by ≤ 4 chips, each a named signal with evidence ("signature changed: `Parse(ctx, r)` → `Parse(ctx, r, opts)` · 14 call sites · outside task").
5. **Cheap by default.** Tier 0 (text) and tier 1 (parser) signals are computed for everything in < 1 s for 500 files. LSP (tier 2) and model (tier 3) are opt-in and asynchronous, and can only *refine* the order (promote).
6. **Done means covered.** "Review complete" requires every atom to be Reviewed, BulkAcked (Verified-mechanical lane, recording which verifier vouched), or Reverted.

### B2. Segmentation hierarchy

| Level | What | Built by | Role |
|---|---|---|---|
| Atom | One Ledger hunk or meta change (after symbol-boundary splitting) | diffcore + A8 split | unit of truth and coverage |
| **Unit** | All atoms inside one top-level declaration (func, method, type, const/var block, struct field set). At top level, or for unparsed languages, the hunk itself. For config/data files: one top-level key/section (YAML/JSON/TOML path). | parser | **unit of review, ranking, marking, comments** |
| Group | Units linked by def→use, test→subject, same template, or same new identifier. Capped at ~12 units, else split by file directory. | B8 | unit of comprehension ("logical change") |
| Change set | Everything between base and target | loader | gate |

Why the symbol is the unit rather than the hunk or the file:
- A hunk is a diff-algorithm artefact. One function edit can yield 3 hunks, and the reviewer judges the function.
- A file is too coarse. A 900-line file can hold one decision and 40 mechanical lines.
- Symbols are what comments, callers and tests refer to.

### B3. Mechanical classes and their verifiers (the only route to demotion)

| Class | Verifier (proof) | Notes |
|---|---|---|
| WhitespaceOnly | normalised bytes equal | not in whitespace-significant contexts (A4) |
| EOLOnly / BOMOnly | bytes equal modulo EOL/BOM | |
| CommentOnly | token streams equal after dropping comments | **Promote instead** when the comment contains `TODO`, `FIXME`, `HACK`, `XXX`, `nolint`, `//go:` directives, `#[allow`, `eslint-disable`, `@ts-ignore`, `# type: ignore`, `noqa`. Those are suppressions or directives, not comments. |
| ImportOnly | only import decls changed **and** no new module or dependency was introduced | a new dependency is a Decision |
| FormatOnly | token streams equal (trivia dropped) | gofmt churn |
| RenameOnly | α-equivalence: token streams equal under a consistent identifier bijection; the bijection is listed | exported renames still go to the API lane (callers break) |
| MovedOnly | A5 move link with empty inner diff and not intra-function | |
| GeneratedConsistent | generated header + input changed in the same set, or regeneration reproduces the bytes | see A7 |
| Lockfile | path match + parsed delta | the dependency delta is listed in Decisions as one line per changed direct dependency |
| Vendored | path match | the manifest change goes to Decisions |
| RepetitionMember | B7 template proof | the exemplar stays in its content lane |

Everything else is **content** and goes to Decisions, Logic or Tests by signal.

### B4. Signals

The tier says what is needed to compute each signal: T0 = text, T1 = parser (go/ast or tree-sitter), T2 = LSP (opt-in), T3 = model (opt-in), A = agent-provided.

| Signal | Tier | Effect | Detection |
|---|---|---|---|
| Exported API change (signature, type, interface method set, struct fields of exported types, exported consts) | T1 | → Decisions, high | compare decl headers across sides |
| New exported symbol | T1 | → Decisions, medium | |
| Schema/wire change: SQL migrations, `.proto`, OpenAPI, JSON tags, DB models, serialized struct fields | T0/T1 | → Decisions, high | paths + struct tags (`json:`, `db:`) |
| Dependency added/removed/major bump | T0 | → Decisions, high | manifest/lock parse |
| Config/infra: CI files, Dockerfile, k8s/terraform, feature flags, env defaults, permissions | T0 | → Decisions | path patterns |
| Deletion of behaviour: removed function, removed branch, removed check, removed test | T1 | → Decisions/Logic, high | deleted decls; deleted `if`/`return err` nodes |
| Error handling changed: `err` checks removed or added, `_ =` swallowing, `panic`, `recover`, retries, broadened `catch` | T1 | Logic, high | AST pattern per language |
| Control flow: new/removed branches, loop bounds, early returns, `switch` defaults | T1 | Logic, medium | node kinds in diff |
| Concurrency: `go` stmt, channels, `sync.*`, `atomic`, locks, `context` cancellation, `select`, shared maps | T1 | Logic, high | identifiers and node kinds |
| Security-sensitive: auth, crypto, `exec`/shell, SQL string building, path joins from input, deserialisation, TLS config, permissions/file modes, secrets in literals, network listeners | T0/T1 | promote, high | identifier and import lists per language; secret regexes |
| Data-loss-prone: `DELETE`/`DROP`/`TRUNCATE`, `os.RemoveAll`, `rm -rf`, truncating writes, migrations with down-steps, cache invalidation | T0/T1 | promote, high | patterns |
| Test weakened: assertion removed, `t.Skip`, tolerance widened, expected value changed together with the implementation, golden file updated | T1 | promote, **high** | the agent "fixed the test to pass" is the classic agent failure |
| Lint/type suppression added | T0 | promote, high | B3 list |
| Fan-in of changed symbol | T1 (identifier-name index, cheap, approximate) → T2 (LSP references, exact) | score boost ∝ log(callers) | T1 index built from the parse of the change set + repo symbol table; labelled "≈" until LSP confirms |
| Outside stated task | T0/T1 (+T3) | promote, medium | B9 |
| Agent flagged uncertain | A | promote | B10 |
| Near-miss of a repetition template | T1 | promote, high | B7 |
| Generated file hand-edited | T0 | promote, high | A7 |
| Size/complexity of unit (changed tokens, nesting depth delta) | T1 | score within lane | |
| Test file | T0/T1 | → Tests lane, placed next to its subject in Group view | `_test.go`, `test_*.py`, `*.spec.ts`, `__tests__/` |
| Pure addition of a new private helper with no callers outside the new code | T1 | demote within Logic (not mechanical) | |
| Docs only (`.md` outside code blocks) | T0 | Tests/Docs tail lane, **not** mechanical | docs can encode decisions; still require a review click (cheap with bulk-select) |

**Weights:** start hand-set, integer points, all in one Go table (`rank/weights.go`) with a test that snapshots the ordering of a fixed corpus. Calibrate later from local telemetry. Record which units got comments, reverts or later bug-fix commits. Run it offline, never send it anywhere, and adjust weights by hand. Do not learn weights automatically in v1: auto-learning makes the order non-explainable and non-reproducible.

### B5. Lanes

| Lane | Contents | Default display | Gate |
|---|---|---|---|
| 1 Decisions | API, schema, deps, config, security, data-loss, deletions of behaviour, test weakening, suppressions, near-misses, agent-uncertain | expanded, first | review each |
| 2 Logic | other content changes in implementation | expanded | review each |
| 3 Tests & docs | tests not flagged as weakening; docs | expanded, or interleaved after their subject in Group view | review each (fast) |
| 4 Verified-mechanical | B3 classes with proofs, repetition members | collapsed into class rows with counts ("whitespace-only: 31 atoms in 12 files") | bulk-ack per class row; spot-check prompts (B6) |
| 5 Opaque | binary, >20 MB, coarse-only regions whose inner diff was skipped | listed with metadata | explicit ack each |

Within lanes 1–3, order by Group first (B8), then group score = max unit score + 0.1 × sum. This keeps a logical change contiguous, instead of interleaving the files of five changes by score.

### B6. Keeping the ranking from hiding the bug

1. **Structural guarantees:** I7 (complete view), I8 (proof-only demotion) and B1.6 (completion gate).
2. **Low score is not demotion.** Lanes 1–3 are all fully expanded and must be reviewed. A low score only means "later in the list".
3. **Counts are always visible.** The rail shows every lane's count and remaining-to-review, so "41 units left" cannot be missed.
4. **Spot-check on bulk-ack.** Acking a mechanical class row with more than 20 members first shows 2 randomly chosen members inline (seeded per review, so it is reproducible). This is cheap insurance against a verifier bug, and it keeps the reviewer calibrated. It can be switched off per class once trusted.
5. **Verifier bugs are correctness bugs.** Each verifier gets its own property test with adversarial inputs: whitespace inside string literals, comment markers inside strings, an identifier bijection that collides with an existing name.
6. **"Show everything in file order"** is one key (`F`): a plain path-ordered, fully expanded view of the same Ledger with the same reviewed state. It is the escape hatch, and the place to go when the reviewer distrusts the Lens.
7. **Tail check before "Done":** a summary screen lists anything acked in bulk, everything opaque, and every unit left unopened in Group view. Confirming it is the final ack.

### B7. Repetition: show once, verify the rest

Agents apply the same edit N times (add `ctx` parameter, rename a field, wrap errors with `fmt.Errorf("...: %w", err)`).

Algorithm (T1, with a token-level fallback for unparsed languages):
1. For each unit, compute its **edit script at token level**: the removed and inserted token sequences with surrounding anchor tokens.
2. **Abstract** it: replace identifiers and literals with numbered holes, consistently within the unit. That gives a template key (hash of the abstract script).
3. Bucket units by template key. A bucket with ≥ 3 members is a candidate group.
4. **Verify each member.** Instantiate the template with the member's bindings, re-render the bytes, and compare them with the member's actual atoms (I13). Only verified members join.
5. **Near-miss detection.** Members whose abstract script is within a small token edit distance of the template (e.g. ≤ 2 tokens) but not equal are **pulled out and promoted** with a chip "differs from the 23 similar edits: extra `if` / missing `defer`". This is the highest-value signal in the design: in a 40-site mechanical change, the one site where the agent did something different is where the bug is.
6. Display: the exemplar unit, which is the most representative (median size), sits in its content lane. Then comes "applied identically at 22 more sites" with a bindings table (file:line, hole values). The table is expandable, and each row opens its site. The members sit in Verified-mechanical.

Open risk: the right abstraction granularity. Abstracting all identifiers over-merges (e.g. `a.Lock()` vs `a.Unlock()`). Mitigations:
- keep keywords, operators and **method/function names called** concrete;
- abstract only variables and literals;
- tune against the agent-diff corpus.

### B8. Grouping across files and order inside a group

Edges, all cheap at T1:
- **def→use:** unit A changes/defines symbol S, and unit B's changed tokens reference S, by name with a package qualifier (T1) or by LSP references (T2).
- **test→subject:** naming convention, or the test's changed tokens call a symbol changed elsewhere.
- **same-template:** B7.
- **co-identifier:** a new identifier introduced in several units.

Groups are the connected components over these edges, size-capped. A component bigger than the cap is split by min-cut on the weakest edges (co-identifier first).

**Order inside a group: contract → implementation → callers → tests**, which is a topological order on def→use with types and interfaces first.
- Rationale: you cannot judge a call site before you know what the callee now promises, and tests are evidence about the contract, so they go next to it.
- When the agent's change is a pipeline (A produces, B transforms, C consumes), def→use order coincides with data flow.
- Ties break by file path for stability.
- Cycles (mutual recursion) break by the higher score first.

Rejected alternatives:
- **Pure data-flow order.** It needs real dataflow analysis, it is expensive and language-specific, and def→use approximates it well enough.
- **Chronological order of agent edits.** Agents thrash, and their order reflects exploration, not logic. It stays available as a view in the tour layer, since ACP tool-call history gives it.

### B9. Novelty relative to the stated task

- Inputs: the session's task prompt and plan, read from the ACP session (the harness API is unknown, see open questions), plus file and symbol mentions in the transcript.
- **Cheap version (T0/T1):** extract the paths, symbols and identifiers mentioned, and compute "task-reachable" units by walking the def→use graph two hops from the mentioned symbols and files. Units that are not reachable get the chip **"outside stated task"** and are promoted. This catches drive-by refactors, "while I was here" edits and test-file tampering.
- **Model version (T3, opt-in):** one batched call with the task plus unit summaries (header, one-line diff stats, chips) returns `{unit_id, relevance: in|adjacent|outside, reason}`. It may only *add* the "outside" chip or promote. It is cached by unit fingerprint.

### B10. Agent self-report and the tour

**Self-report.** Ask the agent, via the system prompt in the harness or a skill, to write `.doctalk/review/<session>.json` at the end of a turn:
```json
{"uncertain":[{"path":"x.go","lines":"40-58","why":"not sure the retry is idempotent"}],
 "decisions":[{"summary":"switched cache key to include tenant","refs":["cache.go:Key"]}],
 "skipped":[{"what":"did not update docs/api.md"}],
 "claims":[{"refs":["store/*.go"],"class":"rename_only"}]}
```
- `uncertain` and `decisions` **promote** the units they refer to.
- `claims` are checked by B3 verifiers. A failed claim gives a red chip ("agent said rename-only; 2 units are not") and promotes them to Decisions. A *passed* claim adds nothing beyond what the verifier already gives.
- `skipped` items show in the summary.
- The agent cannot demote, ack or hide anything.

**Tour (an earlier prototype's code-tours idea, retained but subordinated).**
- A tour is markdown with steps. Each step holds prose plus `unit:` or range references, and a range resolves to the units it overlaps.
- Rendering: the tour steps in order, each step embedding its units as live diff excerpts. Then an automatic **"Not covered by the tour: N units"** tail in lane order.
- Coverage and reviewed state come from the Ledger. The tour cannot mark or collapse anything.
- Stale refs (ranges that no longer match the current diff) show as broken with a re-resolve action, never silently re-anchored.
- The tour is just another permutation of the Ledger, so it passes I7 by construction.
- **Trust model:** the narrative is helpful but untrusted, because it orders and explains. The Ledger and the verifiers provide the trust, because they enumerate and prove.

Cost note: tour generation is a model call by the coding agent itself, since it has the context. Our own deterministic Lens remains the default view. The tour is a toggle, and we never block on it.

---

## C. Interaction

### C1. Layout

```
┌ rail ─────────────────┐┌ review list (virtualised multibuffer of unit excerpts) ───────────────┐
│ ▓▓▓▓▓▓░░░░ 38/80 units ││ ▸ Decisions · Group "tenant-scoped cache key" (4 units)                │
│   1,240/3,100 lines    ││ ┌ cache/key.go › func Key   [API change][14 callers≈][outside task] ○ │
│ Decisions   3/7  !2    ││ │ - func Key(id string) string {                                       │
│ Logic      21/48       ││ │ + func Key(tenant, id string) string {                               │
│ Tests       9/15       ││ │   ...                                                                │
│ Mechanical  ✓ 6 rows   ││ └ c comment · space reviewed · x revert · v split · o open · ? why     │
│ Opaque      0/2        ││ ┌ cache/key_test.go › TestKey   [test next to subject]               ○ │
│ Comments    3 draft ⇪  ││ ...                                                                    │
│ [Tour] [File order F]  ││                                                                         │
└────────────────────────┘└─────────────────────────────────────────────────────────────────────────┘
```

| Mode | Use | Decision |
|---|---|---|
| **Unified, multi-unit list** | the main review pass | **default.** It fits narrow windows, is keyboard-linear, and inner diffs carry most of the side-by-side value |
| Side-by-side | heavily rewritten units (rewrite ratio > 60%), moves with edits | per-unit toggle `v`, auto-suggested by a chip. Zed shipped split diffs in 2026 (https://zed.dev/blog/split-diffs). It is useful, but as the default it doubles width and halves context. |
| Inline in editor (gutter hunks + peek) | while the agent is working; spot checks | always on in the editor. It reads the same Ledger, so reviewed state is shared |
| Structural (difftastic-like) | one unit, on demand | badge-marked, read-only |

The multibuffer-of-excerpts model is validated by VS Code's multi-diff editor (`refs/microsoft_vscode/src/vs/editor/browser/widget/multiDiffEditor/`), by Zed's project diff and agent diff (`refs/zed-industries_zed/crates/git_ui/src/project_diff.rs`, `crates/agent_ui/src/agent_diff.rs`) and by CodeMirror's chunk model (`refs/codemirror_merge/src/chunk.ts`). We need it anyway for the block-doc editor.

Unchanged context:
- 3 lines around each hunk by default.
- Collapsed "⋯ 120 unchanged lines" bars expand on click or `z`, in the manner of VS Code's `hideUnchangedRegions` (`refs/microsoft_vscode/src/vs/editor/browser/widget/diffEditor/features/hideUnchangedRegionsFeature.ts`).
- The **enclosing symbol header always stays visible as a sticky line**.

### C2. States: three independent axes per Unit

| Axis | Values | Set by |
|---|---|---|
| Review | Unseen → Seen (soft) → Reviewed / BulkAcked(proof) | Seen: the unit was on screen ≥ 1.5 s at reading position (*soft*, shown as a faint dot, never counts for the gate). Reviewed: explicit `space`. |
| Decision | Pending, Kept, Reverted | `x` reverts (undoable); keeping is implicit at "Done" or explicit with `K` |
| Discussion | none, draft comment, sent, answered/changed | C4 |

- Do not auto-mark reviewed on scroll. GitHub's "viewed" checkbox is explicit for a reason (https://github.blog/news-insights/product-news/mark-files-as-viewed/), and an auto-mark breaks the "I can tell what I've looked at" promise.
- Do not conflate reviewed with accepted. A reviewer can review and still want changes, which is what a comment is for.

### C3. Keyboard flow (target: 80 units in about 15 minutes for mostly-logic changes)

| Key | Action |
|---|---|
| `j` / `k` | next / prev unit (scroll so the header is at the top) |
| `n` / `p` | next / prev hunk within unit |
| `space` | mark unit reviewed **and advance to the next unreviewed unit** |
| `shift+space` | mark the whole group reviewed |
| `]u` / `[u` | next / prev unreviewed (wraps across lanes) |
| `c` | comment on selection (or current hunk) |
| `C` | comment on unit |
| `s` | send drafted comments (batch) to the active agent session |
| `x` | revert hunk (selection-aware); `X` revert unit; `u` undo |
| `e` | edit in place (the target side is a live buffer) |
| `v` | toggle side-by-side for the unit |
| `z` | expand/collapse context; `Z` expand mechanical row |
| `?` | why here (signals with evidence) |
| `o` | open in full editor at this location |
| `F` | file-order view; `T` tour view; `L` lane view (default) |
| `1`–`5` | jump to lane |
| `a` | ack mechanical class row (shows spot-check if > 20) |

Mouse: hover a gutter for the same actions. The progress bar is clickable to the next unreviewed item.

### C4. Comments → agent

- Select a range (either side, or an atom), press `c`, type. The comment is **anchored** with `{path, side, line range, content hash of the anchored lines, unit ID, Ledger revision}`.
- Comments accumulate as drafts. `s` sends **one** ACP message to the active session, with a structured block per comment:
  ```
  <review-comment id=c7 file="cache/key.go" lines="12-18" side="new" rev="r14">
  > (quoted excerpt, ≤ 12 lines)
  Comment text…
  </review-comment>
  ```
  The message also carries a one-line header: "Reviewer comments on your changes (3). Address each; reply with comment ids."
- Single-comment send is also allowed (`ctrl+enter` inside the comment box), because the owner wants one click.
- After sending, the comments become threads. When the agent edits the anchored region, the thread shows "changed after comment" with the interdiff. The reviewer resolves it, or it auto-suggests resolved when the agent's reply references the comment ID.
- Re-anchoring after edits uses the content hash plus a fuzzy line search, and marks the comment `drifted` when the content no longer matches. It never silently moves.
- Open question: how the harness's ACP side accepts structured content and whether it can route replies. See Q4.

### C5. The agent changes code under an in-progress review

The model is **review revisions**:
- The Ledger is computed against a frozen target snapshot `R_n`.
- File watcher and ACP edit events produce `R_{n+1}` in the background. The re-diff is incremental per changed file, so it costs < 10 ms per file.
- A banner reads: **"Agent changed 3 units (2 you reviewed) · 1 new · Update view"**.
- Auto-update applies when the reviewer is idle and no reviewed unit is affected. Otherwise the reviewer clicks, because we do not reflow text under the reader's eyes.

On update:
- **Unit fingerprint** = hash(path, symbol path, base bytes of its atoms, target bytes of its atoms).
  - Unchanged fingerprint: Reviewed state carries over (I9), even if line numbers shifted.
  - Changed fingerprint: the unit returns to Unseen with the chip **"changed since you reviewed"** and opens in **interdiff mode** (the diff between the target text you reviewed and the new target text, restricted to the unit). Gerrit's patchset-to-patchset diff does this. GitHub only resets "viewed" per file (https://github.blog/news-insights/product-news/mark-files-as-viewed/).
  - Soft "context drift" chip: the unit's fingerprint is unchanged but its enclosing symbol or a def→use neighbour changed. The unit keeps Reviewed with a warning dot, because meaning can change without the bytes changing.
- Reverted atoms that the agent re-applies are flagged red: **"agent re-applied a change you reverted"**, promoted to Decisions.
- **The user's own edits** inside the review are folded into the base when they do not overlap unreviewed agent atoms, so they do not become review items for the user. Zed's action log does this (`refs/zed-industries_zed/crates/action_log/src/action_log.rs:329-375` `track_edits` with `ChangeAuthor::User`, and `apply_non_conflicting_edits`). Re-implement the idea; do not transcribe it. Overlapping user edits mark the unit "edited by you".
- Persistence: reviewed state, comments and reverts are stored in `.doctalk/review/` keyed by fingerprint, so they survive restarts. Cursor users complain that review state is lost on restart (https://forum.cursor.com/t/review-of-changes-done-in-agent-chat-window-disappears-after-cursor-restart/163021).

### C6. Base selection

| Base | When |
|---|---|
| **Session start snapshot** (default while an agent session is active) | "what has the agent done" |
| Last review checkpoint | "what changed since I last reviewed": the `Done` gate creates a checkpoint |
| merge-base with main | PR-style review |
| Arbitrary commit | rare |

The snapshot is taken by the harness/editor when the session starts (a git stash-like tree object, or a worktree commit). Open question Q2.

---

## D. Data model, interfaces, tests, performance, build order

### D1. Package layout (Go, toolkit-independent; the UI only consumes view models)

```
review/
  text/       byte text, line index, EOL/BOM detection, interning
  diffcore/   histogram+myers, sliders, inner diff, apply/invert/verify, budget
  changeset/  load base/target trees (git or snapshots), renames/copies, binary/huge, meta atoms
  ledger/     atoms, units, fingerprints, coverage states, persistence
  syntax/     go/ast adapter, tree-sitter adapter (build tag), symbol mapping, token streams
  classify/   mechanical verifiers (proofs)
  repeat/     template abstraction, clustering, near-miss
  rank/       signals, weights, lanes, groups, ordering, explanations
  tour/       tour + self-report parsing, resolution to units, claim checking
  view/       view models (lane list, file order, tour), placeholder accounting (I7)
  session/    comments, anchors, ACP send adapter (interface only)
```

### D2. Interface sketches (signatures only)

```go
// ---- text
type Text struct{ /* immutable bytes + line index */ }
func NewText(b []byte) *Text
func (t *Text) Lines() int
func (t *Text) Line(i int) []byte          // includes terminator
func (t *Text) LineSpan(i int) ByteRange
type ByteRange struct{ Start, End int }
type LineRange struct{ Start, End int }    // half-open, 0-based

type Interner struct{ /* shared across a change set */ }
func (in *Interner) Key(line []byte, mode KeyMode) uint32 // KeyExact | KeyTrimmed

// ---- diffcore
type Hunk struct {
    Base, Target         LineRange
    BaseBytes, TgtBytes  ByteRange
    Inner                []InnerEdit       // display hints, verified (I4)
    Kind                 HunkKind          // Insert | Delete | Modify
}
type InnerEdit struct{ Base, Target ByteRange } // relative to file
type Precision uint8                        // Exact | Coarse (deadline hit in ≥1 region)
type Result struct {
    Hunks     []Hunk
    Moves     []Move                        // annotation, never replaces hunks
    Precision Precision
}
type Options struct {
    Deadline      time.Duration             // 0 = coarse immediately (still correct)
    InnerBudget   int                       // bytes
    Algorithm     Algorithm                 // Histogram (default) | Myers
    Interner      *Interner
}
func Diff(ctx context.Context, base, target *Text, o Options) (Result, error)
func Apply(base []byte, hs []Hunk, target []byte) ([]byte, error) // reads Target bytes from target
func Invert(hs []Hunk) []Hunk
func Verify(base, target *Text, r Result) error                    // I1–I4

// ---- changeset
type FileChange struct {
    OldPath, NewPath string
    Status           FileStatus             // Added|Deleted|Modified|Renamed|Copied|TypeChanged
    Similarity       int                    // renames/copies
    OldMode, NewMode uint32
    Content          ContentKind            // Text|Binary|Huge|Submodule|Symlink
    Diff             *diffcore.Result       // nil for opaque
    Meta             []MetaChange           // EOL, BOM, mode, symlink...
}
type Source interface {                     // git trees, snapshots, worktree
    List(ctx context.Context) ([]PathEntry, error)
    Read(ctx context.Context, path string) ([]byte, error)
}
func Load(ctx context.Context, base, target Source, o LoadOptions) (*ChangeSet, error)

// ---- ledger
type AtomID [16]byte                        // hash(path, side ranges' bytes) — stable across shifts
type UnitID [16]byte                        // fingerprint (C5)
type Atom struct {
    ID      AtomID
    File    *changeset.FileChange
    Hunk    *diffcore.Hunk                  // or Meta
    Meta    *changeset.MetaChange
}
type Unit struct {
    ID      UnitID
    Atoms   []AtomID
    Symbol  SymbolPath                      // "pkg.Type.Method" or "" for top-level hunk
    Lane    Lane
    Group   GroupID
    Signals []rank.Signal
    Proof   *classify.Proof                 // required iff Lane == Mechanical (I8)
}
type ReviewState uint8                      // Unseen|Seen|Reviewed|BulkAcked|Reverted
type Ledger struct{ /* atoms, units, states; append-only event log */ }
func Build(cs *changeset.ChangeSet, a Analyzers) (*Ledger, error)
func (l *Ledger) Mark(u UnitID, s ReviewState, by Actor) error
func (l *Ledger) Coverage() Coverage        // I14
func (l *Ledger) Rebase(next *Ledger) RebaseReport // carry-over (I9), interdiffs, re-applied reverts
func (l *Ledger) CheckPartition() error     // I6

// ---- classify
type Class uint8
type Proof struct{ Class Class; Evidence string; Verifier string }
type Verifier interface {
    Class() Class
    Prove(u *ledger.Unit, src Sources) (Proof, bool)   // pure, deterministic, re-runnable
}

// ---- rank
type Tier uint8                             // T0 Text | T1 Syntax | T2 LSP | T3 Model | Agent
type Signal struct {
    Name     string                         // "api.signature", "concurrency.lock", ...
    Points   int
    Lane     Lane                           // minimum lane implied (promotion only)
    Tier     Tier
    Evidence string                         // human-readable, shown in "why"
}
type SignalFunc func(u *ledger.Unit, cx *Context) []Signal
type Ranker struct{ /* signal funcs, weights table */ }
func (r *Ranker) Assign(l *ledger.Ledger, cx *Context) Ordering
type Ordering struct{ Lanes [5][]GroupID; Groups map[GroupID][]UnitID }
func Promote(o Ordering, u UnitID, s Signal) Ordering  // the only API async tiers may call

// ---- view
type Row interface{ isRow() }               // UnitRow | GroupHeader | PlaceholderRow{Count, AtomIDs}
type View struct{ Rows []Row }
func LaneView(l *ledger.Ledger, o rank.Ordering) View
func FileOrderView(l *ledger.Ledger) View
func TourView(l *ledger.Ledger, t *tour.Tour) View      // appends "not covered" tail
func (v View) Enumerate() []ledger.AtomID               // I7 check

// ---- session (harness boundary)
type Comment struct {
    ID     string
    Anchor Anchor                           // path, side, LineRange, content hash, unit, ledger rev
    Body   string
}
type AgentSink interface {                  // implemented by harness adapter (ACP)
    Send(ctx context.Context, session string, comments []Comment) error
}
```

### D3. Test plan

| Kind | Target | Notes |
|---|---|---|
| Property (`testing/quick` or `pgregory.net/rapid`) | I1–I4, I9–I12 on random texts and edit scripts | edit-script generator with the operation menu in A9 |
| Native fuzz (`go test -fuzz`) | `diffcore.Diff` + `Verify`; `NewText` on arbitrary bytes; verifiers | seeds: CRLF mixes, NULs, invalid UTF-8, a 1 MB single line, 100k identical lines, empty vs non-empty, a lone `\r` |
| Differential | vs `git diff --no-index --histogram` and `git apply` | hunk counts within a tolerance; apply must agree exactly |
| Golden readability corpus | 200 real agent diffs from our repos | snapshot hunk boundaries and orderings; review changes by eye when they change; this is the readability regression suite |
| Verifier adversarial | each B3 class | strings containing comment markers, whitespace in literals, bijection collisions, `//go:` directives |
| View completeness | I7 for each view builder over random ledgers | includes tour views with stale and duplicate refs |
| Repetition | I13; near-miss recall on synthetic "40 identical + 1 different" | |
| Determinism | run with GOMAXPROCS=1 and 16, random map seeds | compare serialized ledgers |
| Ranking snapshot | fixed corpus produces a fixed ordering | intentional weight changes update the snapshot in the same commit |

### D4. Performance targets (Apple M-series, single change set, cold, LSP off)

| Operation | Target |
|---|---|
| Diff one 10k-line file with 1k scattered changes (incl. inner) | ≤ 15 ms |
| Diff a 100k-line file, 5% changed | ≤ 120 ms |
| Worst case (100k lines, everything changed, many duplicates) | deadline-bounded; Coarse result ≤ 2 s |
| Load + diff + verify, 500-file change set (~60k changed lines) | ≤ 600 ms, parallel per file |
| + T1 parse/classify/rank/repetition for the same set | ≤ +600 ms (parse only changed files plus their imports' symbol tables) |
| Incremental re-diff after the agent edits 1 file | ≤ 10 ms diff + ≤ 30 ms re-rank |
| Scroll the review list (virtualised) | 120 fps budget: rows are pre-laid out; inner-diff highlighting computed lazily for visible units |
| Memory | ≤ 3× the total bytes of base+target for the change set (interned lines, no per-line strings) |

### D5. Build order (each step is shippable and has a check)

| # | Step | Verifiable by | Useful to Piyush? |
|---|---|---|---|
| 1 | `text` + `diffcore` (histogram, Myers fallback, deadline, apply/invert/verify) + fuzz + git differential | fuzz runs clean for 1 h; I1–I4, I11 | CLI `dt diff a b` |
| 2 | Sliders + whitespace-key alignment + inner diff | golden corpus readability; I4 | better CLI output |
| 3 | `changeset` from git (worktree vs commit, or session snapshot): renames, binary, modes, EOL/BOM meta | I5 on repos with every edge case | `dt review --status` gives atom counts |
| 4 | `ledger` with fingerprints, states, persistence; **file-order** view; UI: unified multi-file list, `j/k/space`, progress rail, explicit Reviewed | I6, I7, I14 | **Ship 1: a trustworthy review list with a coverage bar** |
| 5 | Comments + anchors + batch send to the ACP session (via harness adapter) | end-to-end with a real agent on this repo | **Ship 1 continued: the owner's "comment, one click to the agent" loop** |
| 6 | Live revisions: incremental re-diff, carry-over, interdiff, "re-applied revert" | I9, I12; dogfood with an agent editing during review | yes: makes all-day use viable |
| 7 | `syntax` for Go (go/ast): unit = symbol, symbol headers, hunk splitting | partition tests on Go corpus | review by function |
| 8 | `classify` verifiers + Mechanical lane + bulk-ack with spot-check | verifier adversarial tests; I8 | **Ship 2: noise collapses with proof** |
| 9 | `rank` T0/T1 signals, lanes, why-chips; `F` escape hatch | ranking snapshot; manual check on 20 real agent sessions ("was the decision in the top 5?") | **Ship 3: important stuff first** |
| 10 | `repeat`: templates, verification, near-miss promotion | I13; synthetic near-miss recall = 100% | big win on agent refactors |
| 11 | Cross-file groups, def→use order, tests beside subjects | ordering snapshot | |
| 12 | Self-report file + claim checking; tour view with "not covered" tail | I7 on tour views | revives the code-tour idea safely |
| 13 | Tree-sitter adapter (TS/Python/Rust…), LSP fan-in (opt-in), model novelty (opt-in, promote-only) | Promote-only API enforced by types | later |

Ship 1 (steps 1–5) is already better than most agent review UIs on trust: correct, complete, with coverage and comments to the agent. Ordering lands at step 9 on a foundation that cannot hide anything.

---

## What I rejected (one line each)

- **Structural diff as the truth:** not total and no apply semantics (A8).
- **A single learned risk score:** not explainable, not reproducible, and it invites hiding (B1.3).
- **Model-assigned demotion or summaries replacing diff text:** an unverifiable claim decides what the human skips.
- **Auto-mark reviewed on scroll:** it breaks "I know what I have looked at" (C2).
- **"Ignore whitespace" as a different diff:** two truths. We use one diff plus a class instead (A4).
- **Tours as a replacement for the diff (as the earlier prototype wrote it):** a tour cannot guarantee coverage. It is kept as a Lens over the Ledger instead (B10).
- **Side-by-side as default:** worse in width and keyboard flow, so it is a per-unit toggle (C1).
- **Skipping huge or binary files:** they become opaque atoms that need an explicit ack (A7).
- **Wrapping a third-party Go diff library as the core:** we need key/raw separation, region deadlines and shared interning, and libraries serve as oracles instead (A2).

## Open questions for Piyush

1. **Gate strictness.** Must "Done" require every atom (including docs and tests) to be explicitly reviewed or bulk-acked, or may a lane be configured as "informational"? My recommendation is strict by default.
2. **Base snapshot.** Can the harness snapshot the tree at session start (a commit on a worktree ref), or must the editor do it? This decides whether "since session start" is reliable.
3. **Agent self-report.** Is a file convention (`.doctalk/review/<session>.json`) acceptable, or does the harness have a structured channel (ACP extension)?
4. **ACP comment delivery.** Does the harness accept structured multi-part prompts into an *active* (possibly busy) session, and does it queue them or interrupt? Should we route replies back to threads?
5. **Revert while the agent is running.** Revert writes to the working tree the agent is also editing. Should a revert also notify the agent ("reviewer reverted X"), or lock the file? I lean towards notify.
6. **tree-sitter means cgo.** Is cgo acceptable for the editor binary (it affects cross-compiling), or should non-Go languages wait for a pure-Go parser path? Go-first via go/ast avoids the question for dogfooding.
7. **Telemetry for calibration.** Is local-only logging of review outcomes (comments, reverts, later fixes per unit) acceptable?

## Could not determine

- The harness's ACP session API, so C4/C6 adapters are interface-only.
- Exact details of the recent papers (arXiv 2609.04207, 2609.22610 and 2605.02273 were seen only as search snippets) and the current internals of commercial review tools (Copilot review, CodeRabbit, Graphite ordering and grouping): no primary sources were read.
- Whether `znkr.io/diff` implements histogram: unconfirmed (https://pkg.go.dev/znkr.io/diff).
- Real-world near-miss recall of B7: it needs the agent-diff corpus.

## Sources

References, read in this study:
- VS Code:
  - `src/vs/editor/common/diff/defaultLinesDiffComputer/{defaultLinesDiffComputer,heuristicSequenceOptimizations,computeMovedLines}.ts`
  - `algorithms/{myersDiffAlgorithm,dynamicProgrammingDiffing,diffAlgorithm}.ts`
  - `verifyLinesDiff.ts`, `linesDiffWithFallback.ts`
  - `browser/widget/diffEditor/features/hideUnchangedRegionsFeature.ts`
  - `browser/widget/multiDiffEditor/`
- Zed (ideas only, GPL): `crates/buffer_diff/src/buffer_diff.rs` (imara Histogram + `postprocess_lines`, staged/unstaged secondary status), `crates/action_log/src/action_log.rs` (diff base, user vs agent authorship, keep/reject), `crates/agent_ui/src/agent_diff.rs` (Keep/Reject UI), `crates/git_ui/src/project_diff.rs`.
- Helix: `helix-vcs/src/diff.rs`, `diff/worker.rs` (Histogram + IndentHeuristic, size caps).
- CodeMirror merge: `src/diff.ts` (scanLimit/timeout, imprecise fallback), `src/chunk.ts` (`precise` flag).
- difftastic: `manual/src/{tree_diffing,tricky_cases,line_diffing}.md`, `src/options.rs` limits.
- golang/tools: `internal/diff/{diff,ndiff,unified}.go`, `internal/diff/lcs/{doc,old}.go`.
- Earlier attempt: an earlier prototype's design record on code tours.

Web (2025–2026 items seen via search snippets unless noted):
- File ordering in review: https://arxiv.org/pdf/2609.04207 ; https://arxiv.org/pdf/2306.06956 ; https://arxiv.org/pdf/2506.10654
- Review of agent PRs: https://arxiv.org/pdf/2605.02273 ; https://arxiv.org/pdf/2509.14745
- Review size: https://smartbear.com/learn/code-review/best-practices-for-peer-code-review/
- GitHub viewed-state reset: https://github.blog/news-insights/product-news/mark-files-as-viewed/
- Cursor Bugbot: https://cursor.com/docs/release-notes/bugbot ; review-state loss: https://forum.cursor.com/t/review-of-changes-done-in-agent-chat-window-disappears-after-cursor-restart/163021
- Zed split diffs: https://zed.dev/blog/split-diffs
- imara-diff 0.2 postprocess/slider heuristic: https://docs.rs/crate/imara-diff/0.2.0/source/src/slider_heuristic.rs
- Go diff with indent heuristic: https://pkg.go.dev/znkr.io/diff
- Haggerty diff-slider tools (indent heuristic origin): https://github.com/mhagger/diff-slider-tools

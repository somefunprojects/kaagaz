# review/gounits: decisions and doubts

Written 2026-11-20 (milestone M3, ruling R25). Go review units from `go/ast` (note 02 B2, A8)
and the tier-1 signals (B4) that fit; review/reviewdoc turns them into reasons and its checker
re-derives them (see review/reviewdoc/DECISIONS.md, "M3").

1. **A unit is one top-level declaration**, with its doc comment and the lines up to the next
   declaration's doc comment (its *region*). Lines before the first declaration are the
   `package` unit. Keys: `func Name`, `func (T) Name` (receiver base type), `type A`,
   `var a,b`, `const X`, `import`; repeats get `#2`.
   In an ADDED file every piece that holds an import carries the `package` key too, so the
   package clause and the imports are one unit (front, 2026-12-14; review/reviewdoc/DECISIONS.md,
   "An added Go file has one head, its creation row first"); the creation itself (the `KindAdd`
   change) stays a unit of its own. A changed file's `package` and `import` units stay apart.
2. **Split, not rewrite.** `Split` copies the change set (struct copy keeps its manifests) and
   cuts each `KindHunk` of a parseable Go file where its old and new lines change declaration;
   pieces are paired in order by key (a key only on one side becomes a deletion or insertion
   piece). If the keys cross, or the pieces do not concatenate back to the hunk byte for byte,
   the hunk stays whole and its declarations share one unit. `FileChange.Units` groups changes
   sharing a key (union-find). Truth path: `changeset.Coalesce` joins touching pieces before
   diffcore's canonical-form check; `Apply` and `ledger.Verify` re-apply the pieces as they are.
   Inner (word-level) edits of cut hunks are dropped (display hints).
3. **Fallback.** A side that does not parse, or is over `MaxBytes` (8 MiB), leaves the file in
   hunk units and `Analysis.Problem` says why; `NewProblem` (target broken) is a suspicion.
4. **Signals compare whole declarations by key**, never hunks: signature tokens (comments
   dropped, automatic and written semicolons equal; a var's initial value left out); AST counts
   of panic/recover calls, control keywords, goroutine/channel/select/sync/atomic uses, testing
   assertions; and the error paths (9). Exported API and new-exported signals are skipped in
   `_test.go` files (not importable API); removals are not. All are hints (ruling R36).
5. **Two classes demote, each proved of the whole file; comments only is a label** (ruling
   R36, narrowed after the second review of its demotion proofs; `format.go`). `ClassFormat`
   is claimed when, between the base file and the base with the unit's hunks alone applied,
   the files have as many lines, every line that differs holds no comment (nor a part of one)
   and is equal once spaces and tabs are dropped, and the token streams are equal with
   comments. So nothing a tool reads of a comment (its text, group, line, column) can change,
   and no line break comes or goes. `ClassLineEndings` (`LineEndingsOnly`, asked by
   review/reviewdoc of a change the change set calls one of line endings): the files are equal
   once every CR LF is LF, and the token streams are equal with comments. The rule "every
   comment in its place" (`commentPlaces`) is gone: a comment's column was not in it. The
   unit's own regions are compared first because it is cheap. A declaration moved past another
   has no class: Go runs `func init` and initializers in the order written, and the deletion
   alone changes the file.
   `ClassComments` (tokens equal once comments are dropped) is a label that reviewdoc shows and
   never demotes on: who reads a comment is not known (`go test` reads an Example's last
   comment group, generators read markers). It is set also beside a changed tool comment (7).
   **Doubt:** `applied` (format.go) and `wholeFileEqual` (errpath.go) both apply hunks to the
   base; the second was left where it is because errpath.go was being edited in another
   worktree.
6. No git, no file reads, no exec (TestNoExec covers this package).
7. **A comment a tool reads is code** (review of M3, R14; `toolcomments.go`). The added-side
   rule did not see a directive removed, `// +build`, the cgo preamble, `//lint:ignore` or
   `//export`. Now each unit compares, on BOTH sides, the list of tool-read comments in its
   declarations' regions: go/ast's directive form (`//word:x`, `//line `, `//extern `,
   `//export `), `//sys`/`//sysnb`, `+build`, `nolint`, `#nosec`, `lint:`, `/*line `, the
   generated-code header, and any comment right before `import "C"` (or "C" in an import
   block), each with the line breaks around it (0, 1, 2+: a blank line moves a constraint or
   detaches a preamble). Any difference is `SigToolComment`, a suspicion (70). The list is
   coarse and only promotes: since the review of R36's demotion proofs no class depends on it
   (5 holds for every comment). An unchanged directive beside a reformatted body still proves
   `format only`.

8. **Repeated keys pair by content.** Keys number repeats per side, so deleting the first of
   three `var _ = register(..)` made the second "var _". `pairRepeated` gives each new
   declaration of a repeated key the key of the base declaration it pairs with: equal tokens
   with comments, then without, then the rest in order; a new one left over is
   `<key>#new<n>`. Only signals rest on the pairing. No mechanical class does (5): a
   reordering pairs every declaration with itself and is still not "format only".
9. **Error handling is one class rule** (`errpath.go`, ruling R36; it replaces the count of
   err-nil comparisons, then the count per source, both of which cancelled). A declaration's
   tokens are cut into statements at `;`, `{`, `}` (the header of an if, else, for or switch
   runs to its `{`). On the error path: a statement that names an error (`ErrLike`), calls
   `fmt.Errorf`, or assigns a call to `_` outside a range clause; and every statement of a
   block whose header is such a statement, of the `else` after it, and of blocks inside. A
   function's header is never on it. `errChange` compares the two sides of each declaration
   both have: a base statement that is not among the new side's, in order, or a gained blank
   assignment, is `SigErrHandling` (suspicion, 80; `SigErrRemoved` is the same constant);
   statements gained and none lost is `SigErrAdded` (points). Plain names (not called, not
   selected) that vanished are read as the ones that appeared, k-th for k-th, when as many
   did: a local renamed throughout is no change. A renamed name is an error on both sides
   when either spelling is (`err` renamed to `e` keeps its path under the new name), so the
   paths are compared modulo the renaming, not decided by the new spelling alone.
10. **Error names** (`ErrLike`, hint review of R36): `err`, `errs`, `Err`, `error`, `errors`;
   `err` or `Err` then a capital, digit or `_` (`errFull`, `err2`, `ErrStop`); a longer name
   ending in `Err`/`Errs` (`readErr`). A word that starts with err (`errand`, `erroneous`) is
   not one. Types were not used: gounits has no type information without loading imports,
   which is not cheap here. reviewdoc's checker has its own copy of the rule (`ckErrName`).
11. **Assertions** are calls of `Error`, `Errorf`, `Fatal`, `Fatalf`, `Fail`, `FailNow` on a
   parameter declared `*testing.T`, `*testing.B`, `*testing.F` or `testing.TB` in scope (func
   literals included, shadowing respected). Each call counts once; `err.Error()` is no
   assertion, inside a `t.Fatal` or anywhere. It misses assertions through other receivers
   (`s.T().Fatal`, an aliased `testing` import, a helper struct): a hint may miss, never lie.
12. **No unit reads the whole file** (growth audit, 2026-11-26). `Unit` runs once per review
   item; it re-tokenised both sides for its tool comments and scanned every declaration per
   key, so one file of n changed functions cost n x file (x3.7 per doubling). A `Side` now
   keeps a `sideIndex` (toolcomments.go): the declarations of each key and each declaration's
   tool comments, built by the first `Unit`/`toolComments` call (sync.Once) and living with its
   `Analysis`, which review/reviewdoc makes per file per build (`study`; since 13, Split makes it
   and hands it to that build), so it never outlives a load nor is shared between files. Decl keys must not change after that first call
   (pairRepeated runs inside Analyze, before). The next-non-comment lookup is one backward pass
   (a run of k comments cost k^2/2), and `pairRepeated` queues new declarations by text instead
   of tokenising every pair. Output is unchanged: `zz_toolindex_test.go` keeps the old code as
   an oracle over hand-made cases and this repository's own files with random edits.
   Review of it (2026-11-26) found three more, now by set or index with order kept (first
   occurrence wins): Unit's key and name dedup (a unit of n keys was n²), cut's look-ahead
   `has(ns[j:])` (now the last index of each key), errChange's renamed-name lists, and in
   review/reviewdoc linkTask (every named declaration per unnamed item; now by directory and
   name, and by "pkg.Name") and qualifiedNames. `zz_sets2_test.go` (both packages) keeps the
   old cut and linkTask as oracles. Left: rank.go's constant lists, text.go's workspace
   problems x OnlyHere (not file size).

13. **Each Go file is parsed once per load** (Stage 2 L1, 2026-11-27; `shared.go`). The L0
   baseline found the load parsing every Go file twice: `Split` (to cut hunks) and
   review/reviewdoc's `study` (for the signals), together 13-34% and 44-52% of the load on
   Go-heavy trees. Now the loader makes one `Analyses` per load; `SplitWith` keeps each file's
   `Analysis` in it and the document build (`Options.Analyses`, `Session.ReloadShared`) takes it
   instead of calling `Analyze`. Rules: an entry is handed out once and only for a FileChange
   whose every input to `Analyze` is the one it was made from (path, status, content kind, both
   modes' regularity, both sides' nil-ness, length and a seeded `maphash` of the bytes: bytes
   changed in place or a different read of the file miss and are parsed again); `study` calls
   `Done` when it returns, which drops what is left; no session or document keeps it
   (reviewdoc clears it from the Options it stores). The cost is two hash passes over the Go
   bytes. An `Analysis` must therefore stay read-only after `Analyze` except for the index
   built under `sync.Once` (12): Split and the build share it, one after the other.
   `reviewdoc/parseonce_test.go` keeps the old path (plain `Split`, a nil `Analyses`) as an
   oracle over this repository's files with random edits; `TestZZStage2L1Identity`
   (review/changeset, `KAAGAZ_PHASES`) does the same on a fixture.
   Memory: every analysis now lives from Split until `study` reaches its file's last item
   (`study` drops each then; before, it held them all to its end). Peak heap is about the old
   code's (numbers in the advice note, "Stage 2 L1"). **Doubt:** that early drop alone, without
   sharing, cuts the old path's peak far more (genproto-regen ~1.1 GB to ~0.2 GB): sharing spends
   that memory to save the second parse. Keeping both would need Split to work out each unit's
   `Unit` (the only thing `study` reads besides `Problem` and `Package`) and keep no AST.

**Doubt:** the rule reads names, not types (an error in `e` is missed unless renamed from an
error name).
**Doubt:** a block is found from tokens: `if x == (T{}) {` and `for range []T{{1}} {` put a
composite literal's brace where a block's is expected; the statements are then cut
differently, the same way on both sides and in reviewdoc's checker.

**Doubt:** the tool-comment list is a list; a tool that reads a comment in a form not on it
(a new linter's own syntax with a space after `//`) is still demoted with comments-only.

**Doubt:** pairing pieces in order fails for reordered declarations inside one hunk; those stay
whole (one unit of several declarations). **Doubt:** `IsGenerated` matches the header on any
line, wider than Go's "before the package clause" (promote-only, so wider is safe).

## No demotion (ruling R37, 2026-11-20, stream B)

v1 has no demotion: the classes of decision 5 (`ClassFormat`, `ClassLineEndings`,
`ClassComments`) are still proved here, of the whole file, and review/reviewdoc states each as
a label with its proof on an item shown in full; none moves an item to the Mechanical lane or
out of view. Where this file says a class "demotes", read "is a proved label". No code of this
package changed. See review/reviewdoc/DECISIONS.md, "No demotion".


## The shown name is not the key (2026-12-02)

`Decl.Key` of a grouped const, var or type spells every name ("const A,B,…"): it is identity
(pairing sides, marks, `reviewdoc.OrderKeys`, the call order) and stays so. An item's head shows
`Place(keys)` instead: the names when they fit `MaxPlace` (a glance, not a column count), else
the first and a count; the view keeps a place to one row at any width (`view.CellPlace`, cut
with "…"). A unit whose hunk only adds or only removes lines holds one side's key, so the names
that changed are not known from the keys; naming by them would need a field on the item (not
taken). The review text's "in:" line still gives the keys whole. An iota "values moved" signal
was built and dropped (review of 2026-12-02): finding a constant's other side when its group's
key changed needs a name index beside `Decl.Key`, a second matching scheme.

# 17 — One lookup interface: search, references, definition

Status: design, 2026-11-21 (stream B designer), revised after review 1 (answers
in §12) and review 2 (answers in §13); rev 4 applies the lead's lookup
rulings of 2026-11-21 (RULINGS.md; freshness by batch sequence, §5.4). Rulings: R41, R42, R25,
R30, R40(c), R47(2). Inputs: `index/DECISIONS.md`, note 16 §4 and §12 (the gopls front and its
interface), `wire/DECISIONS.md`.

**Built (checked against the code 2026-12-01).** `index/lookup` (`Service`, `Answerer`,
`Implementer`, `DefaultBudgets`), the gopls front `lookup/front` with `lookup/goplsclient`, the
wiring `lookup/serve`, the wire ops in `wire/lookup.go`, and the agent commands
`kgz search|refs|def` in `cmd/kgz/lookup.go` (the command was `dt` when this note was written).
Not built: the `fetch` op and the read-only open of an External definition (§10 item 1); an
External hit is named by its location only (`ui/definition.go`).

## TL;DR

One Go interface, `lookup.Service`, one per workspace on the server half, answers `Search`,
`Refs` and `Def` for both the editor and agents.
1. **One layer answers, and the result names it.** gopls answers Refs and Def on Go files within
   a budget; the index answers everything else, all text search included. Never merged or raced.
2. **"Fresh" is proved by exact numbers or not claimed.** The front stamps each gopls answer with
   the file-change batch and overlay versions gopls had been sent; B compares them exactly with
   the caller's dirty buffers and the folder's current batch, and checks each hit's whole
   identifier in the snapshot. Otherwise `Stale`: returned as computed, never dropped or
   remapped, no time windows. Our classifier groups every hit.
3. **The root guard is one filter on both layers:** a hit's path must be in the manifest. The only
   way out is a Def target under realpath'd `GOROOT`/`GOMODCACHE` from `go env` at Service start,
   reported as External and opened read-only through a fetch confined to those roots. The caller
   cannot name a root. gopls hits in gitignored files are not shown; their count is the last group.
4. **The gopls side is a narrow `Answerer`:** Definition, References, Seq, five errors. A fake drives
   every test. What it needs from the gopls front is one numbered list (§10.1).
5. **A result says what it covers:** `Changed` (fence moved, no hits), `Stale` (older text),
   `Partial` (some of the asked scope not covered: hits dropped, or Go files gopls does not load
   by rule — build constraints, `testdata/`, `_`/`.` directories, nested modules), `Truncated`
   (the limit). A gopls timeout falls back to the index and says so (`TimedOut`).

## 1. Placement

Package `index/lookup` (B's, R28), on `index`, `index/workspace`, `index/classify`; nothing in
`ui/` or `wire/`. The gopls front (note 16 §12, the gopls agent's design) implements `Answerer`.
The editor server feeds the front's overlays through the front's own open/change ops.

## 2. Types

```go
type Kind uint8 // KindSearch, KindRefs, KindDef

type Request struct {
    Kind    Kind
    Query   index.Query // KindSearch only (its Limit is the search limit)
    Pos     *Pos        // KindRefs/KindDef by position; exactly one of Pos and Name
    Name    string      // by name: "ItemID", "view.ItemID", "T.M"
    Limit   int         // KindRefs/KindDef: per-group cut; 0 = the index default
    Dirty   map[string]int64 // editor: every dirty buffer, root-relative path → version as fed to the front; agents: none
    Budget  time.Duration // gopls's share; 0 = default for Kind and caller (§4)
    Agent   bool          // caller is an agent (the wire op): agent budget default
    Ignored bool          // also list gopls hits in gitignored files (§5.1); default count only
}
type Pos struct {
    Path      string // root-relative slash path (an absolute path is resolved, must be inside)
    Line, Col int    // 1-based; Col in bytes, as index.Hit
}

type Hit struct {
    index.Hit        // Path, Line, Col, Text, Test, Token, Classified, Lang, Group, Kind, Container
    Stale    bool    // freshness not proved (§5.4); classed as code, Classified false
    External bool    // Def only: absolute Path under GOROOT/GOMODCACHE; Text via Fetch, no class
}
type Result struct {
    Workspace workspace.ID
    Kind      Kind
    Layer     index.Layer // LayerLanguageServer or LayerIndex
    Fallback  string      // "" when the preferred layer answered; else why not (§4)
    TimedOut  bool        // gopls passed Budget; the index answered (Fallback says so)
    Build     string      // gopls Refs: the configuration it covers, "darwin/arm64 tags=..."
    Counts    [index.NumGroups]int
    Ignored   int         // gopls hits in gitignored files: the last group, after Counts (§5.1)
    Hits      []Hit       // grouped, then path, line, column; ignored hits last, if asked
    Notes     []string    // one per reason: fallback, drops, staleness, coverage
    NotCovered []string   // Partial by coverage: Go files gopls does not load (§5.5; --json only)
    Checked   time.Time   // the snapshot used for guard, classes and freshness
    Truncated bool        // the per-group limit cut, applied to both layers and to ignored hits
    Partial   bool        // part of the scope not covered; Dropped and NotCovered say which
    Dropped   int
    Stale     bool        // any Hit.Stale, or §5.4 (b)/(c), or §6
    Changed   bool        // fence moved: no hits; refresh
}
type Service interface {
    Lookup(ctx context.Context, r Request) (*Result, error)
    Fetch(ctx context.Context, abs string) ([]byte, error) // External files only, read-only (§5.2)
}
type Budgets struct{ Def, Refs, Agent time.Duration } // defaults 1 s, 3 s, 10 s; configurable
func New(ws *workspace.Workspace, ls Answerer /* may be nil */, b Budgets) Service
```

Always grouped (`Counts`, group order); ungrouped is a client sort (R41(1)).

Errors (before any layer runs): `ctx` ended, `ErrEmptyPattern`, a bad regexp, `Pos` outside the
root, `ErrBadRequest` (Search with Pos, Name, Limit or no Query; Refs/Def with both or neither of
Pos and Name, or with a Query). What a layer cannot do is a Fallback, note, Partial, Stale or
Changed.

## 3. The gopls side: `Answerer`

```go
type Answerer interface {
    Definition(ctx context.Context, at Loc) (Answer, error)
    References(ctx context.Context, at Loc) (Answer, error) // declarations included, as the index's
    Seq(ctx context.Context, path string) (uint64, error)  // folder's current batch, after a flush
}
type Loc struct{ Path string; Line, Col int } // absolute realpath; 1-based; Col in bytes
type Answer struct {
    Locs     []Loc            // as computed; never mapped or dropped by the front
    Build    string           // GOOS/GOARCH/tags (and extra directoryFilters) of the view; "" = unknown
    Seq      uint64           // last file-change batch sent to gopls for the folder; 0 = unstamped
    Overlays map[string]int64 // every overlay (dirty buffer) in the folder: abs path → version sent
}
var ErrOff, ErrLoading, ErrRetry, ErrNoFolder, ErrNoIdent error // defined in note 16 §12
```

All of it is the front's interface, defined once in note 16 §12. Zero values are the safe side:
`Seq` 0 (batches start at 1) makes a gopls answer Stale, `Build` "" makes Refs Partial. No
`Status` method: each "cannot answer now" is an error from the call itself. The stamp lists every
overlay of the folder, so the two-way version check of §5.4b is sound (review 2, BIG 2).

## 4. Which layer answers

| Request | Answers | Fallback text when the index answers |
|---|---|---|
| Search | index, always | n/a (gopls has no text search) |
| Refs/Def on a non-Go file | index | "no language server for .x" |
| no Answerer, or ErrOff | index | "gopls off for this repo" (note 04: off until clicked) |
| ErrLoading | index | "gopls loading this worktree" |
| ErrRetry | index | "gopls restarting" / "crashed" / "hung" (its reason) |
| ErrNoFolder | index | "not in a Go module" |
| ctx deadline (Budget) | index; gopls's ctx is cancelled; `TimedOut` | "gopls slow (>Budget)" |
| ErrNoIdent | index, by the identifier at Pos | "not a Go identifier here (comment or string?)" |
| any other error | index | "gopls error: <first 80 chars>" |
| gopls answered, even zero locations | **gopls** | n/a |

- **Sequential.** gopls first, `ctx` cut to `Budget`; the index only if gopls did not answer.
  Refresh runs after gopls answers and is unmeasured: measuring it (kaagaz, kubernetes) is the
  first build step. If it is over 100 ms, gopls's ctx becomes Budget minus the measured Refresh.
- **Budgets** (lead, 2026-11-21): Def 1 s, Refs 3 s, agent callers 10 s, as configurable
  defaults (`Budgets`); a Request's `Budget` overrides. On timeout the index answers and the
  result says which layer answered and why (`Layer`, `Fallback`, `TimedOut`).
- **No retry, no push, no start.** The result says "loading"; the caller asks again if it wants.
  Only the front starts gopls, lazily on the repo's first Go query (§10.1 item 2).
- **By name:** `index.Definitions(Name)`; exactly one goes to gopls by position; otherwise the
  index answers by name, noting up to 5 candidates as `path:line:col`. The position comes from
  disk; if that file is in `Dirty`, the answer is Stale (§5.4b).
- The index keeps its own notes ("by name, not by type", "Go files only").

## 5. `finish`: one pass over either layer's hits

Order: ask gopls, then `ws.Refresh`, then `ls.Seq`, then `finish(snapshot, hits)`, so the
snapshot is at least as new as what gopls saw and every write in it was flushed before `Seq`
returned. The index layer answers from that same snapshot.

1. **Guard (R41(2), second guard).** First, a Loc's root prefix is stripped by comparing it with
   the workspace root case-insensitively when the root's file system is. Below the root, gopls's
   paths come from directory listings, as the manifest's do. A hit is kept only if its
   root-relative path is a key of `snapshot.Files`. There is no exception for buffer paths, so a
   dirty file under a nested worktree cannot pass. The manifest already excludes sibling, nested
   and registered worktrees, ignored files and symlinks. One exception, checked after the worktree
   and symlink exclusions (so a gitignored `.claude/worktrees/x` is still dropped): a hit in a
   gitignored file of this worktree (the index's own ignore rules) is counted in `Ignored`, the
   last group, with the note "N in gitignored files (not shown)" (lead, 2026-11-21). Its hits are
   listed only when `Request.Ignored` asks, Stale, unclassified, cut by the same limit.
   Everything else is dropped and counted (`Dropped`, `Partial`), one note per reason: "outside
   the worktree", "in a file the index skips (generated)", "not in the worktree's files now
   (deleted, or new and unsaved?)", "in a cgo-generated file (GOCACHE)". A Def answer left empty
   by drops says so in the strip, for example "definition is in a generated/cgo file outside the
   worktree". For the index layer the guard never fires, and a test proves that.
2. **External (Def only).** At `New`, `go env GOROOT GOMODCACHE` runs with the workspace root as
   its directory. Each value is used only if it is non-empty, absolute and realpath-resolvable.
   Both are realpath'd. A Loc is External only if it lies under one of them by whole path
   components, and is not under the repository's main checkout or any registered worktree (the
   list is read per call). Refs locations outside the root are always dropped.
   External targets open read-only (lead, 2026-11-21). `Fetch(abs)` is the only read outside
   the root: it realpaths `abs` and applies the same rules (under a root by whole components, not
   in the checkout or a worktree, a regular file), else `ErrNotExternal`. Files over 4 MB give
   `ErrTooLarge`, non-UTF-8 files `ErrNotText`. It returns bytes and never writes. The External
   hit's Text is its line, read through `Fetch`; it has no class. If the front's toolchain uses
   another GOROOT, its stdlib targets drop as "outside the worktree" (accepted, §13 M4).
3. **Fence.** `snapshot.Fence()` runs over the kept hits' directories, as in the index. If the
   boundary moved, the result is `Changed` with no hits.
4. **Freshness and class.** The bytes are always the snapshot's. A gopls answer is fresh only if:
   (a) per hit: the identifier token at (line, col) (from the classifier's spans) equals the asked
   name in full, where the asked name is the token at `Pos`, or the last element of `Name`. Its
   class must be code, not a string or comment. Refs on a package name return import paths,
   which are strings: those hits are Stale by this rule (accepted, §13 S5).
   (b) overlays: `Answer.Overlays` (root stripped) equals the Go and module entries of `Dirty`
   exactly, same paths and versions, in both directions; an agent sends none, so any overlay
   differs. Otherwise every hit is Stale: "unsaved Go text in an open editor buffer" or "your
   buffers changed since gopls answered". This covers the agent asking while the person has
   unsaved edits and the editor's async feed lagging its buffers. When they match, a hit in a
   `Dirty` path is still Stale ("in unsaved text, not checked"), as B checks against disk.
   (c) batches: `ls.Seq` (after Refresh) equals `Answer.Seq`, else every hit is Stale: "files
   changed since gopls answered; ask again". A `Seq` error is Stale with its text. This also
   catches references an agent just added that gopls has not seen.
   Fresh hits are classed by `index.HitAt(snapshot, path, src, line, col)` (the index's own code);
   stale ones are code, unclassified, with our line text. A Def target named unlike the click is
   stale: the safe side.
5. **Coverage (gopls Refs).** A snapshot Go file is NotCovered if gopls does not load it by rule:
   (i) its `//go:build` line or `_GOOS`/`_GOARCH` suffix is false for `Answer.Build`
   (`go/build/constraint`), or it is constrained at all when Build is ""; (ii) it is under a
   `testdata` directory or a directory whose name starts with `_` or `.`; (iii) it is below a
   nested `go.mod` that the root's `go.work` (read from the snapshot) does not `use`, or below any
   nested `go.mod` when there is no `go.work`. Any NotCovered file makes the result `Partial`,
   with one note per rule, for example "gopls: darwin/arm64 only; 3 files not searched", "12 files
   in testdata/ not searched". There is no second query and no index answer for those files: the
   person or agent can run a by-name index search. Rules gopls applies that B does not mirror
   (extra `directoryFilters`) are named by the front in Build (§10.1 item 5).
6. **Cut.** The per-group limit (`Request.Limit`, as the index's rule) applies to gopls hits and
   to ignored hits. `Counts` are computed before the cut, and `Truncated` is set when hits were
   cut.

R42: guard and External rest on R41(2). Proposed RISK.md line (needs a ruling, R42(2)): "lookup
guard: gopls hits kept by manifest key, or gitignored in this worktree (counted, listed on request);
sole exit External Def and its read-only Fetch, under realpath'd go env roots".

## 6. Unsaved buffers in the index layer

The index reads disk only. Index hits in a `Dirty` path are Stale, and any dirty path makes the
result Stale ("N unsaved files not searched"), as it may hold hits the disk lacks. Agents send no
buffers; their answer is the disk as of `Checked`. Searching buffers in the index is not built:
unsaved buffers are flagged Stale only (lead, 2026-11-21).

## 7. Callers

**Editor, cmd-click (R47(2)).** `ui` calls `Lookup{KindDef, Pos: the caret's word, Dirty: every
dirty buffer of the workspace with its version}`. Client and server share one process today, so
`ui` holds a `lookup.Service`. Once the file protocol (note 09) is built, Lookup becomes one of
its ops with the same types as JSON.
One hit opens per R47(2) (a side view if two fit, else a swap with a way back). An External
target opens the same way from `Fetch`, read-only (no edits, no save), labelled "Go library:
<path>". Several hits open a grouped references view (multibuffer, R40(c)); zero hits give one
strip line with layer and reason. The layer is always shown quietly; stale hits carry a mark and
keep `Recheck`. Refs and project search use the same view. Hits inside unsaved Go files, and all
hits when the front's overlays lag the buffers, are marked Stale (§5.4b): flagged, not a bug.

**Agents.** `kgz search PATTERN [-e] [-i]`, `kgz refs NAME` and `kgz def NAME` (a name only, R68;
positions are cmd-click's, in-process) are a
wire operation owned and built by stream A, not B (lead, 2026-11-21); §11 gives A the shapes.
B supplies `lookup.Service` only. Text output is a header per group with its count,
`path:line:col: text` lines, then for example `answered by gopls (darwin/arm64; 3 files not
covered)`. `--json` prints the response.

`Answerer` hides whether gopls is one per worktree (R41) or one per repo (note 16, the lead's
ruling 1). gopls's MCP for agents (note 16 §4) would bypass guard and classes; still the lead's.

## 8. Tests (layer A, no display, no gopls, R30)

`index/lookup/fakels` is a scriptable `Answerer`. Per Loc, it returns locations with
Build/Seq/Overlays, an error, or a block until ctx ends; `Seq` returns a scripted number or error. It records calls and whether ctx was
cancelled. Trees come from `index/internal/fixture`, which runs no git. Every test passes
`Budget` explicitly. Assertions check Fallback, call counts and cancellation, never elapsed time.
1. Search: layer index, `Counts` equal `index.Text`'s, no fake call. 2. Def: layer gopls; a
   location in `x_test.go` lands in tests; one in a string is stale by (a).
3. Each error (Off, Loading, Retry, NoFolder, NoIdent, other) gives its exact Fallback text.
4. The fake blocks past Budget: Fallback "gopls slow", `TimedOut`, layer index, and the fake saw
   ctx cancelled. With Budget 0, the fake's ctx deadline is the `Budgets` value for Kind, or
   `Agent` when the request is an agent's.
5. Guard: the fake returns a sibling worktree, a nested `.claude/worktrees/x` (also with that
   path in `Dirty`), an ignored file, a file deleted after the answer, a GOCACHE cgo file,
   `/etc/hosts`, a root spelled in another case (on a case-insensitive file system it is kept),
   and GOROOT. GOROOT survives as External for Def and is dropped for Refs. Dropped and the notes
   are one per reason. The ignored file is in `Ignored`, not `Dropped`, and its hit appears only
   with `Request.Ignored`.
6. External spelling: an empty GOROOT gives no External. `/x/go` vs `/x/gofoo` is not a prefix
   match. A symlinked GOROOT matches its realpath. GOROOT inside GOMODCACHE (GOTOOLCHAIN) works.
   A registered worktree under GOPATH is dropped. `Fetch` returns a GOROOT file and refuses
   `/etc/hosts`, a root-relative path, a symlink out of GOROOT, a directory, a worktree file, a
   5 MB file and a non-UTF-8 file.
7. R41: the same symbol edited differently in two worktrees, two Services, and one fake answering
   both roots' paths. Each result holds only its own root's hits.
8. Freshness: `ItemIDs` at an `ItemID` hit is Stale. Overlays equal to Dirty's Go entries:
   fresh, except hits inside a dirty file; an extra overlay, a missing one, or a version off by
   one either way: all Stale; a `.md` path in Dirty changes nothing. `Seq` equal: fresh; differing
   by one, `Answer.Seq` 0, or a `Seq` error: Stale.
9. Coverage: a `_windows.go` file and a `//go:build linux` file with Build "darwin/arm64"; a Go
   file in `testdata/`, in `_old/` and in `.cache/`; a Go file under a nested `go.mod` without
   `go.work`, and one under a nested module that `go.work` uses (covered). Each uncovered one is
   in NotCovered with its rule's note; Build "" covers no constrained files. All are Partial.
10. Cut: 3000 gopls Refs with `Limit` set give Counts 3000, the limit kept, and Truncated; the
    same for ignored hits.
11. Boundary moved: Changed. Name with one or two defs; a non-Go file; a Pos in a comment; each
    bad-request shape (including Search with Limit). Index with Dirty: dirty-path hits Stale; a
    dirty path without hits still makes the result Stale.
12. Over the wire (A's tests): the §11 ops via `wire/inproc` and `wire/sock` with `each`.

## 9. Not built (deliberately)

Merging, comparing or racing layers; a second gopls query for other build configurations, or an
index answer for files gopls does not cover; mapping positions through edits; waiting for
writes to settle or any time window; push, retry or starting gopls; caches; index search over buffers; writing External
files or reading outside the go env roots; hover, rename, diagnostics, symbols; other language
servers; peek (R47(2)); gopls's MCP for agents; the `kgz` wire ops (A's); and anything inside the
gopls front are not built by B.

## 10. Decisions (lead, 2026-11-21)

1. **External definitions open read-only**, not location only: `Fetch`, confined to the
   realpath'd go env roots by the §5.2 rules; the editor shows them read-only (§7).
2. **gopls hits in gitignored files** are not shown by default; their count is the result's own
   last group (`Ignored`), so nothing is silently dropped (§5.1).
3. **Timeouts:** Def 1 s, Refs 3 s, agent callers 10 s, as configurable defaults (`Budgets`). On
   timeout the index answers and the result says which layer answered (`TimedOut`, §4).
   Withdrawn 2026-12-01 (after a gopls wait experiment): `Budgets` is deleted. Refs
   and Def wait for gopls; only an agent's `budget_ms` (default 30 s, `wire.DefaultBudget`) bounds
   the wait, and running out answers "gopls not ready", no hits, never the index.
4. **`kgz search|refs|def` is a wire operation owned by stream A**, not built by B; shapes in §11.
   Not covered by this answer, still the lead's: exposing gopls's MCP (note 16 §4), and amending
   R41's "one server per worktree" to "per repo, behind `Answerer`".
5. **Unsaved buffers** are flagged Stale only, not searched (§6, unchanged).

### 10.1 Needs from the gopls front

Each is settled by the lead's lookup rulings (RULINGS.md, 2026-11-21) or is an interface that
note 16 §12 defines; none is open.
1. Locations come back as computed, never dropped or remapped; v1 maps no positions. `finish`
   judges drops (§5.1) and staleness (§5.4). Settled: ruling 2.
2. Only the front starts gopls: lazily on the repo's first Go query, stopped after idle; never
   the editor client or an agent, and B never starts it. That first query gets `ErrLoading`.
   Settled: ruling 1.
3. Freshness stamp: `Answer.Seq` (last batch sent for the folder; 0 = unstamped) and
   `Answer.Overlays` (every overlay, i.e. dirty buffer, in the folder, with its version), and
   `Seq(path)`, which returns only after the front has forwarded every change made before the
   call. Compared exactly (§5.4b, c); no `Sent`, `Clean` or time window. Settled: ruling 3;
   interface in note 16 §12.
4. Errors: `ErrOff`, `ErrLoading`, `ErrRetry`, `ErrNoFolder`, `ErrNoIdent`, as note 16 §12
   defines them. Interface.
5. `Build`: GOOS/GOARCH/tags of the answering view plus any `directoryFilters` beyond
   `.claude`/`.worktrees`; "" when unknown, so every constrained file is NotCovered. Interface.
6. Pending Piyush (assumed, not decided): stock gopls, one session with every worktree as a
   folder, no patch; the cache-sharing patch is parked as research. `Answerer` does not depend on it.

## 11. Wire shapes for `kgz search|refs|def` (A's pointer)

A owns and builds these; B's `lookup.Service` answers them. JSON names are A's to pick; the
content is fixed. No op has a side effect, so none carries a retry key (wire 7a); the stream is
one workspace (wire 3a), so no op names a root.
- **`search`** request: `pattern`, `regexp`, `ignore_case`, `limit` (per group; `Query.Limit`).
- **`refs`, `def`** request: exactly one of `pos {path, line, col}` (root-relative or absolute
  inside the root; 1-based; col in bytes) and `name`; `limit` (per group; `Request.Limit`, also
  cuts ignored hits); optional `budget_ms` (default the agent budget, 10 s); `ignored` (list
  gitignored hits, default false). Agents send no buffers.
- **Response** (all three): `layer` (`gopls` | `index`), `fallback` (reason text, "" if the
  preferred layer answered), `timed_out`, `build` (refs from gopls), `groups` in group order, each
  `{group, count, hits[]}`, with `ignored {count, hits[]}` always last (hits only if asked); each
  hit `{path, line, col, text, group, test, classified, stale, external}`; flags `stale`,
  `partial`, `truncated`, `changed`; `dropped` (an int); `not_covered[]`; `notes[]`; `checked`
  (time).
- **`fetch`** (External only): request `path` (absolute, from an `external` hit); response
  `{path, text, read_only: true}` (UTF-8, at most 4 MB), or the error `not_external`,
  `too_large`, `not_text` or `io`. Never writes.
- Errors are the §2 request errors and the four `fetch` errors only; every layer failure is a
  `fallback`, never an error.

## 12. Answers to review 1

| Id | Outcome | How |
|---|---|---|
| B1 | narrowed (rev. 2) | any unsaved Go text makes the gopls answer Stale; no overlay version check (§5.4b) |
| B2 | narrowed | snapshot taken after the answer; rev 4: Stale if the folder's batch `Seq` moved since the answer (§5.4c), replacing the `Sent − W` ctime window |
| B3 | fixed | realpath'd, non-empty roots from go env at `New`, component compare, worktrees excluded; opened read-only by `Fetch` under the same rules (§5.2) |
| B4 | narrowed | Refs states `Build`; files gopls does not load by rule are NotCovered and Partial; no second query (§5.5) |
| S1 | fixed | explicit Budget; no elapsed-time asserts (§8) |
| S2 | fixed | whole identifier token compare (§5.4a) |
| S3 | fixed | the asked name is the token at Pos, or the last element of Name (§5.4a) |
| S4 | fixed | References always includes declarations, as the index does (§3) |
| S5 | fixed | per-group cut applies to gopls too (§5.6) |
| S6 | fixed | `Status` removed; `ErrOff` added (§3) |
| S7 | fixed | the front's own open/change ops, fed by the editor server (§1) |
| S8 | fixed | sentence deleted |
| S9 | fixed | cgo/GOCACHE and generated reasons noted and stated in the strip (§5.1, test 5) |
| S10 | fixed | External opens read-only through `Fetch`, confined to the go env roots (§5.2, §10 item 1) |
| S11 | fixed | root prefix compared by the file system's case rule (§5.1) |
| S12 | narrowed | measurement is the first build step; over 100 ms it comes off gopls's ctx (§4) |
| S13 | fixed | holds under 1:1 or N:1; wire part decided (§10 item 4); MCP and R41 parts still the lead's |
| S14 | fixed | ErrBadRequest shapes listed (§2) |
| S15 | narrowed | RISK.md line proposed; adding it needs a ruling (§5) |

## 13. Answers to review 2

| Id | Outcome | How |
|---|---|---|
| BIG 1 | narrowed | NotCovered lists every Go file gopls skips by rule (constraints, `testdata/`, `_`/`.` dirs, nested modules outside go.work), one note per rule; no index answer for them (§5.5, test 9) |
| BIG 2 | fixed (rev 4) | the front stamps every overlay of the folder, so overlay versions are compared exactly in both directions; `Clean` removed (§3, §5.4b) |
| BIG 3 | fixed | every need from the front is a numbered item with its safe default, to confirm with the note 16 owner (§10.1) |
| M1 | accepted | a change gopls had not been sent gives Stale with "ask again", no wait loop; rev 4: by batch `Seq`, not by W (§5.4c) |
| M2 | fixed | `Request.Limit` for Refs/Def; `limit` on §11 `refs`/`def` (§2, §5.6) |
| M3 | fixed | the guard's buffer-path exception removed; only manifest keys pass (§5.1, test 5) |
| M4 | accepted | stdlib Defs drop with a note if the front's toolchain uses another GOROOT; taking roots from the front would add a need |
| M5 | fixed by BIG 2 | a by-name position in a file with unsaved text yields a Stale answer (§4, §5.4b) |
| S1 | fixed | `dropped` is an int; ignored hits obey the limit (§5.1, §11) |
| S2 | fixed | `fetch` capped at 4 MB, UTF-8 only; errors `too_large`, `not_text`, `io` (§5.2, §11) |
| S3 | fixed | registered-worktree list read per call (§5.2) |
| S4 | fixed | gopls's ctx is Budget minus the measured Refresh (§4) |
| S5 | accepted | package-name Refs hits (import paths) are Stale by rule (§5.4a) |

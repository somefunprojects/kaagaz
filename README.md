# kaagaz

kaagaz is a code and Markdown editor written in Go, for people who read, review and edit code
alongside AI coding agents.

It is young and in daily use by its author for Go work, on macOS and Linux (X11). Expect rough edges.

**Works today:**
- You and an agent can edit the same file at once; neither side's changes are silently lost.
- Comments on lines of code go to the agent as one batch (over ACP, to a host app, or to a terminal).
- Review of a change against the default branch: code, tests and generated files apart; tick what you read.
- Go navigation through gopls: definition, references, rename.
- Runs on its own (`kgz`) or inside a Go or Fyne application.

**Not yet:** languages other than Go get plain highlighting only; no Windows or native Wayland; no Vim
or Emacs keys.

**Build and run** (Go 1.26 or newer, cgo; on Linux add `-tags nowayland`):

    go run ./cmd/kgz path/to/file

More: [running it](#running-standalone-kgz) · [embedding guide](embed/INTEGRATE.md) ·
[how agents build this project](docs/how-this-project-is-built.md) · [licence](LICENSE)

## What it does

- **Co-edit safely with agents:** linear revision log per buffer, rebase and conflict detection
  (never silent merges), per-actor undo/redo, and a conventional save/discard close dialog.
- **Range comments delivered to agents:** comment on code or review lines anchored by live markers
  and quotes; comments survive undo, redo, and line moves, and send as a batch to the active agent
  session.
- **Change review:** full diff review tab sorted by importance, per-item folding, local review
  marks, and hunk-coverage checks.
- **Direct Markdown prose editing:** `.md` files open in Prose Mode by default (proportional font,
  three heading sizes, always-visible dimmed syntax, viewport-width wrapping, blockquote bars,
  highlighted fenced code cards, smart list Enter), with `ctrl-alt-M` to toggle raw source.
- **Daily-driver navigation & editing:** two-side splits where everything is a tab (files, review,
  search results, keys list), VS Code and JetBrains (`-keys jetbrains`) presets, quick open, find
  and replace across files, breadcrumbs/outline, and Go definitions, references, implementations,
  go-to-symbol, and rename via a lazy per-repo `gopls` pool (capped at 3 processes) plus a built-in
  index.
- **Remote client/server:** `remote/server` embeds in a macOS or Linux server (zero UI imports) and
  serves files, search, diffs, `gopls`, and `kgz` CLI relays to the client editor over one
  host-supplied `io.ReadWriteCloser` byte stream per worktree.

## Running standalone (`kgz`)

```sh
go run ./cmd/kgz                         # open current workspace
go run ./cmd/kgz -keys jetbrains         # JetBrains key preset (default: VS Code)
go run ./cmd/kgz path/to/file            # open a file in its git worktree
```

When an editor is running, `kgz` talks to it over its control socket (`KGZ_SOCKET`,
`KGZ_WORKSPACE`, `KGZ_SESSION`):

```sh
kgz open path/to/file:42
kgz comment path/to/file:10-20 "why this?"
kgz review text                          # page 1; --page N, or --all for the whole text
kgz search "pattern"
kgz def SymbolName
kgz refs pkg.SymbolName
```

## Embedding in a Go or Fyne app

See [embed/INTEGRATE.md](embed/INTEGRATE.md) for the complete integration guide:

- **Part 1:** Any Go application (`embed`)
- **Part 2:** A Fyne application (`embed/fyne`)
- **Part 3:** Remote workspaces (`remote` and `remote/server`)

`cmd/miniharness` is the reference Fyne host with a terminal and `kgz` over a socket.

## Architecture

Everything above `backend/giosurface` is pure Go with no UI toolkit imports. See
[notes/design/ARCHITECTURE.md](notes/design/ARCHITECTURE.md) for the full design map.

| Package | Responsibility |
| --- | --- |
| `sumtree`, `text/` | persistent B+tree sum-tree, UTF-8 rope, revision log, rebase, per-actor undo, live markers |
| `view/` | display source, variable-height row tree, layout, paint lists, input, IME sync, direct markdown prose |
| `ui/` | tabs, two-side splits, headers/breadcrumbs, search & replace, close modal, keymaps, control handlers |
| `comments/` | sidecar comment store, live marker anchors, orphan detection, batch delivery |
| `review/` | content-manifest changesets, ledger, folding, local review marks |
| `index/`, `lookup/` | fast workspace text/symbol index and lazy per-repo `gopls` supervisor (`lookup/front`) |
| `wire/`, `remote/` | binary framed control & bulk protocol, reconnecting remote client, headless `remote/server` |
| `embed/`, `embed/fyne/` | Go and Fyne embedding APIs (`StateDir`, sleep/wake, close seam, remote wiring) |
| `backend/giosurface/` | Gio low-level window, draw ops, text shaping, and IME surface |
| `cmd/kgz/` | standalone editor and CLI client |

## Testing

```sh
go test -short ./...     # fast unit tests in the root module
./scripts/check fast     # full serialized check suite across modules
```

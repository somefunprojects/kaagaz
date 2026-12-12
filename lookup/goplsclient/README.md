# goplsclient

`lookup/goplsclient` is a small Go client (stdlib only) that drives a single stock `gopls` process over stdio using LSP JSON-RPC with `Content-Length` framing.

## What this package promises

- **Lifecycle**: `Start` spawns a caller-specified `gopls` binary in its own process group and runs `initialize` / `initialized` with initial workspace folders; `Shutdown` / `Close` send `shutdown` + `exit` and force-kill gopls after a timeout; whenever gopls exits (cleanly, killed, or crashed) its whole process group is killed before gopls is reaped (never after; members are not waited for); unexpected exit fails pending and later calls with `ErrExited` without hanging or leaking goroutines.
- **Folders & disk events**: `AddFolders`, `RemoveFolders`, `ChangeFolders`, and `DidChangeWatchedFiles` notify `gopls` of workspace folder and disk file changes (`FileCreated`, `FileChanged`, `FileDeleted`).
- **Open buffers**: `DidOpen`, `DidChange` (full text + version), and `DidClose` maintain unsaved buffer overlays and snapshot them at request send time so in-flight responses convert against the text `gopls` saw.
- **Queries**: `Definition` and `References` return plain Go structs (`Location`) with cleaned absolute paths, zero-based lines, and UTF-8 byte columns. Columns convert against the open buffer text sent with the request, else the file's bytes on disk now, and are trusted only if the converted range is exactly the expected identifier (the one under the query position) (rulings R64a). Otherwise, or with no range, `Location.ColumnsUnconverted` is set with gopls's UTF-16 columns. A result whose URI is not a local file is dropped. See DECISIONS.md.
- **Cancellation & server requests**: Every call honors `context.Context` (`$/cancelRequest` on cancel); server-to-client requests (`workspace/configuration`, `client/registerCapability`, `window/workDoneProgress/create`, `workspace/workspaceFolders`, `workspace/applyEdit`, etc.) are answered asynchronously.

## What this package does NOT do

- Process supervision, lazy startup, idle shutdown, crash restarts, or footprint caps.
- Result freshness stamps, sequence numbers, worktree guards, or OS file watching.
- Result or cross-call file caching.
- Completions, hover, diagnostics, rename, or editor/HTTP/UI wiring.

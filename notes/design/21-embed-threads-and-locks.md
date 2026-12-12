# 21. Embed: threads, locks, channels and who waits for whom

Kept map of `embed`, `embed/fyne` and `backend/giosurface` for someone putting the editor in a
Fyne app. Written by reading `editor` at a4dac420 (2026-11-26), without a Go toolchain
and without the Gio or Fyne source: nothing here was run. Lines marked **(Gio, from memory)** or
**(Fyne, from memory)** describe library code that could not be read here; check them before
relying on them. When the code changes, change this file in the same commit.

## 1. The one fact everything follows from

On macOS the view's UI goroutine only runs while the host's main thread waits for it.

- AppKit calls Gio's view on the main thread (draw, input, focus, resize, removal). Gio hands the
  event to the goroutine that called `Window.Event` and the main thread waits until that goroutine
  comes back for the next event **(Gio, from memory: `eventLoop.deliverEvent`; our code says the
  same at `embed/embed.go:1494`, `backend/giosurface/view.go:434`, `gio.go:486`)**.
- That goroutine is `View.run` (`view_darwin.go:80,87`) in `surface.loop` (`gio.go:269`), which
  calls `client.Event` / `client.Frame` (`embed/client.go:256,299`), which run the queued jobs
  (`client.go:110`) and then `ui.Workspace.Event` / `Frame`.

So, on macOS:

1. Every millisecond spent in a frame, an event or a queued job is a millisecond the host's main
   thread is stopped. Disk, a lock someone holds across an fsync, a font file: all of it.
2. Anything the UI goroutine waits for that needs the main thread is a deadlock.
3. Any lock the host's main thread holds when it enters AppKit is a deadlock if the UI goroutine
   wants it (R101's rule).

On Linux there is no such coupling: Gio runs each view's X loop on the view's own goroutine
(`view_linux.go:125,165`), native calls go through one package goroutine (`postMain`,
`view_linux.go:710`), and the host's thread never waits for a frame.

## 2. Threads and goroutines

"R" = has a recover. Nothing in this table goes through `internal/safego`.

| Name | Started at | Lives | Runs | R |
|---|---|---|---|---|
| **Host main thread** | the host | process | every `Editor` and `Pane` method the host calls there; on macOS also every view-to-host callback and every native view call | no |
| **View UI goroutine** (one per attached editor) | `view_darwin.go:80`, `view_linux.go:125` | Attach to Gio destroying the view | `surface.loop` (`gio.go:269`): `client.Event`, `client.Frame`, input-method calls, all of `ui.Workspace` | only inside ui (`ui/workspace.go:1874` guard, off when `strict`); client jobs (`client.go:128`) and `observe` are outside it |
| Waker (one per view) | `gio.go:495` | the view | `Window.Invalidate` when woken | no |
| Timed wake | `gio.go:916` `time.AfterFunc` | one shot; may fire after the view ended | `Window.Invalidate` | no |
| Wake hop | `client.go:144`, `view.go:377`, `view_darwin.go:301` | one shot | the view's wake, off the caller's thread | no |
| Dispatcher (one per editor) | `events.go:145` | New to Close | the host's `OnEvent` and `OpenElsewhere`, one at a time (`events.go:176`) | **no** |
| Open goroutine (one per Open, Reveal, session reopen) | `embed.go:842` (`spawn`) | until its file is shown, or Close | `store.Stat` (`:761`), workspace creation (`:852`), the file read, then waits for its job on the UI goroutine (`:828`) | no |
| Reopen readers (up to 8 at once) | `session.go:349` | New with a StateDir | `ws.Load` through the Store | no |
| Session writer | `session.go:469` timer, then `:474` | one shot per second of changes | `session.json` write and fsync | no |
| Surface drain | `embed.go:1665` | until the view-call queue is empty | view calls asked while another caller made its two rounds | view calls recovered and logged |
| Close's work (`finish`) | `embed.go:1912` | Close to Done | waits for the view's end, closes the workspace, Book, StateDir lock | no |
| Close's waiter | `embed.go:1913` | Close + CloseWait at most | closes `Done` | no |
| Close retry | `closing.go:225`, `:267` | 0.5 s at most | `decide` again while input is being taken in | no |
| Outcome teller | `closing.go:290` | one shot | the host's `OnCloseOutcome` | **no** |
| Book adopt retry | `bookhold.go:164` timer | one shot, 2 s | `adoptBook` | no |
| Serve | `embed.go:842` via `serve.go:72` | Serve to Close | the control listener | no |
| Remote lookup mode | `lookups.go:101,138` via `spawn` | 5 s at most each | one RPC | no |
| Outbox worker and its port calls | `agentport/outbox.go:898,1091` | workspace | Book delivery states (fsync under `o.mu`), the host's `Deliver` | yes (`outbox.go:914`, `deliver.go:356`) |
| Pane sync ticker (one per pane) | `embed/fyne/pane.go:423` | New to Close or Done | `fyne.Do(p.sync)` every 50 ms | no |
| **Linux only:** package main queue | `view_linux.go:715` | process, never ends | every native X call, `settle`, the host's `OnFocus` and `OnHostPress` | **no** |
| **Linux only:** host connection reader | `view_linux.go:95` | process, never ends | X events of the parent windows | no |

macOS has no editor thread for native calls: `postMain` is `dispatch_async` to the main queue
(`view_darwin.go:219`, `view_darwin.m:640`), so those run on the host's main thread in a later turn.

## 3. Locks

"Host" = can be taken on the host's main thread. "UI" = can be taken on the view's UI goroutine.

| Lock | Where | Host | UI | Held across |
|---|---|---|---|---|
| `Editor.mu` | `embed.go:296` | yes, nearly every method | yes (`bk`, `Focus` in a job, `callSurface`) | nothing that waits, with three ui calls inside it at workspace install: `ws.Place`, `PlaceInitial`, `ws.SetWake`/`SetOnChange` (`embed.go:1020-1038`), plus one send on `serving` (buffer 1, sent once) |
| `Editor.order` | `embed.go:293` | yes (`Open` -> `place`, `:608`) | no | `ws.Place()` (takes `Workspace.mu`), and `Editor.mu` at install (`:1019-1020`) |
| `Editor.create` | `embed.go:291` | **never** (R101, watched in tests) | never | Store reads, `ui.NewContext`, `ws.Close`, `Book.TakeDrafts` |
| view-call queue `sfq` + `sfBusy` (a flag, not a mutex) | `embed.go:302-303`, `:1641` | yes | yes | the owner makes the view's calls with no mutex held; others queue and return |
| `client.mu` | `client.go:32` | yes (`do`, `State`) | yes | nothing |
| `client.gateMu` | `client.go:44` | yes (`Close`, `Sleep`: `look`, `shut`) | yes (`enter`, every input) | nothing (a test hook, `shutHook`, runs before it) |
| `dispatcher.mu` | `events.go:136` | yes (`post` from any method) | yes | nothing; the callback runs unlocked |
| `hostPort.mu` | `deliver.go:102` | yes (`Ready`, `Turn`) | no | nothing |
| `hostPort.emit` | `deliver.go:111` | **yes** (`Ready`, `Turn` -> `emitAll`, `:434`) | no | the outbox's subscriber, which takes **`Outbox.mu`** (`outbox.go:888`) |
| `Outbox.mu` | `agentport/outbox.go` | through `emit` above | yes (`ws.BatchDelivery` in `observe`, `client.go:435`) | **the worker's whole pass, Book writes with fsync included** (`outbox.go:906-910`, `:378,420,769`) |
| the Book's lock | `comments` | yes (`Sleep` -> `atRisk`, `embed.go:2115`) | yes (`observe`, `client.go:432`) | journal append and fsync |
| `session.mu`, `session.wmu` | `session.go:66,69` | `mu` yes (`Sleep` -> `failed`) | `mu` yes | `wmu`: the session file's write and fsync, never on Host or UI |
| `holders`, `bookHolders` (process-wide) | `session.go:127`, `bookhold.go:30` | yes (`New`, `Close`) | no | `holders`: a non-blocking `flock` and `Editor.mu` |
| `lookupCtl.mu` | `lookups.go:26` | yes | no | `front.Handle.SetMode` (takes `lookup/front` locks) |
| `Workspace.mu` | `ui` | yes (`Open`, `State`, `Unsaved`, `Close`) | yes | short data sections in what was read |
| `Document.mu` | `view/closestate.go:89` | yes (`State`, `Unsaved`, `Close`, `Sleep`) | yes | not read to the end; see section 7 |
| `fileid.Names.mu` | `internal/fileid/fileid.go:66,73` | **yes** (`Open` -> `Opening.For` -> `Workspace.rel`) | yes | **`os.Stat`** (`:74`) |
| `View.mu` | `giosurface/view.go:166` | yes | yes | nothing; native calls are made after it is let go (`view.go:436-441`) |
| `views` (macOS), `lx.mu` (Linux) | `view_darwin.go:26`, `view_linux.go:39` | yes | yes | map work; on Linux one `dtx_watch_parent` (three `XSync`) at a view's start (`view_linux.go:218-223`) |
| `fallback` (process-wide) | `giosurface/fallback.go:43` | no | **yes** | **a glob and a read of every system fallback font** the first time a non-ASCII character is shaped (`fallback.go:311-327,433`) |
| `windowGate` (channel, buffer 1) | `view.go:710` | no | no (the view's goroutine, before its loop) | from before Gio makes the window until the view is taken (`view.go:507`) or first frame (`gio.go:351`) |
| `themeHub.mu` | `embed/fyne/pane.go:224` | yes | no | map work |
| C: `mu`, `gmu`, `asker_mu` (Linux) | `view_linux.c:50,151,883` | `asker_mu` yes (`WindowActive`) | `mu`, `gmu` yes | `asker_mu`: one X round trip on its own connection |

## 4. Channels and queues a host-thread method or a UI callback touches

| Channel | Buffer | Sender | Receiver | If the other side is gone |
|---|---|---|---|---|
| Gio's event hand-off **(Gio, from memory)** | 0 | main thread | View UI goroutine | the main thread waits: section 1 |
| `client.jobs` (slice) | unbounded | any `Editor` method (`client.go:82`) | UI goroutine, at its next event or frame only (`client.go:110`) | **grows while there is no workspace or no view**, and while the view is hidden if a hidden view gets no frames (`view.go:309` says it gets no events; not decided by reading, check on a display); all of it then runs in one event |
| `dispatcher.q` (slice + cond) | unbounded | anyone (`events.go:149`) | dispatcher | grows while the host's `OnEvent` is slow or stuck; dropped at Close |
| `sfq` (slice) | unbounded, frames and scales coalesce | host methods (`embed.go:1613`) | whoever owns `sfBusy` | a call queued after Close began is dropped (`:1614`) |
| `Editor.done` | closed once | Close's waiter (`embed.go:1914`) | the host | always closes: after `finish`, or after CloseWait (2 s) |
| `Editor.ready` | closed once | `load` (`embed.go:475`) | Open goroutines, `finish`, `countUnsent` | closes in New, or up to 30 s later when a StateDir is being handed over (`:452-458`) |
| `Editor.making` | closed once | `Attach` (`embed.go:1518`) | `finish` (`:1992`) | closes when the view maker returns |
| `Editor.serving` | 1 | workspace install, under `mu`, `order` and `create` (`embed.go:1033`) | Serve's goroutine | one send, never blocks |
| open's `done` | closed once | the Open's job on the UI goroutine (`embed.go:809`) | the Open goroutine (`:828`) | the goroutine stays until Close if no view ever draws |
| `holder.released` | closed once | the closing editor's `finish` (`session.go:167`) | **`New` on the host thread, 1 s at most** (`session.go:138,176`; `embed.go:448`) | times out: see C2 |
| `View.done`, `View.closing` | closed once | `finish` (`view.go:681`), `Close` | embed's `finish`; the gate wait | `done` never closes if Gio never destroys the view |
| `registered` (macOS) | 1 | a main-queue block (`view_darwin.go:74`) | the view's goroutine (`:102`), with no way out | waits until the main thread runs its queue; Close does not cancel it |
| `surface.wake` | 1 | anyone, never blocks (`gio.go:510`) | waker | dropped |
| `mainQ` (Linux, slice + cond) | unbounded | anyone (`view_linux.go:710`) | `runMain` | grows if a host callback on it blocks |
| Fyne's `fyne.Do` queue **(Fyne, from memory)** | unbounded | pane ticker, view callbacks | Fyne's main loop | 20 entries a second pile up while the main thread is stopped |

## 5. Who calls whom

### The host calls the editor

Every `Editor` method may be called from any goroutine. What each does on the **calling** thread:

| Call | On the caller's thread |
|---|---|
| `New` | **disk and waits**: `comments.Canonical` (`embed.go:371`); HEAD from the refs with a 2 s budget (`:382`), or a remote RPC with a 2 s timeout (`:391-392`); StateDir made and checked (`session.go:89-119`); a wait of up to 1 s for an editor that is closing (`embed.go:448`); then `load`: session file, the whole comments journal, `marks.json` (`embed.go:474-528`) |
| `Open`, `Reveal` | `mu`, `order`, `Workspace.mu`; `rel`: an `Lstat` walk and symlink resolution when the path is not spelled under Root (`embed.go:696`, `:726`); with a workspace, `Opening.For` -> `fileid.Names.Name` (`ui/workspace.go:1526`, `fileid.go:53-83`: stats under a lock) |
| `Attach` | makes the view; on macOS registers with AppKit at once (`view_darwin.go:75`); then the queued view calls |
| `SetFrame`, `SetHidden`, `SetScale`, `Focus`, `Restore`, `Blur` | `mu`, then the view call. **On macOS on the main thread the native call is made at once** (`view.go:424-428`): AppKit, then Gio, then one or more events handled by the UI goroutine, jobs included, before the call returns |
| `Close`, `Sleep`, `RequestClose`, `RequestSleep` | `gateMu`, document and Book locks (`closing.go:72-121`, `embed.go:2104`); if it decides: remote unsubscribes, `holders`, the view's `Close` (on macOS main: detach, then Gio destroys the view, at once) (`embed.go:1880-1902`) |
| `CloseDiscard` | as Close, with no look at input |
| `State`, `Unsaved` | `client.mu`, `Workspace.mu`, each document's lock (`closing.go:26`, `ui/session.go:382`) |
| `Ready`, `Turn` | `hostPort.emit`, then `Outbox.mu` (`deliver.go:390-452`): waits out the outbox worker's current pass |
| `Send`, `Run`, `SetLook`, `SetCapture`, `FileChanged` | queue a job; `FileChanged` also runs `rel` |
| `SaveAll`, `DiscardAll` | **block until every file's outcome**, CloseWait each (`closing.go:156,167`, `ui/closemodal.go:269,377`): never on the main thread |
| `SetLookupMode`, `StopLookups`, `LookupStatus` | `lookup/front` locks; the gopls is reaped in the background (`front.go:570`) |
| `Done`, `Err`, `Focused`, `Capturing`, `Commands`, `Unbound`, `Lost` | short |

`Pane` methods (`embed/fyne/pane.go`) are for Fyne's main thread except `Editor`, `Close`,
`CloseDiscard` (`:81-83`). `Pane.sync` (`:444`) runs there every 50 ms and on every layout: window
handle, key state and content width through `RunNative`, then `Attach` / `SetScale` / `SetFrame` /
`SetHidden` as needed. On Linux that is two or three X round trips per tick on Fyne's thread
(`native_linux.go:60-93`, `view_linux.c:885`).

### The editor calls the host

| Callback | Thread | Called from | May it block or call back in? |
|---|---|---|---|
| `OnEvent`, `OpenElsewhere` | dispatcher goroutine | `events.go:176` | yes; a slow one only delays later events |
| `OnCloseOutcome` | a goroutine of its own | `closing.go:290` | yes |
| `Deliver` | an outbox goroutine | `deliver.go:324` | yes, until its ctx ends (30 s, or Close) |
| `Store` methods | Open goroutines, ui's workers, Close's work; **and the UI goroutine wherever ui reads or writes in a frame (R102's subject)** | | a slow Store on the UI goroutine stops the main thread on macOS |
| `HostKey`, `OnFocusOut` | macOS: main thread, inside the delivery of the key (`keyhook_darwin.m:113` -> `view.go:689`). Linux: the view's own goroutine (`view_linux.go:545`) | | must return at once; must not wait for the editor |
| `OnFocus`, `OnHostPress` | macOS: main thread, from a main-queue block, never inside a host call (`view.go:612,655`). Linux: the package main queue | | must return at once. The pane hops with `fyne.Do` (`pane.go:177-201`) |
| Fyne's `FocusGained`, `FocusLost`, `TypedKey`, `Layout` on the pane | Fyne's main thread | Fyne | they call `Focus` / `Blur` / `Restore`: see the macOS note above |

## 6. Cycles and unbounded waits, most likely first

**C1. A slow UI goroutine is a stopped host (macOS).** Not a cycle; the standing dependence from
section 1. What can make the UI goroutine slow besides its own work:
`Outbox.mu` and the Book's lock while the outbox worker fsyncs; `fileid.Names.mu` while another
goroutine stats under it; the `fallback` lock while fonts are indexed (first non-ASCII character
in the process: every system fallback font is opened in that frame); any Store call ui makes in a
frame; a run of jobs queued while nothing was drawing, all run in the next event.

**C2. `New` right after `Sleep` or `Close` on the same StateDir: 1 s, exactly, on macOS.** `New`
waits up to `handNow` = 1 s on the caller's thread for the closing editor to let go
(`embed.go:448`, `session.go:138`). The closing editor lets go at the end of `finish`
(`embed.go:1978`), which first waits for its view to end (`:1941`). If the view's `Close` was
asked off the main thread (the close modal's path always is: `closing.go:267`; so is a `Sleep`
called from `OnEvent`), it is a main-queue block (`view.go:429`). If the host's `New` gets the
main thread before that block, the view cannot end until `New` returns, and `New` cannot return
until the view ends or the second is up. It then carries on correctly, off the thread.

**C3. `<-ed.Done()` on the main thread.** `finish` needs the main thread for the view's end when
`Close` was called off it. Bounded by CloseWait (2 s): `Done` closes anyway. Documented
(`INTEGRATE.md:85`).

**C4. `SaveAll` / `DiscardAll` on the main thread.** Bounded by CloseWait per file; documented, and
contradicted by the `Editor` type's own comment ("none blocks", `embed.go:238-241`).

**C5. A host callback on the main thread that waits for another thread which waits for the main
thread.** `HostKey`, `OnFocus`, `OnFocusOut`, `OnHostPress`. The host's side; the pane's own are safe.

**C6. Unbounded waits that never touch the host thread but keep things held:**
- `finish` waits for the view's end with no bound (`embed.go:1941`); for every spawned goroutine
  (`:1969`: an Open whose Store ignores its context never ends); and `ws.Close` waits for the
  outbox (`outbox.go:598-626`). Until `finish` ends, the StateDir lock and the host's Book stay
  held: the next `New` waits 1 s on the host thread (C2), then 30 s off it, then keeps the session
  in memory only and says so (`session.go:199-203`, `bookhold.go:112-121`).
- `client.retire` spins until the view's calls under way return (`client.go:248`).
- the view's goroutine waits for the main thread to register it (`view_darwin.go:102`), not
  cancelled by Close.
- Linux: `runMain` and `hostLoop` never end; a host `OnFocus` that blocks stops every native call
  of every view in the process.

**C7. Lock order (no cycle found):** `create` -> `order` -> `Editor.mu` -> `Workspace.mu`;
`holders` -> `Editor.mu`; `bookHolders` -> `Editor.mu`; `hostPort.emit` -> `hostPort.mu`, and
`emit` -> `Outbox.mu`. The outbox worker never calls the port under `Outbox.mu` (`outbox.go:909`),
so `Outbox.mu` -> `emit` does not occur. The UI goroutine takes `Editor.mu` holding no ui lock that
was seen (`w.post` lets go before it wakes: `ui/workspace.go:1469-1478`).

**C8. Two editors in one process.** They share: `windowGate` (one Gio window is created at a time;
a second view's goroutine waits, cancelled by its Close), `fallback`, `holders`, `bookHolders`, the
macOS record table and key hook, and on Linux the one main queue, the one host connection and the
C locks. On macOS both UI goroutines are driven by the one main thread, one event at a time: a slow
frame in either stops both and the host. No cycle found between two editors.

## 7. Not read, or not checkable here

- Gio v0.10.3 and Fyne: not available when this was written. Everything about `deliverEvent`, `Window.Invalidate`
  and `fyne.Do` is from memory and from our own comments.
- `ui` beyond the calls embed makes into it; `Document.mu` and the buffer's locks were not followed
  through the save and disk-merge paths; `lookup/front` only as far as `SetMode` and `stopRepo`.
- `remote.Client`: its listeners are called and its locks taken in `Close` on the caller's thread
  (`embed.go:1880-1895`); not read.
- `view_linux.c` and `view_darwin.m`: read for threads and locks, not for X or AppKit correctness.
- Process-wide changes a host inherits by attaching one view: on macOS `-[NSWindow
  makeKeyAndOrderFront:]` is exchanged for all windows, `-[GioView window]` is added, a local
  monitor sees every mouse-down and every key-down (`view_darwin.m:613,630`, `keyhook_darwin.m:147`);
  on Linux the binary defines `XOpenDisplay`, `XCloseDisplay`, `XCreateWindow`, `XMapWindow` and
  `XFilterEvent` for every cgo caller in the process (`view_linux.c:276-383,654`).

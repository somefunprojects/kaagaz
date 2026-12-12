// Package embed is the editor as a pane inside a host application: show
// code, edit, comment on ranges, send the comments to the host's agent
// session in one action. It is toolkit-free: it imports no Fyne (a test
// says so), owns no connection and assumes no local disk.
//
//	ed, err := embed.New(embed.Options{
//		Root:    "/work/repo",                   // or Root + Store for files elsewhere
//		Deliver: func(ctx context.Context, b embed.Batch) (embed.Reach, error) {
//			return embed.HandedOver, term.Type(ctx, b.Text) // typed and entered: the next may follow
//		},
//		OnEvent: func(ev embed.Event) { fyne.Do(func() { badge.Set(ev.State.Drafts) }) },
//	})
//	ed.Attach(nsWindow)          // the native view joins the host window
//	ed.SetFrame(x, y, w, h)      // whenever the host's layout moves it
//	ed.Open("view/wrap.go", embed.Lines{From: 120, To: 180})
//	...
//	ed.RequestClose() // asks the person if a file is unsaved; Options.OnCloseOutcome says how it ended
//
// The content is package ui's Workspace (file pane, review pane, comments,
// composer, send); the view is backend/giosurface's View, behind a small
// seam (surface.go) so that everything here is tested without a display.
//
// # Delivery (R26)
//
// The send action seals the draft comments into one batch and hands it to
// the workspace's outbox, which calls Options.Deliver through an
// agentport.Port of this package. Deliver returns how far it got (Reach)
// and must not claim more than its route knows: text typed into a terminal
// is HandedOver, never delivered; HandedOverWait also holds the next batch
// until Ready (the text waits for the person). A host that holds batches
// for a session (Queued, Started) reports the agent's turn with Turn, or
// says the session is idle with Ready: a queued batch never claims
// "queued" for ever. The errors ErrNotSent and ErrBusy hold the batch (it
// goes again after Ready), ErrRefused is final, any other error makes it
// UNCERTAIN, and only the human sends it again. Every state shows in the
// editor and in State.Last, with why in State.Last.Detail; the error itself
// is Editor.BatchErr and Event.Err of EvDelivery.
//
// # Unsaved edits
//
// State.Dirty covers every open file, and Unsaved names them. The editor
// never saves on its own at close (R95): Close and Sleep refuse
// (ErrUnsaved; Sleep's ErrNotAsleep wraps it), changing nothing, while any
// file is not clean. RequestClose (RequestSleep) asks the person in the
// editor's own modal (Save all, Discard all, Cancel) and reports through
// Options.OnCloseOutcome. A host that asks in its own way calls SaveAll or
// DiscardAll (one FileResult per file, each save bounded by
// Options.CloseWait), then Close; CloseDiscard drops and closes. Never
// end the process while Close returns ErrUnsaved: that text is only in
// the editor.
//
// # Threading
//
//   - Every Editor method may be called from any goroutine, the host's UI
//     thread included, and from inside a host callback on that thread (a
//     Fyne widget's OnChanged). No entry point blocks the host's UI thread:
//     none blocks on I/O, on the view, on a callback or on the view's
//     wake (which may need that thread: Gio's Window.Invalidate on the
//     macOS main thread deadlocks, so the wake goes from a goroutine of the
//     Editor's). Work that reads files or waits for the view happens on
//     goroutines of the Editor, and its outcome comes back as an Event.
//     TestNoEntryPointBlocksHostThread holds every exported method to this
//     and fails when a new one is not in its list.
//   - The Editor holds none of its locks while it calls the view or the
//     host (R101): on macOS a view call on the main thread can run Gio,
//     which waits for the view's goroutine, and that goroutine takes the
//     Editor's lock. Calls to the view are made in the order they were
//     asked, possibly by another caller or a goroutine of the Editor's
//     after this one returns.
//   - OnEvent and OpenElsewhere run on one goroutine of the Editor's, one
//     call at a time, in order; never on the host's UI thread (a Fyne host
//     hops with fyne.Do). They may call any Editor method, Close included.
//     None starts once Close has decided. One that had already started
//     when it decided may still be running after Done: Close's work and
//     Done never wait for a host callback (it may be waiting for the
//     host's thread, which may be the one in Close or New).
//   - Turn, Ready and Deliver's return may come in any order: a batch's
//     state only moves forward (the table in deliver.go), so a turn the
//     host ended as failed or lost is never made done by a later Ready.
//   - Deliver runs on a goroutine of the editor's, one batch at a time; it
//     may block until ctx is done (30 s, or Close) and may call Editor
//     methods. The editor waits for it no longer than ctx (R105): one not
//     returned by then may have got the batch out, so the batch is recorded
//     uncertain and its later answer is dropped; Close's work, Done and the
//     release of StateDir and the Book never wait for it. The next Deliver
//     starts only once it has returned.
//   - HostKey, OnFocus and OnFocusOut run on the main thread on macOS; on Linux on the
//     view's own goroutines (giosurface.ViewOptions), from which a toolkit adapter
//     moves the work to its own thread. They must return quickly without waiting on the Editor.
//   - Inside, the workspace is touched only on the view's UI goroutine:
//     embed's calls become jobs that run at the start of its next event or
//     frame. So Open's range, Send and FileChanged take effect only once a
//     view is attached and drawing.
//   - After Close returns no queued callback runs; a callback already under
//     way finishes. Done is closed once files and the outbox are closed.
//
// # Panics (R100)
//
// A panic never ends the process. In the editor's own code (its
// goroutines, the view's calls into it, any exported method) the editor
// stops: it says so once, as EvStopped (Err: ErrStopped wrapping a
// *PanicError with the stack), and Err says the same from then on. The
// view shows one line; calls that would change the editor return
// ErrStopped; Unsaved, SaveAll and DiscardAll still reach the documents,
// and Close or CloseDiscard still end it (Done). In a host callback with
// no result (OnEvent, OpenElsewhere, OnCloseOutcome, HostKey, OnFocus,
// OnFocusOut, OnHostPress) it is reported once, as EvHostPanic
// (ErrHostPanic), Err untouched, and the editor goes on. In a host callback with an error
// result (Deliver, any Store method) it is that call's error.
//
// # Outside changes
//
// The store notices them: filestore.Local polls (300 ms), a host store
// reports through Watch. FileChanged is a hint that makes the editor look
// now; it is needed only for a store that cannot watch. A change meeting
// unsaved edits is brought into the buffer with a quiet note, the person's
// text winning where they meet (R40(a)); the person is asked only when
// nothing can be brought in (the file is gone, or is not text any more).
//
// # What embed uses of package ui
//
// Only the host hooks of ui.Workspace (ui/hooks.go), on the view's UI
// goroutine: Open (any file, through Config.Store), SetOnChange and Dirty
// (State and its events: no diffing per frame), Send (cmd-enter's action),
// CheckDisk (FileChanged, any open file) and Config.OpenElsewhere.
//
// Review and tour views: later (Open has room for a kind; not built).
package embed

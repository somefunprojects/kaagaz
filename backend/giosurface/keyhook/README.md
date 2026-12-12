# keyhook: a key hook that runs before the input method (experiment)

Status: built as an experiment 2026-11-19 for
`notes/design/08-keymaps-and-modal-editing.md` (finding 4). Since 2026-11-20 it is used by
`giosurface.NewView` for `ViewOptions.HostKey`: `Key.Responder` names the view a press is
aimed at, and the decision `ToHost` gives the press to the window's content view instead
(key equivalents, then `keyDown:`; the key-up follows). `ToHost` is covered by
giosurface's display self-test, not by the experiment below.
Since 2026-12-12 the monitor also hands a key-up that comes with Cmd held (AppKit sends none to
views then) to the Gio view that is first responder, after the ToHost and consumed decisions,
and returns it untouched; removing the hook keeps the monitor for that (giosurface
`DECISIONS.md`, "A key-up on macOS").

## The problem, from Gio v0.10.3 source

- `app/os_macos.m:138` `GioView keyDown:` calls `gio_onKeys` with only
  `charactersIgnoringModifiers` and the modifier flags. The key code is dropped.
- `app/os_macos.go:584-596` `gio_onKeys` calls `interpretKeyEvents:` first, so the
  input method gets every key-down before any Go code can refuse it. Only then
  is a `key.Event` made, named after the character (`convertKey`).
- A plain letter therefore arrives twice (an `EditEvent` and a `key.Event`) and
  nothing can stop the first.

## What this does

`keyhook.Install(fn)` adds an AppKit local event monitor
(`+[NSEvent addLocalMonitorForEventsMatchingMask:handler:]`) for key-down and
key-up. For each key-down aimed at a `GioView` it calls `fn` on the main thread
with key code, modifiers, repeat flag and `charactersIgnoringModifiers`.
`Consume` drops the event (and its key-up); `Pass` lets it continue untouched.
While the view has marked text (an open composition or dead key) the press
always passes: design rule 5.

Layout: the package is in the main module and does not import Gio. The
standalone experiment program (`experiment/`, which imported Gio) was
tag-archived at `archive/backend-giosurface-keyhook-experiment-2026-11-27`
and removed from the tree.

## Self-test (historical, archived at `archive/backend-giosurface-keyhook-experiment-2026-11-27`)

    # From the archive tag: cd backend/giosurface/keyhook/experiment && go run .

It builds `NSEvent` key events in-process and puts them on the application's
queue (`postEvent:atStart:`). It needs a display that is awake, because Gio
cannot open a window otherwise (`caffeinate -u -t 45 &` wakes it without
changing any setting). Result on 2026-11-19, macOS 27.2, window open but app
not active and not key: 18 checks pass.

Proven by that run:

1. The monitor sees queued key events before Gio, with the key code.
2. A consumed key-down produces no `EditEvent`, no `key.Event` press, and no
   release in Gio. The buffer does not change.
3. A passed key produces exactly the normal Gio events (text edit plus key
   press and release; arrows as key events).
4. The repeat flag and Shift are reported.
5. A consumed Cmd+Q does not quit; a passed Cmd+Q does (menu key equivalents
   are behind the hook).
6. With marked text set on Gio's view (through `setMarkedText`, as an input
   method does), the hook reports `Composing` and passes the key even when the
   callback says consume; it consumes again when the composition closes.
7. The monitor also fires for events given straight to `sendEvent:` on this
   macOS version.

Not proven by it: anything that needs a real input method. A synthesized key
event carries its own characters, so the text system does no dead-key or IME
work for it.

## Manual test (historical, archived at `archive/backend-giosurface-keyhook-experiment-2026-11-27`)

    # From the archive tag: cd backend/giosurface/keyhook/experiment && go run . -manual

The window is green in NORMAL mode and blue in INSERT mode. The title bar
shows the mode and the text. The terminal prints one `HOOK` line per key-down
the hook saw and one `GIO` line per event Gio delivered.

A. US layout (ABC or U.S.)

1. Start (NORMAL). Press `j`, `k`, `x`, `5`. Expect: four `HOOK ... CONSUME`
   lines, no `GIO` lines, text stays empty.
2. Hold `j` for two seconds. Expect: a stream of `HOOK code=38 ... repeat=true
   CONSUME` lines and **no** accent popup. (If no repeats arrive, press-and-hold
   is eating them: report it.)
3. Press `i`. Window turns blue. Type `hello`. Expect: `HOOK ... pass` then
   `GIO edit` for each letter; title shows `hello`.
4. In INSERT, hold `e` for one second. Expect: the accent popup appears; press
   `2`; the text gains `é`. The hook lines for the popup keys say
   `composing=true` or pass.
5. In INSERT, press Option+E then `e`. Expect `é`. The second key's HOOK line
   says `composing=true`. Press Option+E then Escape: the `´` goes or stays as
   the system decides, the mode must stay INSERT (blue), because the hook did
   not get to consume that Escape.
6. Press Escape. Window turns green; `HOOK code=53 ... CONSUME`; no `GIO` line.
7. In NORMAL press Option+E. Expect: consumed, no `´` composition starts. Then
   `i`, type `e`: plain `e`, not `é`.
8. In NORMAL press Cmd+H (the app hides; click its Dock icon to return), then
   Cmd+Q at the very end (the app quits). Both must still work: Cmd passes.
9. Caps Lock on, NORMAL, press `i`: still enters INSERT (matched by key code).

B. A dead-key layout (add "ABC – Extended" or "U.S. International – PC")

10. INSERT: press `'` then `e` (International) or Option+E then `e`
    (Extended). Expect `é`, second key `composing=true`.
11. Escape to NORMAL, press `'`. Expect: consumed, nothing pending; `i` then
    `e` gives `e`.

C. A non-Latin layout (for example Russian or Hindi)

12. NORMAL: press the key in the `I` position. Expect: `HOOK code=34` with a
    non-Latin `chars`, and the mode still changes to INSERT. This is the reason
    for the key code.

D. Japanese IME (Romaji), also worth repeating with Pinyin

13. Switch to Hiragana while in NORMAL. Press `k`, `a`. Expect: consumed, no
    candidate window, no text.
14. Press `i` (INSERT). Type `nihongo`. Expect: underlined marked text grows
    (title shows it), every key after the first says `composing=true`. Press
    Space (candidates), Return (commit). Text shows the committed word.
15. Type `ka`, then press Escape while still marked. Expect: the input method
    handles Escape (composition cancelled or reverted), mode stays INSERT.
    Press Escape again: now NORMAL.
16. Watch for: a candidate window that stays open after step 15, a first key
    of a composition that is lost, or doubled characters. Any of these is a
    failure of the composing rule.

## What wiring into giosurface would take (not applied)

- `gio.go`, in `Run`: `remove := keyhook.Install(s.preKey); defer remove()`.
- `preKey` runs on the main thread, not on the window-loop goroutine, and must
  not wait for that goroutine. So the layer's "do I take this key?" answer has
  to be computable under a mutex from a small shared state (mode, pending
  prefix, key table); the consumed stroke is queued and `w.Invalidate()` wakes
  the loop to run it.
- `port` needs a physical-key event (code, mods, repeat, chars).
- The hook is process-wide; with two windows it needs a window-to-surface map.

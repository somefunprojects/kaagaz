# lookup/goplsclient decisions

## Result columns (R64a, 2026-11-21; replaces R64's hash records; tightened after rev-gopls2)
- Every result (open buffer or disk) converts against the open buffer's text in the request's
  snapshot, else the file's bytes on disk now, and is trusted only if the converted range is
  on one line and is exactly the expected identifier, whole (no identifier rune, Go rules incl.
  unicode, touching either end). Expected: the identifier under (or just before) the query
  position for definition/references. (`Symbols`, workspace/symbol, was deleted with the
  front's warm-up, R49b.)
  Otherwise, or with no range, or with the caret not on an identifier: `ColumnsUnconverted`.
- Checking open-buffer results too is what rejects answers about another identifier when the
  query position was converted against text gopls did not hold.
- The query position converts at call time, before the snapshot is taken (the frame is encoded
  before it is queued); the name check on results covers the gap.
- No size, mtime, inode, hash or wall-clock check. The `fileSync` map was deleted (R49b); the
  reviewer test that read it takes the time the event was sent instead.
- Residual: text changed but the converted range is still the whole name (another occurrence
  of the same identifier now at that line and column) converts as trusted.

## Process group (simplified per manager, after rev-gopls2)
- gopls runs with Setpgid. Its death is noticed from its stdout closing, not from Wait. A
  leader nobody has waited for stays a zombie, so its pid and group id cannot be recycled:
  waitLoop then lists the group's members, SIGKILLs the group, and calls cmd.Wait (the only
  Wait). Nothing signals the group after that. A shutdown timeout SIGKILLs gopls's group (its
  leader still unreaped; since the watchdog, see Watchdog) and closes stdout, which leads to the same path.
- The group is killed, not waited for (R49b): `waitMembersGone` and the per-OS member lists
  (`pgroup_*.go`) were deleted. A killed child is reaped by launchd/init about 1 ms later, so
  for that moment after `Shutdown` returns it may still show to kill(pid, 0);
  TestZZRevGoplsGracefulShutdownLeavesGroupMember now polls up to 2 s for it to be gone.

## Doubts
- **Doubt (results that are not the name):** a result whose range is not exactly the
  identifier (a package clause for an import, a multi-line range) in a file not open is always
  unconverted, even when the file is unchanged.

## Watchdog (the front's ruling, 2026-12-15 late)
- Promise: a write to gopls's stdin that has not returned within `WriteStall` means gopls
  stopped reading. The client kills gopls as a crash ends it (`killProcess`: SIGKILL of the
  process group while its leader is unreaped, stdout closed; waitLoop then reaps), so every write and wait
  fails with ErrExited as after a crash, the front drops it as failed (its locks released), and
  the next gopls question starts a fresh gopls. Nothing new reaches a caller except one log
  line: the pid and the budget, never a path or file text.
- Budget: `WriteStall` = 30 s, wire.DefaultBudget's number (not a new one). goplsclient does
  not import wire (it would pull wire's dependencies into a leaf client), so
  TestZZWatchdogBudgetIsDefaultBudget holds them equal.
- Measured (real gopls v0.24.0 on the Mac, a copy of kubernetes, ~16 MB didOpen/didChange
  writes), write time p50/p90/p99/max: warm cache alone 8/14/19/27 ms; warm with `go build -a`
  alongside 8/17/58/185 ms; cold gopls cache with `go build -a` looped 4 min 11/86/169/226 ms.
  Watchdog's own run at the real 30 s (verify throwaway, wip/host/gopls-watchdog-verify): N=400
  definition lookups, each after a ~16 MB didOpen/didChange, `go build -a` looped beside (load
  average up to ~15): 0 kills; 805 writes, p50/p90/p99/max 0.01/31/183/282 ms. 30 s is about
  100x the worst. **Doubt:** memory pressure and swap were not measured; a gopls
  paged out under heavy swap is the likeliest false alarm.
- A write that returned is never a stall: each write has its own timer and an atomic state,
  and the timer kills only if it wins the state before the write's return marks it (a write
  finishing at 29.9 s, or the timer firing just after the write returned, kills nothing).
- The kill is of the process group (killProcess: SIGKILL to -c.pid; Neon round 1): a member
  of gopls's group holding stdin (a wrapper that does not exec, a child) would otherwise keep
  the write blocked, and with writeCh full readLoop blocks in enqueueFire, so waitLoop's own
  group kill never comes. Chosen over closing stdin because it ends the members too, as
  waitLoop would; the Shutdown timeout and a failed start kill the group the same way.
- Kill by number is safe: killProcess signals -c.pid only under c.mu while !c.waited, and
  waitLoop sets waited under c.mu before cmd.Wait, the only reaper; until then gopls is at
  worst an unreaped zombie, so its pid, which is the group's id (Setpgid), cannot be reused.
  The watchdog racing Close's own timeout kill, or a crash, signals the same group at most
  twice (harmless) and never after.
- stalled kills first and logs after: a log writer that blocks never keeps gopls alive.
- The timer's callback starts with safego.Catch (the owner's OnPanic; the R100 guard sees it
  there). writeLoop waits out a callback that ran (Stop returned false) before it goes on, so
  writeLoop, which is in c.wg, outlives it and Close/Shutdown's wait covers it. Chosen over
  c.wg.Add in the callback: a timer may fire after writeLoop and Close's Wait have begun at
  zero, and an Add then races Wait. **Doubt:** a log writer blocked for good holds the
  callback, so writeLoop and Close wait for it (gopls is already dead by then). Cost: one
  time.AfterFunc, one closure and one channel per frame written, small beside encoding and writing the
  frame itself (whole-buffer didChange frames); not measured separately.
- Not covered: a gopls that never answers initialize (a start has no deadline; a stalled
  initialize *write* is killed like any other); a gopls that reads but never answers (each
  question's own budget covers it, as before); restarts are not bounded (a later piece, the
  restart guard).

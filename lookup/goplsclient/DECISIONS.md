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
  Wait). Nothing signals the group after that. A shutdown timeout SIGKILLs gopls itself (pid,
  still unreaped) and closes stdout, which leads to the same path.
- The group is killed, not waited for (R49b): `waitMembersGone` and the per-OS member lists
  (`pgroup_*.go`) were deleted. A killed child is reaped by launchd/init about 1 ms later, so
  for that moment after `Shutdown` returns it may still show to kill(pid, 0);
  TestZZRevGoplsGracefulShutdownLeavesGroupMember now polls up to 2 s for it to be gone.

## Doubts
- **Doubt (results that are not the name):** a result whose range is not exactly the
  identifier (a package clause for an import, a multi-line range) in a file not open is always
  unconverted, even when the file is unchanged.

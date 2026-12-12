# Loop gate

One real task, end to end, with a real agent over ACP and no display:

```
scripts/loopgate/run                 # opencode acp (needs its login: `opencode auth login`)
scripts/loopgate/run claude-code-acp # any agent that speaks ACP v1 on stdin/stdout
```

It is `TestLoopGate` in `testrig` (skipped unless `KAAGAZ_LOOPGATE_AGENT` names the agent's
command; `KAAGAZ_LOOPGATE_WAIT` bounds each wait, default 5m), playing
`scripts/loopgate/loopgate.txt` with the scenario runner (layer B, R30) on a scratch copy of
this repository (`git archive HEAD` into a temp dir, committed as its own repository). The
agent is started per open of the loop in that copy, through `agentport/acp`, and its process
group is ended when the loop closes.

Steps: open `text/rope/chunk.go` through the control socket (`kgz open`), select the lines of
`newChunk` that use `w`, cmd-K "rename variable w to width ...", cmd-enter; type an unsaved
line in the same file while the agent works; wait for the change on disk and in the buffer
(merged under the typing); turn end with outcome `edited`; the review pane through the control
socket (`kgz review`) shows it; save; mark the first item; restart (a new agent process) and
check marks, the comment and the batch are still there. The log ends with one line:
`LOOPGATE TIMINGS send->first event | ->file on disk | ->in buffer | ->turn end | ->review shown`.

The agent runs as `kgz -acp` runs it (`ui/agentproc`: a child in a process group of its own,
ended with the loop). Not driven: the window itself (layer D) and agent questions: the
workspace shows them (strip, tray, cmd-alt-Y / cmd-alt-N; the scenarios `acp-question-*` with a
fake agent cover that), but whether a real agent asks is its choice, so the gate answers
"allow once" through the Port and counts them.

Known defects it found (see the commit message):
- A detached `git gc --auto` after a commit (which git starts by itself in a repository of
  this size) makes `ui.OpenLoop` fail ("the session snapshot ... could not be taken: the tree
  kept changing while it was read (.git)") and, a little later, the review shows `.git
  unreadable` and the review's check failed. The copy turns gc off to keep the gate about the loop.

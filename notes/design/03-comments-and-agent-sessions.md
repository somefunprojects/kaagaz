# 03 — Comments, hand-back, and agent sessions

Status: design study, 2026-11-18. Facts from the web are dated to this week; "UNVERIFIED" marks anything I could not confirm.
Owner phrase: "actually editing code and adding comments one can send to active session with a click".

## 0. Summary (10 lines)

1. ACP is stable at **schema v1.32.0 (14 Nov 2026)**; **v2 is at 2.0.0-alpha.16** and is the one that matters for us (real queueing, `state_update`, structured diffs). Build the editor's agent seam on a *neutral* model, with ACP v1 and v2 as adapters behind it.
2. **v1 has no mid-turn input.** `session/prompt` stays pending for the whole turn; only `session/cancel` exists. v2 says an agent inserts or holds a prompt in order (queue). Steering (`session/inject`, RFD #1220/PR #1261) is a proposal; Claude and Codex ship vendor `_meta` steering. So: **default to queue, never interrupt unless the human chose it.**
3. ACP gives the editor everything to "follow along": `tool_call` with `kind`, `locations{path,line}`, `diff{path,oldText,newText}`, `fs/read_text_file` that sees unsaved buffers, `fs/write_text_file`. v2 **removes fs/* and terminal/*** (clients expose tools via MCP instead), so do not make the editor depend on agent-driven fs.
4. Every shipped editor does comments the same way: anchor on a line range, store locally, **batch**, one "Send review" button (Zed `SendReviewToAgent`, Orca, Vibe Kanban, GitHub pending review). An earlier prototype's design already matches the best of these. Common failure: orphaned comments silently deleted (Zed) or all-or-nothing review (Cursor).
5. **Comments belong to the editor, not the agent and not the source file.** Store them in a sidecar keyed by workspace+file; anchor with `{rope anchor pair, quote, prefix, suffix, content hash, base revision}`; never guess a reattach.
6. States: `open → sent → resolved`, plus orphaned (a flag, not a state) and an **outcome** on `sent` (`edited | replied | declined | none`). Reject the agent's edit → comment returns to `open`.
7. Payload: one `text` block, a stable tagged format (section 3.4), each comment carrying file, line range, **the code as commented**, the comment, and the **human's own edits since last turn as a unified diff**. Add `resource_link` blocks for the files (mandatory-support type); avoid depending on `embeddedContext`.
8. Agent response maps back through **diff-touches-anchor** (edited) and a tiny structured reply convention, not a transcript. Replies/declines render as a one-line gutter note on that comment; the transcript lives in the harness, one keypress away.
9. Editor-to-harness seam is ~6 small Go interfaces (section 5). Standalone mode = `NoopSession` (comments still work; "Send" copies a prompt to the clipboard). Harness mode = `SessionPort`. Direct ACP mode = an `acp.Client` adapter implementing the same port.
10. Biggest unknowns are about the harness: does it own the ACP connection and can it expose per-session `queue`, current-turn state, and edit streams to a second client (section 7).

## 1. ACP today

Sources: https://agentclientprotocol.com/protocol/overview , /protocol/prompt-turn , /protocol/content , /protocol/tool-calls , /protocol/file-system , /protocol/session-setup , /protocol/v2/migration , https://github.com/agentclientprotocol/agent-client-protocol/releases , RFD index https://agentclientprotocol.com/rfds/v2/prompt . Local reference implementation of the client side (Rust, GPL, ideas only): `refs/zed-industries_zed/crates/acp_thread/src/` (`acp_thread.rs`, `submission.rs`, `elicitation.rs`, `mention.rs`, `diff.rs`).

### 1.1 Versions and release cadence

| Item | Value (as of 14 Nov 2026) | Source |
|---|---|---|
| Stable schema | v1.32.0 (14 Nov): prompt suggestions, markdown plan path, speed config category, initial config options on `session/fork` | GitHub releases |
| v2 line | 2.0.0-alpha.16 (superset of 1.32 plus skill commands, subagents, `replay_complete`) | releases |
| Recent stabilizations | client system prompt (v1.30, 9 Nov); `session/options` + tool-call content for one-shot subagents (v1.31) | releases |
| Cadence | multiple schema releases per week; expect churn | releases |
| Go SDK | UNVERIFIED which version; check https://github.com/coder/acp-go-sdk (community) before choosing. Zed's ref uses Rust crate `agent-client-protocol` with both `v1::schema` and `v2::schema` modules (see `submission.rs` imports) | ref |

Implication: Zed itself ships a **dual v1/v2 client** with a normalizing layer (`SubmissionResponse::{LegacyCompleted, Accepted}`). We should do the same: our editor-side model is the superset, adapters do the mapping.

### 1.2 Session lifecycle

| Step | v1 (stable) | v2 (alpha) |
|---|---|---|
| Handshake | `initialize` (capabilities both ways), `authenticate` if needed | same, client requests v2 |
| Create | `session/new {cwd, mcpServers}` returns `sessionId` | same |
| Reattach with history | `session/load` (cap `loadSession`): agent **replays whole conversation** as `session/update` | removed; `session/resume` with `replayFrom`, ends with `replay_complete` |
| Reattach without history | `session/resume` (cap `sessionCapabilities.resume`): no replay | `session/resume` |
| Close | `session/close` (cap `close`), idempotent, treat `-32002` as success; implies cancel | same, plus drops held prompts with `-32800` |
| List / fork | `session/list` (archived filter unstable); `session/fork` unstable | claude-agent-acp v2 serves list/resume/fork/delete |
| Extra roots | cap `additionalDirectories` | |
| Per-session MCP | `mcpServers[]` stdio mandatory; http/sse by cap | client tools = MCP servers |

Editor relevance: **the editor does not create sessions** (harness owns them). It only needs a session *id* to address, plus whatever the harness relays.

### 1.3 Prompt turn (v1) and what changes in v2

v1 flow (https://agentclientprotocol.com/protocol/prompt-turn):
1. Client `session/prompt {sessionId, prompt: ContentBlock[]}`. Request stays **pending for the whole turn**.
2. Agent streams `session/update`; may call `fs/*`, `terminal/*`, `session/request_permission`.
3. Response `{stopReason}`: `end_turn | max_tokens | max_turn_requests | refusal | cancelled`.
4. Cancel: notification `session/cancel {sessionId}`. Client must mark unfinished tool calls `cancelled` and answer pending permission requests with outcome `cancelled`. Agent may still send updates until it responds `cancelled`.

**Mid-turn input, v1: not defined.** Spec text only says a new prompt may be sent *after* completion. In practice agents differ (below). v2 (https://agentclientprotocol.com/protocol/v2/migration):

| v2 behavior | Consequence for editor |
|---|---|
| `session/prompt` response means *inserted*, returns `messageId`; turn end arrives as `state_update` idle + stop reason | Do not treat the response as "done"; drive UI from `state_update` |
| Agent "should not reject a prompt because work is active": inserts or **holds** in order; response pending until insertion | **Queueing is spec-level in v2.** Our "send while busy" becomes safe |
| `session/cancel` and `close` drop held prompts (`-32800`) | Show "queued" state, handle drop |
| `state_update`: `running | idle | requires_action | unknown`, plus `background` list | Exactly the status stream the editor wants |
| Errors after insertion arrive as idle `stopReason:"error"` | |
| `session/cancel` affects foreground work only (alpha.15) | |

Mid-turn **steering** (take new input at the next safe point rather than after the turn):
- Proposal `session/inject {sessionId, mode: "queue"|"steer", content}` — https://github.com/agentclientprotocol/agent-client-protocol/discussions/1220 , draft PR #1261 (`docs/rfds/v2/session-inject.mdx`); maintainer interested; capability `agentCapabilities.session.inject.modes`. Not adopted.
- Ships today as vendor extensions: Codex "Enter-steer" (opt-in), claude-agent-acp v1 `_session/steering` advertised via `_meta.steering.supported`, Goose `_goose/unstable/session/steer`, Reasonix `session/steer` (search result, UNVERIFIED in primary docs).
- Zed: steering only for its own agent "since Zed can't detect turn boundaries for external agents" (https://zed.dev/docs/ai/agent-panel); queue UI exists in `refs/zed-industries_zed/crates/agent_ui/src/conversation_view/message_queue.rs` (`front_wants_steer`, `toggle_steer`, `SendImmediately`, `EditFirstQueuedMessage`, `ClearMessageQueue`).
- Claude Code (CLI) flushes queued input at LLM pauses, not true turn end (per #1220 reply).

### 1.4 Content blocks (prompt side)

https://agentclientprotocol.com/protocol/content

| Block | Fields | Gate |
|---|---|---|
| `text` | `text`, `annotations?` | mandatory |
| `resource_link` | `uri`, `name`, `mimeType?`, `title?`, `description?`, `size?` | mandatory |
| `resource` (embedded) | `resource: {uri, text, mimeType?}` or `{uri, blob}` | `promptCapabilities.embeddedContext` |
| `image` | `data` b64, `mimeType`, `uri?` | `image` |
| `audio` | same | `audio` |

**No native range in any block.** Conventions: URI fragment. Zed encodes a selection as `zed:///agent/selection?path=<abs>#L10:20` (see `refs/zed-industries_zed/crates/acp_thread/src/mention.rs` ~l.219-230, 492-517) and, for file mentions, sends `resource_link` or embeds a `resource` and in the text body inlines `<file ...>` context. Agents that do not know Zed's scheme see only text. **Therefore: put the authoritative range and code inside the `text` block; use `resource_link` (`file:///abs/path#L12-18`) as an additional, non-load-bearing pointer.** (Fragment `#L12-18` follows RFC 5147-ish/GitHub convention; ACP does not define it. UNVERIFIED that Claude/Codex adapters resolve it.)

### 1.5 session/update, tool calls, diffs (follow-along)

https://agentclientprotocol.com/protocol/tool-calls

| Update (v1) | Use for editor |
|---|---|
| `user_message_chunk`, `agent_message_chunk`, `agent_thought_chunk` | transcript (hidden by default) |
| `tool_call {toolCallId, title, kind, status, content[], locations[], rawInput?, rawOutput?}` | in-flight activity |
| `tool_call_update` (only changed fields) | status transitions `pending → in_progress → completed|failed` |
| `plan` | optional |
| `available_commands_update`, `current_mode_update`, `config_option_update`, `session_info_update`, `usage_update` | chrome |
| `notice`, `compaction_update` (capability-gated) | |

- `kind`: `read | edit | delete | move | search | execute | think | fetch | switch_mode | other`.
- `content[]` items: `content` (block), **`diff {path (absolute), oldText?, newText}`** (oldText null = new file), `terminal {terminalId}`.
- `locations[] {path (abs), line? (1-based)}` is **the follow-along signal**: "agent is reading/editing here". Zed's Follow uses this (crosshair button; cmd/ctrl-submit turns it on; docs above).
- Diff granularity caveat: v1 `diff` is whole-file old/new text per call. v2 replaces with a `changes` list (add/delete/modify/move/copy) and an optional `git_patch`; "some agents only know an edit as a snippet", so diff may arrive only at completion and `locations` still points at the file. claude-agent-acp ships a negotiated compact "AIR diff patch" extension (UNVERIFIED shape).
- Permission: `session/request_permission {sessionId, toolCall, options[{optionId,name,kind: allow_once|allow_always|reject_once|reject_always}]}` returns `selected{optionId}` or `cancelled`. v2 adds required `title`; `cancelled` means "don't proceed", not "turn ended".

### 1.6 Client methods: fs and terminals

| Method | Notes |
|---|---|
| `fs/read_text_file {sessionId, path(abs), line?, limit?}` | Spec: "including unsaved changes in the editor". **This is how an agent sees our dirty buffers.** |
| `fs/write_text_file {sessionId, path, content}` | Spec silent on unsaved buffers; write is whole-file, client must create the file |
| `terminal/create, output, wait_for_exit, kill, release` | cap `terminal`; agent-run commands shown by editor |
| `elicitation/create` (form / url modes), `elicitation/complete` | **Completed RFD** (rev 2026-07-22). Flat JSON Schema: string/number/integer/boolean, enums via `oneOf`/`anyOf`; no secrets in form mode; URL mode for OAuth. Zed client: `crates/acp_thread/src/elicitation.rs`, `crates/agent_ui/src/conversation_view/elicitation.rs` |

**v2 removes `fs/*` and `terminal/*`**; client capabilities become MCP servers, and agent terminals are display-only (`terminal_update`, `terminal_output_chunk`). Plan: implement fs/* in v1 adapter for correctness with unsaved buffers, but treat it as legacy. When the agent runs on another machine, fs/* is usually moot anyway: the agent reads its own disk.

### 1.7 Who speaks ACP (https://agentclientprotocol.com/overview/agents)

| Agent | How | Notes |
|---|---|---|
| Claude Code / Claude Agent | `claude-agent-acp` adapter (https://github.com/agentclientprotocol/claude-agent-acp), wraps Claude Agent SDK; **v1 default, v2 experimental running directly on Claude Code** | terminals, permissions, diffs, resume/fork (v2), steering (v1 only), @-mentions, images, MCP-over-ACP |
| Codex CLI | `codex-acp` adapter (now agentclientprotocol/codex-acp, on Codex App Server); old zed-industries repo archived | following, edit review, `/review`; ChatGPT-sub auth "doesn't work in remote projects" |
| Gemini CLI | listed directly (reference ACP implementer) | UNVERIFIED depth |
| Others listed | Cursor, GitHub Copilot (preview), Qwen Code, Kimi CLI, Goose, OpenCode, Cline, OpenHands, Pi (via adapter) | breadth is wide; capability sets vary, so negotiate |

Takeaway: for an editor targeting "any ACP agent" the lowest common denominator is: `text` + `resource_link`, v1 turn semantics (pending request, cancel), `tool_call` with `locations` + `diff`, `request_permission`. Everything else is capability-gated.

## 2. How existing editors do it

### 2.1 Comparison

| Tool | Comment-to-agent model | What works | Noise / failure |
|---|---|---|---|
| **Zed** | In the project/branch diff, "Add Review" on hunk: comment stored locally as `StoredReviewComment{id, comment, range: Range<Anchor>}` keyed by hunk (`refs/zed-industries_zed/crates/editor/src/git.rs` ~l.169); toolbar **"Send Review to Agent (N)"** (`crates/git_ui/src/project_diff.rs` ~l.967-990, action `SendReviewToAgent`). Separately "Add selection to thread" and inline assistant (`crates/agent_ui/src/inline_assistant.rs`, `mention_set.rs`) | Batch + count on button; anchors are native text anchors that track edits; comments live in the diff view, not source | `cleanup_orphaned_review_comments` (editor.rs l.10125) **silently drops** comments whose range vanished; only works on diffs not on arbitrary code; no state after send |
| Zed agent edits | `crates/action_log/src/action_log.rs`: tracks agent edits per buffer, `keep_edits_in_range`, `reject_edits_in_ranges`, `keep_all`, `reject_all` (l.641-924); `agent_diff.rs` multibuffer "Review Changes"; setting `agent.single_file_review` for inline keep/reject; **Follow** crosshair | Hunk-level keep/reject is the gold standard; follow is opt-in | Review pane overrides git diff temporarily (confusing); steering unavailable for external agents |
| Zed message queue | `message_queue.rs`: queued messages, edit/remove first, "send immediately", toggle steer | Explicit, visible queue | Lives in the chat panel |
| **VS Code** | Comments API `vscode.CommentThread` with `CommentThreadState {Unresolved, Resolved}`, `CommentingRanges`, `CommentController` (`refs/microsoft_vscode/src/vscode-dts/vscode.d.ts` l.17785-18001; UI in `src/vs/workbench/contrib/comments/browser/` e.g. `commentThreadWidget.ts`, `commentsModel.ts`) | Mature thread model, gutter "+" on `commentingRanges`, resolve/unresolve | Designed for human PR review; zone widget pushes code down; no agent hook |
| VS Code chat context | `IChatRequestVariableEntry` union: `file, directory, symbol, string, paste, image, diagnostic, implicit, tool, workspace...` (`src/vs/workbench/contrib/chat/common/attachments/chatVariableEntries.ts`); inline chat (`contrib/inlineChat/browser/`, `inlineChatEditReviewSession.ts`) | Typed attachments with ranges; diagnostics as context is great | Chat is the unit; attaching is manual, many entries means clutter |
| **Cursor** | Review panel: select lines in diff then floating **Add to Chat**; forum requests for per-diff comments and notes review got all-or-nothing after redesign (https://forum.cursor.com/t/allow-commenting-diffs-when-reviewing-changes/163482 , /bring-back-the-review-tool-from-earlier-cursor-ide-versions/174469) | Per-change Apply was loved | Users are asking for exactly this feature; incumbent has gap |
| **Orca** | Annotate AI diff, "Send to agent" composes **one prompt** from all line-anchored comments; unresolved comments included in next send; resolved collapse (https://orca.dev/docs/review/annotate-ai-diff) | Batch + resolve semantics | Anchor-tracking details undocumented |
| **Vibe Kanban** | Hover line, comment icon, send comments to agent with optional message (https://www.vibekanban.com/docs/reviewing-code) | Simple | |
| **GitHub PR** | "Start a review" -> pending comments -> **Submit review** (comment/approve/request changes); outdated comments shown collapsed with original diff hunk | The mental model users already hold; "outdated" is a good orphan treatment | Resolving is manual |
| **Cursor Autofix PR comments** | Agent reads PR review threads, fixes, replies on thread (https://cursor.com/workflows/autonomous-agents/autofix-pr-review-comments) | Reply-on-thread response model is the right mapping | PR-only |
| **Conductor** | UNVERIFIED (search returned nothing); I believe it has diff comments sent to the agent. Check before citing | | |

### 2.2 Lessons

1. **Batch + explicit send is consensus.** Zed, Orca, GitHub, Vibe Kanban converge. The earlier prototype's "hand back" is the same idea with more discipline.
2. **Never silently delete** (Zed). Use GitHub's "outdated" idea: keep the comment with its original snippet.
3. **Comments on code, not on diffs.** Zed/Orca/Cursor only comment inside a diff view. The owner's phrase says "actually editing code", so comments must work in the normal editor on any line.
4. **After send, comments have no life** in Zed/Orca. Give them states, and tie outcome to the agent's edit (feature gap = differentiator).
5. **Keep/reject at hunk level for agent edits** (Zed action_log) is table stakes, and reject should return the comment to `open`.
6. Zed's own docs admit a ceiling: external agents expose no turn boundary on v1. v2 `state_update` fixes that; design for it now.
7. Zone widgets (VS Code) that push text down are the opposite of zen; use margin marks plus a popover.

## 3. Recommended design

### 3.1 Principles ("zen")

- The default screen has **no agent chrome**: code, gutter marks, and one quiet pill when something is pending.
- Nothing fires without a click. Nothing posts onto the code surface unless it is an edit you can reject or a mark you can ignore.
- No new context-less job, ever: **Send always targets the session the user has attached** (one active session per workspace window, visible in the pill). If none is attached, Send is disabled and says why ("no session" / "Copy prompt").
- Transcript is not part of the editor. One shortcut opens it in the harness.

### 3.2 Comment model and anchoring

```
Comment {
  ID            string      // uuid
  File          WorkspacePath
  Anchor        Anchor
  Body          string      // markdown, short
  Author        human|agent // agent replies are Notes on the comment, not new comments
  State         open|sent|resolved
  Outcome       none|edited|replied|declined   // meaningful when State==sent|resolved
  SentInBatch   BatchID?
  CreatedRev    BufferRev
  Notes         []Note      // agent replies / human follow-ups, one line each
}
Anchor {
  Start, End    Pos         // live positions: rope anchors, start sticks right, end sticks left
                            // (insertions at edges stay OUTSIDE the range; pure-point comments allowed)
  Quote         string      // exact text at creation (cap ~2 KB, head+tail if bigger)
  Prefix, Suffix string     // ~3 lines each side (or 200 chars)
  ContentHash   uint64      // hash of normalized quote, for cheap equality
  LineHint      int         // line at creation, tiebreak only
  BaseRev       BufferRev   // editor rev when created
  Status        attached|moved|orphaned
}
```

Anchoring layers (strongest to weakest), borrowed from the earlier prototype's design ("Durable anchors") and adapted for a text buffer:
1. **Live anchors in the buffer** (like Zed's `Range<Anchor>`; Go: implement as marks in the rope/piece-tree that adjust on every edit transaction). Cost: O(log n) per edit.
2. **Quote+context re-anchor** after external change (git checkout, agent edit through disk, file reload): exact quote search, prefix/suffix to disambiguate; accept only if exactly one candidate scores above threshold; else candidate list.
3. **Fuzzy** (diff-match-patch style bitap) allowed *only* to propose, never to commit: the comment goes `orphaned` with "Reattach?" pointing at best candidate.
4. **Orphaned** keeps the original quote and shows it in the comment popover ("was here: ..."). Never deleted, never guessed (the earlier prototype's invariant 5).

Mutation rules:
- User edits **inside** the anchored range: range grows/shrinks with it; `Status=moved` not changed; quote is *not* rewritten (kept as "as commented").
- Edits that delete the whole range: `orphaned` immediately, with the quote retained.
- Agent edits arrive as ordinary buffer transactions (via our diff-apply), so anchors follow them; additionally mark the comment `touched_by_agent` (feeds the outcome logic, 3.6).
- File renamed/moved: anchors keyed by file identity (workspace path with rename tracking via fsnotify + git rename detection); fallback re-anchor by quote across the new path.

Storage: **sidecar, not in source.** `<workspace>/.doctalk/comments.jsonl` or the user's app-data keyed by workspace id (owner chooses; see open Q). Append-only event log (`created, edited, sent, outcome, resolved, reanchored`), compacted on idle. Survives restart; shareable later. Rationale: in-source markers (`// TODO(agent)`) pollute diffs and violate the zen bar; Zed keeps review comments in memory only and loses them on restart (they are `Vec` in the `Editor` struct), which is the wrong lifetime.

### 3.3 Lifecycle

```
            click send                 agent turn consumes
 [open] ───────────────► [sent] ───────────────────────────► outcome set
   ▲  ▲                    │  │                                  │
   │  └── reject agent ────┘  └─ agent edit touches anchor ──────┤
   │      edit / user reopen                                     ▼
   └─────────────────────────── user accepts / ✓ ─────────► [resolved]
```

| State | Meaning | Visual (gutter) | Included in next batch |
|---|---|---|---|
| `open` | drafted, in the pending review | filled dot | yes (unless user excludes) |
| `sent` | sealed into a delivered batch; agent turn in flight or done | hollow dot, dimmed | no |
| `resolved` | user accepted outcome or manually ✓ | hidden (collapsed to a hairline); shown in comments list | no |
| flag `orphaned` | anchor lost | dotted outline + "was here" popover | user must reattach or discard first |
| outcome `edited` | agent diff touched anchor | dot + ± | |
| outcome `replied` / `declined` | agent returned a note | dot + one-line note | |

Transitions worth stating:
- `sent -> open`: the user rejects the agent's hunk(s) that touched this comment (the earlier prototype's rule: "pops back to open if you reject that turn's edits"), or presses Reopen on a reply they disagree with.
- `sent` with no outcome after the turn goes idle: show "no change" nudge, one tap resolves or re-sends. (Agent did nothing is a signal, not an error.)
- `resolved` is **always a human act or an implicit accept** (all hunks that touched it were kept). Never agent-set; the agent proposes via outcome.
- Edits to the body while `open` are free; while `sent`, editing creates a follow-up Note and reopens.

### 3.4 The batch ("pending review") and one-click send

**Batch model** (same shape as the earlier prototype's, tuned for a code editor):
- The "pending review" is implicit: all `open` comments + a *snapshot base* of each dirty buffer, from the moment of the last send (or session attach). Nothing else to create or name.
- A single **pill**, bottom-right, appears only when the batch is non-empty: `3 comments · 2 files edited   Send ▸` (hidden when empty; no empty-state chrome).
- **Click pill = send** (the owner's "with a click"). Not a modal. Hover/`Tab` on the pill expands a one-screen peek (list grouped by file, each row removable, optional note field). The first click on the arrow never needs the peek; power users never open it. This keeps the earlier prototype's rule "read your prompt before sending" available but not mandatory. (Decision D2, section 6.)
- Keyboard: `Cmd-Enter` while the comment composer is focused = add comment; `Cmd-Shift-Enter` = add and send batch.
- **Human edits count as batch content** (as in the earlier prototype): the unified diff of the user's edits since the batch base is attached. Auto-generated edit hunks that are pure whitespace/format changes get dropped.
- No idle-timeout auto send (the earlier prototype rejects it; I concur). The pill may *pulse once* when idle and the batch is old.
- **Sealed on send:** immutable `Batch{ID, Comments snapshot, EditDiff, Note, BaseRev, Session, SentAt}`; later edits cannot leak into it. Enables retry and audit.
- Empty batch + attached session: pill reads `Continue`? Not needed in an editor. Omit; sending an empty batch is not a case here.

**Mid-turn behavior (the owner hates context-less jobs, so never start a new job; and hates surprise, so never interrupt):**

| Session state (from `state_update` / harness) | Click Send does | UI |
|---|---|---|
| idle | deliver now | pill -> "sent" tick, comments dim |
| running, agent supports queue (v2 default; v1 via harness) | enqueue as the next turn | pill says `Queued — sends when agent finishes`; comments show hollow-clock; one click cancels the queue entry |
| running, agent supports steer | **still queue** by default; offer `Send now (steer)` in the peek only | steering changes the agent's course mid-task; opt-in |
| running, no queue support (raw v1 ACP) | the editor itself holds the batch locally and delivers on idle | identical UI. We implement the queue, not the agent |
| `requires_action` (permission or question open) | hold; do not answer on user's behalf | pill shows `Waiting on a question`; question card surfaces |
| disconnected | hold; keep batch | pill dims with reason |
| `cancel` | never from the pill. Separate, deliberate `Stop` in the session indicator | |

Rationale: queue is spec-level in v2 and universally supported behavior-wise (Cursor, VS Code Claude, Claude Code all queue); steer is vendor-specific and risky. Where the agent has no real queue we hold the batch in the editor; stale-risk is handled by the payload including the code *as commented* plus a staleness note if the buffer changed since (3.5).

### 3.5 Exact payload to the agent

Design goals: the model must be able to act with zero tool calls to locate things; it must see **what the human saw** and **what has changed since**; it must be told how to answer in a way the editor can parse; it must not be told to do more than asked.

One ACP `prompt` array:
1. `text` block: the review message (below).
2. One `resource_link` per file touched: `{uri:"file:///abs/path/foo.go", name:"foo.go", mimeType:"text/x-go"}` (optionally with `#L12-18` of the first comment). Mandatory-support type, harmless where ignored.
3. No `embeddedContext`, no images unless the user attached a screenshot.

Text block format (stable, tagged, plain; models handle XML-ish tags reliably; keep exact whitespace of code; fenced with enough backticks):

````
Review from the human, sent from the editor. Act on each comment; do not do unrelated work.
Paths are relative to {cwd}. Line numbers are as of "current" unless marked.

<review id="b_8f3a" base="rev 41" note="mostly the error handling, keep my naming">

<comment id="c_01" file="internal/store/db.go" lines="88-97" status="current">
<code_as_commented>
```go
func (s *Store) Get(ctx context.Context, id string) (*Item, error) {
	row := s.db.QueryRow(...)
	...
```
</code_as_commented>
<ask>Wrap this error with the id, and don't return a nil *Item with a nil error.</ask>
</comment>

<comment id="c_02" file="cmd/app/main.go" lines="31" status="moved">
<code_as_commented>
```go
srv.Run()
```
</code_as_commented>
<now lines="34-34">
```go
srv.Run(ctx)
```
</now>
<ask>Should this block on shutdown?</ask>
</comment>

<comment id="c_03" file="internal/util/x.go" status="orphaned">
<code_as_commented>...</code_as_commented>
<ask>...</ask>
<!-- anchor lost; locate by quote if still relevant -->
</comment>

<my_edits_since_last_turn>
```diff
--- a/internal/store/db.go
+++ b/internal/store/db.go
@@ -60,6 +60,7 @@
 ...
```
</my_edits_since_last_turn>

<how_to_answer>
For each comment, make the change in the files, or if no change is right, reply.
After the work, end with one line per comment in this exact form, nothing else after them:
c_01: done | <short note>
c_02: reply | <answer to the question>
c_03: declined | <why>
The human edits above were made by me; keep them, build on them.
</how_to_answer>
</review>
````

Design notes:
- **`code_as_commented`** is what the human saw; `<now>` appears only if the live text differs (the editor computes `status`: `current | moved | changed | orphaned`). This is the safeguard against stale queued comments.
- **Line numbers** are hints; the quote is the truth. Always ship both.
- **Human edits diff** is `diff -u` against the batch base (the content the agent last saw or last wrote), capped (e.g. 300 lines, then summarized by file and hunk header with "ask me to paste if needed"). Source: editor keeps the base text per dirty file at last send/last agent-edit ack.
- **Per-comment `id`** lets the reply lines map back reliably (3.6). Opaque short ids.
- **No `how_to_answer` ceremony** where the harness provides richer channel (below). With ACP elicitation / MCP tool available, prefer a tool `review_reply(comment_id, outcome, note)` offered via the harness's MCP server; fall back to the text tail otherwise. (Open Q: harness can inject an MCP tool?)
- **Brevity:** no summary of the project, no persona. The session already has its context, which is the point of targeting the active session.
- Include only files that have comments or edits; do not attach whole files.
- Capture `cwd`-relative paths; if the editor workspace is a different machine from the agent's, the harness maps paths (editor sends workspace-relative paths plus workspace id; harness resolves).

Why not just resources/embedded? Agents differ in `embeddedContext` support; the same bytes in a `text` block are universally accepted and survive adapter translation (claude-agent-acp turns blocks into SDK user messages anyway).

### 3.6 Mapping the response back to comments (no transcript in the face)

Signals, strongest first:

| Signal | Source | Result |
|---|---|---|
| Structured reply (`review_reply` tool or tail lines `c_01: done|reply|declined`) | agent | sets `Outcome` + a one-line `Note`; confidence high |
| Agent diff **touches the anchor range** (`tool_call` kind `edit` with `diff`/`locations` overlapping, or buffer transaction tagged agent) | ACP stream / harness edit stream | `Outcome=edited` (if no reply, inferred) |
| Idle with neither | `state_update` idle | `Outcome=none`, "no change" nudge |
| Turn cancelled / error | stop reason | comments return to `open` (batch un-sealed? no: remains sealed, comments re-queued as a new batch on next send) |

How it looks (zero-transcript):
- Gutter dot changes (hollow dim -> ± glyph for edited, speech glyph for replied/declined).
- Hover/click opens the comment popover: original quote, "Agent: <one line note>", buttons `Resolve`, `Reopen`, (`Show change` jumps to the hunk).
- Agent edits themselves are shown as **reviewable hunks** (keep/reject, Zed action_log style), with the comment id as a badge on the hunk header so "why this change" is visible. Accepting the hunk(s) tied to a comment auto-resolves it; rejecting returns it to `open`.
- A reply that is long ( > ~280 chars) is truncated with "open in session" (harness deep link).
- If a reply does not parse, we **do not guess**: outcome stays `none`; the transcript is one keypress away.

### 3.7 Questions from the agent (card, not chat)

Two ACP channels, one UI:
- `session/request_permission` (tool approval): options map to buttons (`allow_once/always`, `reject_once/always`).
- `elicitation/create` form mode (clarifying questions; flat schema -> radio/checkbox/text/number): see https://agentclientprotocol.com/rfds/elicitation. Claude Code's own `AskUserQuestion` surfaces through adapters as one of these (UNVERIFIED mapping).

UI (reusing the earlier prototype's principles, desktop adaptation):
- A **single question card** anchored to the status pill or, if the question concerns a file/range (from `toolCall.locations`), to that location as a gutter mark. 2-5 buttons; "something else" expands one text field.
- Never modal, never steals focus, never forces a panel open. The pill changes to `Agent asks ▸` (one accent color, the only chromatic element). Notification only when window unfocused (OS notification via harness policy).
- Answering sends and resumes; it does **not** consume the pending review batch (the earlier prototype's rule).
- Out-of-band (URL mode) needs host display + consent; show host, one click.
- Questions are **never** put into the buffer. If the agent proposes alternatives they come as a reviewable hunk or a question card, not text in the file.

### 3.8 Following the agent and agent edits-in-flight

| Capability | Mechanism |
|---|---|
| "Agent is here" | `tool_call.locations[{path,line}]` (ACP) or harness-provided `Activity{Path, Line}` -> thin presence mark in the gutter + optional follow |
| Follow | off by default (zen); toggle in pill, or `Cmd`-click Send for "send and follow" (Zed gesture). Follow never moves the user's caret while they type; it scrolls a secondary view or a peek |
| Live edits | `diff` content -> apply to the buffer as an **agent transaction** (tagged, undo-able as a group), shown as inline hunks. **Dirty buffers**: if the user has unsaved changes in a file the agent is writing, rebase agent edit (3-way: base = last-seen) or surface conflict hunk; never overwrite. The earlier prototype's invariant 7 |
| Disk writes by agent (harness runs agent on same disk) | fsnotify -> compute diff vs buffer base -> same hunk pipeline; this is the likely path with CLI agents, so make it first-class |
| Keep / Reject | per hunk, per file, all (Zed action_log semantics); reject = reverse-apply, comment -> `open` |
| Undo | agent hunks are a named undo group; `Cmd-Z` on keep state un-keeps |

### 3.9 Standalone and degraded modes

| Mode | Send | Edits-in-flight | Comments |
|---|---|---|---|
| Standalone, no session | pill label `Copy`: puts the payload on the clipboard (and optionally writes `REVIEW.md`) | disk watcher only | full |
| Harness | `SessionPort` | harness stream | full |
| Direct ACP (editor spawns an agent itself, optional later) | `acp.Client` adapter | ACP stream | full |

## 4. Zen audit

| Rule | How the design complies |
|---|---|
| As little as possible asking for attention | one pill; hidden when nothing pending; one accent color reserved for "agent asks" |
| No context-less job | Send only to the attached session; otherwise disabled/Copy |
| No agent dumping notes onto surface | agent replies are one-line popovers on an existing comment; no inserted text/comments in the buffer; explanation lives in the harness |
| Agent only edits or asks | edits = reviewable hunks; asks = question card; no third channel |
| Nothing fires without a click | no auto-send, no auto-resolve by agent, no auto-follow |
| Reading the prompt before sending | peek expands on demand (not a modal gate) |
| Quiet when it works | accepted hunks auto-resolve their comments; resolved comments collapse to hairlines |

Risks / places I disagree with or want to challenge the earlier prototype's design:
- The earlier prototype's "hand back with review sheet" suits a small screen; on desktop a mandatory review step is friction. Recommended: click sends, review is optional peek. (Owner: decide, D2.)
- The earlier prototype had 3 states; I add `Outcome` and the orphan flag rather than more states, to keep the visible vocabulary at three.
- "Pill" reuse: don't build a second persistent chrome for sessions; fold session identity/status into the same pill.

## 5. Editor <-> harness interface (Go sketches)

Principles: the editor imports **only** this package (`editor/agentport`), defined in the editor repo, no ACP types leak. The harness (separate Go app) implements it in-process (shared module) or over a socket; ACP adapter implements it directly. Everything is optional via capability flags.

```go
package agentport

// Identity of what the editor is attached to. Opaque to the editor.
type SessionID string

type SessionInfo struct {
	ID        SessionID
	Title     string           // "refactor store", shown in pill hover
	Agent     string           // "claude-code", "codex" ...
	Machine   string           // "local" | a host name; shown only if not local
	Workspace WorkspaceRef     // how editor paths map to agent paths
	Caps      Caps
}

type WorkspaceRef struct {
	Root         string // editor-side root
	AgentRoot    string // path on agent's machine; "" => same
	WorkspaceID  string // harness's id, for rename-stable addressing
}

type Caps struct {
	Queue        bool // harness/agent queues a send made while running
	Steer        bool // mid-turn injection available
	Cancel       bool
	EditsStream  bool // will emit Edit events
	Locations    bool // will emit Activity events
	Questions    bool // will emit Question events
	ReplyTool    bool // review_reply structured channel available
	Transcript   bool // can deep-link to transcript
}

// Provider: how the editor discovers the session to attach to.
// Standalone impl returns (nil, ErrNoSession).
type Provider interface {
	Current(ctx context.Context, ws WorkspaceRef) (*SessionInfo, error) // the "active session" for this window
	Watch(ctx context.Context, ws WorkspaceRef) (<-chan SessionInfo, error) // attach/detach/switch
}

// Port: what the editor calls on the attached session.
type Port interface {
	// Send delivers one sealed review. Mode: Queue (default) or Steer.
	// Returns when ACCEPTED (queued or inserted), not when finished.
	Send(ctx context.Context, id SessionID, r Review, mode DeliveryMode) (Receipt, error)
	Withdraw(ctx context.Context, id SessionID, r Receipt) error // pull back a queued, undelivered send
	Stop(ctx context.Context, id SessionID) error                // user-initiated cancel only

	// Events is the single stream. Closed on detach. Replays current state first.
	Events(ctx context.Context, id SessionID) (<-chan Event, error)

	// Answer resolves a Question or permission surfaced via Events.
	Answer(ctx context.Context, id SessionID, qid QuestionID, a Answer) error

	// OpenTranscript asks the harness to show the transcript (deep link). Optional.
	OpenTranscript(ctx context.Context, id SessionID, focus *ReviewRef) error
}

type DeliveryMode int
const ( Queue DeliveryMode = iota; Steer )

type Receipt struct {
	ReviewID string
	State    DeliveryState // Queued | Delivered | Dropped
}

// Review is what the editor produces. Payload formatting (3.5) is done by the EDITOR
// (it owns anchors and diffs); the harness may wrap it in ACP blocks.
type Review struct {
	ID       string
	Text     string        // fully formatted message
	Files    []FileRef     // for resource_link blocks
	Comments []CommentRef  // ids only, so replies can be mapped
	Note     string
}

// Event is a tagged union (Go: interface with method set; shown as struct for brevity).
type Event struct {
	Kind EventKind
	// Status
	State   State           // Idle | Running | RequiresAction | Unknown
	Stop    StopReason      // on Idle: EndTurn | Cancelled | Error | Refusal
	Bg      []string        // background work labels
	// Activity (follow-along)
	Activity *Activity      // {Path, Line, Tool, Kind}
	// Edit in flight
	Edit *Edit              // see below
	// Reply to a comment
	Reply *Reply            // {CommentID, Outcome(done|reply|declined), Note}
	// Question / permission
	Question *Question
	// Delivery
	Delivery *DeliveryEvent // Queued -> Delivered -> Dropped for a Receipt
}

type Edit struct {
	ToolCallID string
	Path       string          // editor-side path (harness already mapped)
	Kind       EditKind        // Modify | Add | Delete | Move
	Phase      string          // started | done | failed
	// Exactly one representation, whichever the agent gave:
	UnifiedDiff string         // preferred
	OldText, NewText *string   // ACP v1 whole-file form
	WrittenToDisk bool         // true: file already changed on disk, editor reconciles
	CommentIDs []string        // if the agent tagged which comments this addresses
}

type Question struct {
	ID       QuestionID
	Kind     QKind // Permission | Form
	Title    string
	Body     string
	Options  []Option          // permission options, or enum choices
	Schema   json.RawMessage   // flat JSON Schema for form mode, if any
	Location *Location         // optional file+line it concerns
}
```

What the editor **offers** (for the harness to call), kept to a handful and all read-mostly:

```go
// Host is the reverse direction: what the harness (or an ACP agent via harness)
// may ask of the editor. All optional.
type Host interface {
	// Unsaved buffer content for fs/read_text_file semantics.
	ReadBuffer(ctx context.Context, path string, line, limit int) (string, bool /*dirty*/, error)
	// Apply an agent edit as a reviewable transaction (never a blind overwrite).
	ProposeEdit(ctx context.Context, e Edit) (EditResult, error) // Applied | Conflict | Declined
	// Current selection/open files, so the harness can seed "@this" context. Pull-only.
	Context(ctx context.Context) EditorContext // active file, selection(s), dirty files, recent comments summary
	// Comment store access, e.g. harness wants to list open comments. Read-only.
	Comments(ctx context.Context, f CommentFilter) ([]CommentSummary, error)
}
```

Wiring:
- `NoopPort` + `NoopProvider`: standalone. `Send` returns `ErrNoSession`; UI shows `Copy`.
- `harness.Client` (in the harness repo, implements `Provider`+`Port`): gRPC/unix-socket or in-process.
- `acpport.Adapter` (optional, in editor repo behind build tag): wraps an ACP client conn; maps `Send` to `session/prompt` (v1: editor-held queue; v2: native), `Events` from `session/update`/`state_update`, `Answer` from `request_permission`/`elicitation`, implements fs/* via `Host.ReadBuffer`.

Mapping table:

| agentport | ACP v1 | ACP v2 |
|---|---|---|
| `Send(Queue)` | editor holds until `session/prompt` returns; then sends | `session/prompt` immediately; agent holds; `Receipt` from `messageId` |
| `Send(Steer)` | vendor `_meta`/ext only, else refuse | `session/inject` when adopted |
| `Stop` | `session/cancel` | same |
| `Events` State | derived: pending prompt = Running; permission pending = RequiresAction | `state_update` |
| `Activity` | `tool_call.locations` | same |
| `Edit` | `tool_call.content[].diff` | `changes` + `git_patch` |
| `Question` | `request_permission`, `elicitation/create` | same (+ title) |
| `Reply` | text tail parse or MCP `review_reply` | same |

Design notes on the interface:
- **One event stream per attached session**, idempotent replay-on-subscribe so the editor can crash/restart or the user can switch sessions.
- Editor formats the payload and parses replies for *its own comment ids*; harness stays dumb about comments. This keeps the narrow seam: text in, events out.
- No "create session" or "list machines" in this interface by design. Session picking is the harness's UI; the editor shows whichever `Provider.Current` returns.
- Versioned: `agentport/v1` with capability flags rather than version bumps.

## 6. Decisions for the owner (ranked by consequence)

| # | Decision | Recommendation | Alternative |
|---|---|---|---|
| D1 | Who owns comments and where do they live? | Editor owns, sidecar event log in workspace dir (shareable, git-ignorable), not in source and not in the session | Harness-owned (couples editor to harness; breaks standalone) |
| D2 | Send = one click, review = optional peek | click sends, peek on hover/Tab | the earlier prototype's mandatory review sheet before send |
| D3 | Mid-turn = queue (never interrupt, steer opt-in) | queue; editor holds batch if agent can't | steer by default (surprising; vendor-specific) |
| D4 | Agent-response channel | structured reply (tool or tail lines) + diff-touches-anchor inference | pure inference (loses replies/declines) |
| D5 | Edit application: through buffers (reviewable hunks) vs disk-only | agent transaction in buffer + disk watcher fallback | rely on disk only (no hunk review, dirty-buffer clobber risk) |
| D6 | v1-only vs v1+v2 | support both behind `agentport`; v2 first-class for state/queue | v1 only (no real status, no queue) |

## 7. Open questions for the owner (facts about the harness we cannot know)

1. **Who holds the ACP connection?** If the harness is the ACP client, can it multiplex a second consumer (the editor) onto the same session's `session/update` stream, or must it re-emit through its own API? (Determines whether `Events` is a relay or a tap.)
2. **Active session identity:** is there a single "active session" per window/workspace, or many? How does the editor learn which one the user means (harness UI focus, explicit attach, per-worktree binding)?
3. **Mid-turn delivery in the harness:** does the harness already queue prompts for CLI agents (tmux-style stdin injection?) or only ACP ones? What does it do for CLI agents that have no ACP (Claude Code TUI, Codex TUI): is there any structured event stream, or only stdout?
4. **Where do agents run vs the editor?** If on another machine: does the editor see the same filesystem (mount, sshfs, remote editor backend) or a synced copy? This decides whether edits arrive as disk changes, diffs over the wire, or both, and whether `fs/read_text_file` (unsaved buffers) matters.
5. **Can the harness expose an MCP tool** (`review_reply`) to every session it hosts, or must replies be text-tail parsed?
6. **Edit authority:** may the editor be the one that applies agent edits (so we can hold them as hunks), or do agents write straight to disk? If straight to disk, do we get per-tool-call attribution (`toolCallId`) to link hunks to comments?
7. **v1/v2 status of the agents in actual use** (claude-agent-acp version, Codex App Server adapter) and whether the harness normalizes them.
8. **Sidecar location:** `.doctalk/` in repo OK, or must the repo stay clean (then app-data keyed by workspace id)? Should comments sync across machines (via harness)?
9. **Language/scale scope for anchoring:** only code files, or markdown/notes too (the earlier prototype used Yjs relative positions)? Is a CRDT/multi-writer buffer in the editor's plans? (If yes, anchors should be CRDT-relative; otherwise rope marks suffice.)
10. **Attribution of human edits:** include *all* human edits since last turn, or only those since the last send? What about edits made while the agent turn was running (they conflict with the agent's base)?
11. **Question UX ownership:** should permission/question cards appear in the editor at all if the harness already has its own surface for them (risk of double notification)? Which one wins when both are open?
12. **Privacy:** may comment bodies and code quotes pass through the harness logs (the earlier prototype redacts them in its flight recorder)?

## 8. Not verified / caveats

- Go ACP SDK status and quality (`coder/acp-go-sdk` or other): not checked.
- Gemini CLI native ACP depth, Cursor/Copilot ACP details: only the agents list page.
- Conductor: no results; claim omitted.
- `_meta.steering` shape in claude-agent-acp/codex-acp: reported by a search summary, not seen in a primary doc.
- Orca and Zed prompt formatting for sent reviews: not retrieved (Zed commit page unreachable; local ref contains no found formatter in `crates/agent_ui/src/*.rs` by grep; likely in `git_ui`/`editor` — not read).
- v2 is alpha; field names in 1.5 for v2 (`changes`, `git_patch`, `state_update`) are from the migration page and may shift.
- Anchor-mark cost and fuzzy re-anchor thresholds are proposals, not measured.

## 9. Reference index

| Topic | Path / URL |
|---|---|
| Earlier prototype: comments, hand-back, question cards | the earlier prototype's UX and design docs (not in this repo) |
| Earlier prototype: durable anchors | the earlier prototype's inline-comments design ("Durable anchors", invariants; not in this repo) |
| Zed review comments | `refs/zed-industries_zed/crates/editor/src/git.rs` (StoredReviewComment), `crates/git_ui/src/project_diff.rs` (SendReviewToAgent) |
| Zed agent edit tracking | `crates/action_log/src/action_log.rs`, `crates/agent_ui/src/agent_diff.rs` |
| Zed ACP client | `crates/acp_thread/src/{acp_thread,submission,mention,elicitation,diff}.rs`, `crates/agent_servers/src/acp.rs` |
| Zed queue UI | `crates/agent_ui/src/conversation_view/message_queue.rs` |
| VS Code comments API | `refs/microsoft_vscode/src/vscode-dts/vscode.d.ts` l.17785-18001; `src/vs/workbench/contrib/comments/browser/` |
| VS Code chat attachments | `src/vs/workbench/contrib/chat/common/attachments/chatVariableEntries.ts` |
| ACP v2 migration | https://agentclientprotocol.com/protocol/v2/migration |
| session/inject proposal | https://github.com/agentclientprotocol/agent-client-protocol/discussions/1220 |
| Elicitation RFD | https://agentclientprotocol.com/rfds/elicitation |
| Zed agent panel docs | https://zed.dev/docs/ai/agent-panel |

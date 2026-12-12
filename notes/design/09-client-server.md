# 09. Client and server: the split, the protocol, failure semantics

Written 2026-11-19 by Claude (design author for this note). **Revision 2**, after an independent
attack (not published) and rulings R9, R12, R13 (`notes/RULINGS.md`). Status: design, nothing
built. `ARCHITECTURE.md` wins where it disagrees; `10-save.md` wins on what happens on disk.

Labels on numbers: **measured** (by me, with a measurement program not published here, Apple M4 Pro, Go 1.26.5),
**attacker-measured** / **attacker-simulated** (from the attack, not re-run by me), or
**estimated**. Nothing was measured over a real network or real ssh by anyone.

## Changes after attack 1

| Finding | Disposition |
|---|---|
| B1 own save returns as an "external change" | **Changed.** Document state is `(seen, disk, known revisions, in-doubt set)` (§4.4). A disk content equal to any text the client ever sent or loaded is recognised as that revision; nothing is merged. With a write in doubt and an unknown disk content the client asks. Server memo deleted. C9 rewritten |
| B2 green while bytes change; base chosen by the machine | **Changed.** §5.3 states what a mark covers and what green claims; the "loud, not silent" row is withdrawn for level B; bases carry their origin; the view never shows a bare 100% |
| B3 local mode: mark store in the agent's reach | **Accepted as a limit**, claimed nowhere any more; options are owner question 1 (§12) |
| B4 poll misses symlink targets and same-tick rewrites; torn read | **Changed.** Poll stats the target and every link on the way; racy rule; an event forces a hash (§4.3). C10 and C12 reworded |
| B5 suspend | **Changed.** Wall clock as second witness; a sleep is a disconnect (§3.1). C8 reworded |
| B6 "already done" wrong for commit, create, rename | **Changed.** "Already" exists only for a content write. Create, delete, rename, commit: look, then ask (§3.2). C5 narrowed |
| W1 flow control | **Changed.** One link-wide bulk window sized rate × RTT, one bulk transfer at a time; §7 corrected; reads resume by offset |
| W2 ssh options | **Changed** (§8): no master, keepalives, askpass, sentinels |
| W3 daemon lifetime, journal place, dependence on withdrawn code | **Changed.** No daemon in v1; durable state under `~/.local/state/kaagaz`; the write path is note 10's, not today's `Local.Write` |
| W4 build id | **Changed.** Id = SHA-256 of the server binary; delete by age. "Level A is one `cp` from level B" stated, **not fixed** (reason in §8) |
| W5 language-server mirror | **Deferred with its eight constraints recorded** (§5.4). No mirror, no LSP in v1 |
| W6 local and remote diverge | **Changed.** The in-process carrier copies; control frames coalesce; latency is injected in the default test run; liveness needs a PONG. C16, C3 reworded |
| W7 hostile-server resources and display | **Changed.** Cache and object bounds; names escaped; C7 says what it does not prove; journal named by hash. Gitlink: answered by the code since R9 (§5.2) |
| W8 journal cost, inexact merge, order rule, tree hint | Journal appends edits; inexact case asks; the poller takes the per-path lock; tree hint is moot (mirror cut) |
| O1 daemon, O3 name mirror, O4 delta save, O5 memo, O6 extra carriers and negotiation fields, O7 git writes / blame / log / search / `lsp.raw` / class O, O8 waiver digests and attestations | **Cut from v1**, all eight |
| O2 "or two ssh processes" | One link-wide window adopted; **two ssh processes rejected for v1**: a second authentication (a second FIDO touch), and two server processes for one client. Kept as the first thing to try if loss hurts |
| B2 repair "extras as a second verified tree so waivers bind to content" | **Rejected.** An unexamined tree is by definition never read; any digest of it is the machine's statement. A waiver is shown as "never read", is never green, and names a path (as `review/DECISIONS.md`) |
| B2 repair "signed attestation" | Deferred to owner question 2 |

Invariants changed: C2, C3, C5, C6, C7, C8, C9, C10, C11, C12, C13, C14, C15, C16, C17 (marked in
§9). C18 is deferred with the mirror. New: C19, C20.

## 0. Summary

1. The client (the editor window) owns text: buffers, undo, selections, markers, comments, review
   marks. The server (a small Go binary beside the code) owns the medium: file bytes, conditional
   replace, change hints, directory listings, and the raw files of the git object store. In v1
   the server knows nothing about git and runs no language server.
2. One protocol, hand-rolled: length-prefixed binary frames, tagged varint/bytes bodies,
   requests, state notifications, one bulk stream at a time under a link-wide window, all on
   **one ordered byte stream**. Remote carrier: the system `ssh` running `dtserver` on stdio.
   Local carrier: Go channels carrying the same encoded bytes. No daemon in v1.
3. **The server keeps no session state.** Everything is rebuilt from the client; reconnect and
   a new server process are the same thing.
4. The one mutation in v1 is note 10's `Replace(name, expect, new, content)`. The client never
   reissues blindly: after a lost reply it looks at the disk, and what it finds is either a
   revision it knows (settled, nothing merged), the expected old content (send again), or
   something else (ask).
5. Change notification is state: "this file is now at identity I". A poll that looks at the
   target bounds how late, and a racy look is repeated.
6. Review marks live on the client and cover exactly the bytes the client fetched and hashed,
   against a base id the client holds. Green means "you saw every difference between that base
   and those bytes". It does not mean the machine holds those bytes now.

## 1. The split

### 1.1 Who holds what (v1)

| State or operation | Side | Why |
|---|---|---|
| Buffer text, revision log, rebase, undo, markers, selections, scroll | client | Typing and painting wait for nothing (C1) |
| Syntax highlighting, gutter diff against a cached base blob, search in open buffers | client | Keystroke-adjacent |
| Per document: `seen`, `disk`, known revisions, in-doubt set, pending save (§4.4) | client | The server restarts; this must not |
| Comments and batches (note 03) | client | The reviewer's words |
| Git object reading, tree parsing, change set, ledger, coverage, `Verify` (`review/gitobj`, `review/changeset`, `review/ledger`) | client | R9: the truth path runs no program and believes only hashes; the server is a byte supplier |
| Review marks, waivers, base ids with their origin | client | §5.3 |
| Caches: verified git objects by id; file contents by SHA-256. Bounded (§5.1) | client | Verifiable, so safe to keep |
| Recovery journal of dirty buffers (§3.5) | client | A dead link plus a client crash must not lose typed text |
| File bytes; `Read`, `Stat`, `Replace`, leftovers: note 10's `Store`, implemented by `Local` | server | Check and replacement must be next to the file |
| Polling and kernel events for subscribed files | server | They are local to the kernel that has the files |
| Directory listing on demand; file-name query for quick-open | server | No mirror in v1 (attack O3) |
| Raw files of the object directory (loose objects, packs, indexes), by name and byte range | server | `gitobj.Supplier`: no git knowledge needed, nothing to believe |
| Working-tree walk for a review: entries with kinds, sizes and the server's hash of each file | server | A hint about what to fetch; never the truth (§5.2) |
| Stat cache for that walk; note 10's recovery records | server, `~/.local/state/kaagaz/` | Durable, not per build, not on a tmpfs |
| Language servers, document mirrors | **not in v1** (§5.4) | Milestone M5; the mirror needs a codec both sides share |
| Git writes (stage, commit, checkout), blame, log, tree-wide search | **not in v1** | The harness has a terminal; each is a retry problem (§3.2) |
| Agent sessions | harness | Not this protocol |

### 1.2 Trust boundary

Parties: the user's machine and client (trusted); the link (ssh: secrecy, integrity, host key);
the code machine (server process, disk, every process of that uid, the agent).

**Level A:** the agent is another process of the same uid and `dtserver` is honest.
**Level B:** the agent controls the machine, `dtserver` included. Level A becomes level B with
one `cp` over the server binary (§8), so the note relies on level A for nothing that matters to
review; it only says which extra statements are true while level A happens to hold.

| The server is relied on for | Not for |
|---|---|
| Availability | The bytes of a git object: the client hashes each against the id it asked by |
| Doing a `Replace` it acknowledged | What a name resolves to: the client reads ref files as bytes and labels any base found that way "chosen by the machine" |
| "This is what the disk holds", as a time-of-check statement, true only at level A | Coverage, partition, diff |
| Hints: stat tuples, the walk's stated hashes, ignore labels | Marks: none is ever sent or received |
| | Anything executed, any local path, any unbounded allocation on the client (C15) |

For an ordinary editor tab the server is simply believed: the hash that comes with a file read
guards against accidents in transit, not against the server (it states the hash of whatever it
sends). **Only bytes in the review pane are bound to anything.** A tab and the review pane can
show different bytes for one path at level B, and both verify.

## 2. The protocol

### 2.1 Carrier: ruling (unchanged, with one cut)

| Candidate | Ruling |
|---|---|
| System `ssh` child, `dtserver` on its stdio | **Remote.** No port, no own crypto or auth; the user's keys, jump hosts and `known_hosts` work. Costs: one TCP stream (head-of-line blocking), stdout pollution by rc files, a new process per reconnect |
| Go channels in-process | **Local** |
| Detached daemon behind a proxy and unix socket | **Cut from v1** (attack O1, W3). The server is the ssh child and dies with it. Price: nothing warm survives a drop; in v1 nothing warm exists. Returns with language servers, with its socket under `~/.local/state` |
| Two ssh processes (interactive, bulk) | Rejected for v1 (second authentication, two server processes). First remedy if loss on bulk hurts typing-adjacent calls |
| ControlMaster channels, `x/crypto/ssh`, TCP+TLS, QUIC | Rejected as before; QUIC remains the real fix for head-of-line blocking |

The session layer assumes a reliable, ordered byte stream that may end at any byte, and never
assumes the peer saw what was written. The same `dtserver` on a local child's stdio is the ssh
carrier minus ssh, and is how CI exercises that carrier; it is not a third carrier.

### 2.2 Encoding: ruling (changed 2026-11-20, second attack F12, lead's ruling)

One frame layer, `wire`'s (§2.3 layout, kind numbers as in the table). Bodies of REQ, RES,
NOTE (EVENT in `wire`), HELLO and GOAWAY are JSON; DATA frames carry raw bytes and nothing
else; file content always travels as DATA, never inside JSON. No hand-written field codec.
Rejected as before: protobuf library, gob, gRPC.

**Measured** (2026-11-20, the measurement program's `walk200k` case, Apple silicon, best of 5,
machine busy with a test run): a walk answer of 200,000 entries (path
~70 bytes, kind, mode, size, SHA-256 as hex) is **34.5 MiB of JSON, encoded in 31 ms, decoded
in 250 ms**; the planned field codec makes 20.6 MiB in 9 ms. CPU is noise against the round
trips; bytes are not: at the assumed 10 MiB/s, JSON costs about 1.4 s more for the whole
walk. Flate level 1 brings the JSON to 10.1 MiB. If the walk is ever sent whole over a far
link, compress it (or send hashes as DATA) rather than bring back a second encoding.

### 2.3 Frame

```
frame   = len:u32le  kind:u8  id:uvarint  body          len counts kind+id+body, max 1 MiB
body    = JSON, or raw bytes in a DATA frame (§2.2)
```

Each side first writes `\x00dt9\r\n\x1a\n` and discards up to 64 KiB until it reads it.
A long frame, unknown kind or malformed known body: GOAWAY, close, reconnect. Unknown fields
are skipped.

| kind | Name | Meaning |
|---|---|---|
| 1 | HELLO / HELLO_OK | Handshake (§2.4) |
| 2 | REQ | Method + arguments; ids chosen by the client, increasing |
| 3 | RES | Exactly one terminal answer per REQ: result, or typed error |
| 4 | DATA | Chunk of the one bulk transfer, either direction, ≤ 64 KiB |
| 5 | END | Bulk transfer complete; carries SHA-256 of the content |
| 6 | CREDIT | Receiver grants bytes |
| 7 | CANCEL | Advisory; RES still follows |
| 8 | NOTE | `{subject, gen, identity}` (§3.3) |
| 9 | PING / PONG | Liveness (only a PONG to one's own PING proves both directions), RTT |
| 10 | GOAWAY | Reason; sender closes |

Requests come only from the client (C15).

**Bulk and flow control (changed).** Anything over 64 KiB in one direction is a bulk transfer.
v1 allows **one bulk transfer at a time per direction**; others queue on the client. One
link-wide window `W` per direction: the sender never has more than `W` un-credited bytes
outstanding. `W` = measured throughput × measured RTT, clamped to [64 KiB, 4 MiB], starting at
64 KiB (attacker-simulated: a fixed 256 KiB window caps a far link at 2.9 MiB/s; rate × RTT
gives 9.3 MiB/s with interactive p99 86 ms at RTT 80 ms; eight parallel windows cost 200 ms).
Small requests, answers and NOTEs need no credit and go ahead of DATA.

**Writer.** One writer goroutine per side: control (PING, PONG, CANCEL, CREDIT) > REQ/RES/NOTE >
DATA. The control queue is unbounded but coalescing (credits add up; at most one PONG pending),
so a reader that must emit CREDIT never blocks behind a writer blocked on a full pipe.

**Cancellation.** The server stops if it has not reached the commit point (note 10: W11 / C3 /
first byte of I5) and answers `cancelled`; past it, it answers the real result.

**Ordering.** (a) Frames on a link are totally ordered. (b) Mutations of one path arriving on
one link are applied in arrival order under a per-path lock. (c) NOTEs for one subject have
increasing `gen`. (d) The poller takes the same per-path lock before it looks, so the RES of a
`Replace` is queued before any NOTE that reflects it. Nothing else. Two server processes (an old
link's process draining, or a second client) share no lock: safety between them is note 10's S1
and S4, not this lock.

### 2.4 Handshake

```
HELLO    {build, client_id}
HELLO_OK {build, incarnation, limits, caps}
```

- `build` = SHA-256 of the server binary. The client states the hash of the binary it carries
  for that platform; the server states the hash of its own executable, read at start. Unequal:
  GOAWAY(`wrong-build`), the client installs and retries. Nothing is negotiated, so the
  `proto` and `features` fields of revision 1 are gone. In-process they are equal by
  construction.
- `incarnation`: 128 random bits per server process; scopes every `gen`.
- `caps`: facts about the machine (note 10 §2.0 decides per file system; here only: path
  separator, whether kernel events exist, whether names fold case).
- There is no session id and no `session_known`: the server holds nothing to know.

## 3. Session semantics under failure

### 3.1 Liveness and sleep

Each side PINGs every 2 s when it has sent nothing else. **Dead** = no PONG to an own PING for
6 s, or the carrier ended (thresholds **estimated**). On death the client kills the carrier and
starts a new one with back-off 0, 0.5, 1, 2, 5, then 10 s for ever, with jitter.

**Two clocks (changed, B5).** With every received frame the client records both monotonic and
wall time. Once a second, and on every input event, it compares the two elapsed times. If wall
time advanced more than 5 s beyond monotonic time, the machine slept: the link is declared dead
at once without waiting for a PING, exactly as below. One machine comparing its own two clocks;
C12 is untouched.

The staleness label is the **wall-clock time of the last frame**, shown absolute and as an age
(`last heard 18:00, 15 h ago`); the age is the larger of the two elapsed times. If the wall
clock went backwards the absolute time is shown with `clock changed` and no age.

On link death, at once, on the client: every request in flight ends with `ErrLinkLost` (C3);
the bulk transfer is abandoned (a read keeps what it has, §4.6); every sent-and-unanswered
`Replace` is now **in doubt** (§4.4); every pane fed by the server is marked stale (C8).
On the server: stdin ends; requests already read are finished; the process exits.

**After wake** the user sees, within one frame of the first input or timer tick: text and
cursor as left; strip `reconnecting, last heard 18:00 (15 h ago)`; tree, review pane and file
status dimmed with the same label; documents with a save in doubt say so. After reconnect each
document looks at its file (§4.4) before anything is shown as current again.

### 3.2 Retry semantics, per operation

There are three behaviours, and "already done" exists in exactly one place.

| Operation | In v1 | After `ErrLinkLost` the client | Server answer on a repeat | Why this and no more |
|---|---|---|---|---|
| Read, stat, list, name query, object-store file range, walk | yes | Reissues if still wanted | Fresh answer | No effect to duplicate |
| **Content write** `Replace(expect = hash e, new = n)` | yes | **Looks first** (subscribe answer gives `disk`). `disk = n`: settled as saved, nothing sent. `disk = e`: sends the identical request. Otherwise §4.4 | Note 10 S11: `cur = n` → `Already`; `cur = e` → perform; else `ErrChanged{Now}` | `Already` is provably right: the name holds exactly the bytes asked for, whoever put them there, and the answer claims only that |
| **Create** `Replace(expect = absent, new = n)` | yes | Looks. `disk = n`: settled. **Absent: not sent again.** The tab says `not saved: the file is not there` and Save is one key | `cur = n` → `Already`; absent → perform; else `ErrChanged` | Absent after a lost reply is "never created" or "created, then removed on purpose" (`git clean`). They cannot be told apart, and re-creating a removed file is not harmless, so the user decides |
| Leftover removal (note 10 `RemoveLeftover(name, id, is)`) | yes | Reissues | Gone → done | Deleting our own named leftover twice is deleting it once |
| **Delete** `{path, expect = hash}` | no | Looks, shows the state, never repeats by itself | Absent → `absent` (a fact, not "your delete did it"); `cur = expect` → perform; else `ErrChanged` | A present file with the same content may have been put back by someone |
| **Rename** `{from, expect, to}` | no | Lists the directory, shows the state, never repeats by itself | See below | |
| **Commit** | no | Reads HEAD's ancestry through its own object reader: the commit it built is an ancestor of or equal to HEAD → done; else asks | Never "already" | With signing or hooks the id is not a function of the request; a retry may run hooks twice |
| Directory delete or rename | no | Not specified | | A directory has no content hash; needs its own design |

**Rename, when built.** The server judges `to` by **file identity and listed spelling**, never
by `stat` of the name: it lists the directory; `to` is free if no entry is spelled `to`
byte-for-byte *or* the entry that `to` resolves to is the same (device, inode) as `from`
(a case-only or normalisation-only rename on a folding volume, the macOS default). It renames,
lists again, and answers with the spelling now stored. After a lost reply the client lists the
directory: an entry spelled `to` with hash `expect` and none spelled `from` → done; the reverse
→ not done, offered again; anything else → shown as it is.

**Stated non-guarantees for content writes.**
- *ABA.* The write was applied, the reply lost, someone restored exactly `e`, the client looks,
  sees `e`, sends again: the write happens twice and the restore is overwritten. Not detectable
  from either side without a file-version identity. Accepted.
- *Late frame.* With no daemon, the old link's server process may still be draining its input
  when the new one answers. A `Replace` it applies late is safe on disk (conditional, and
  verified as note 10 says) and is recognised by the client as a known revision (§4.4) whenever
  it lands. The one bad shape needs a third party as well: the late write applies only if the
  disk is `e` at that moment, so after the client has moved on it takes someone restoring `e`
  exactly. Same class as ABA.

There is no server memo of completed writes (attack O5): the client's known revisions do that
job and survive restarts.

### 3.3 Notifications are state

`subscribe {path, known}`, `known` being the identity the client holds. The server answers at
once with a NOTE if the file's identity differs, and afterwards whenever it changes. A NOTE
carries the full identity (note 10 `Identity`: hash or absent, hints, canonical path). After any
reconnect the client subscribes again for every open document; that one message is first
subscription, resume and restart recovery (C2). `gen` only orders NOTEs of one subject within
one incarnation. v1 subjects are files; trees and repositories are not subscribed (lists are on
demand; a review is reloaded on request and says when).

### 3.4 Each operation when the link dies

"Before" = not yet written to the carrier. "During" = written, no RES. Documents are described
by the state of §4.4. A new server process is the only kind of reconnect, so there is no
separate restart column.

| Operation | Before | During | After reconnect |
|---|---|---|---|
| Typing, undo, selection, scroll, find in buffer | No link involved | same | same |
| Open (read) | Tab says `waiting for host`; nothing is shown as the file | Abandoned; received bytes kept only as a resumable partial (§4.6), never shown | Reissued |
| Save, file exists (`e → n` at revision r) | Becomes the pending save (one slot) | `(n, r)` joins the known revisions; the write is **in doubt**; strip `save not confirmed`; `seen` unchanged | Look. `disk = n` → `seen := n`, saved at r. `disk = e` → same request again. `disk` = another known revision → `seen` := that, saved at its revision, then the save the user last asked for is sent against it. `disk` unknown → CHANGED ON DISK, ask; no merge (§4.4) |
| Save, new file | Pending save | In doubt | Look. `disk = n` → saved. Absent → not repeated; ask. Other → ask |
| Save again while down or in doubt | Replaces the pending slot; `expect` is filled in only when it is sent | n/a | Sent after the look, against the `seen` the look produced |
| Note 10 `Displaced` or `ErrDamaged` answer lost | n/a | In doubt as any save | The repeat's answer carries `Leftovers` (note 10 §6.3); the client handles them as note 10 §5 says |
| File NOTE | n/a | Lost | The subscribe answer carries the current identity |
| Directory list, name query | Pane says `waiting for host` | Abandoned | Reissued if the pane still shows it; old results stay dimmed with their time |
| Object-store range read | Review load waits | Verified objects already cached stay; the rest is reread | Continues; the load restarts its walk request |
| Working-tree walk | Waits | Abandoned whole | Reissued; a walk is one consistent pass or `Torn` |
| Review mark, waiver, comment | Local | same | same |

### 3.5 While disconnected

- Editing is unaffected. Nothing typed is pending; only saves are.
- One pending save per document: the snapshot the user last asked to save. Not a queue (C11).
- **Recovery journal.** While a document is dirty and the link is down, or a save is pending or
  in doubt, the client journals it locally: one full text, then the composed change set since
  the last write appended at most once a second (bytes proportional to the edit; a new full
  text when the appendix outgrows it). Files are named by a hash of (host, path) only, never by
  a server-supplied name. The journal also holds `seen` and the known revisions' hashes. It is
  removed when a save is confirmed, and offered at next open: directly if the file still hashes
  to the journal's `seen`, as a comparison otherwise. Written off the paint goroutine.
  Note 10's leftovers and records are the server-side counterpart and are not duplicated here.

## 4. Files

### 4.1 Identity

| | Use |
|---|---|
| Path (bytes, the server's spelling) | Names a document. The client never parses or joins server paths |
| Canonical path | Returned with every identity. Tabs with equal canonical paths share one buffer. A change of canonical path is a change of identity |
| SHA-256 of content | The version. Every condition and comparison uses it |
| (device, inode), times, size, mode, flags | Hints (note 10 `Hints`): reasons to hash, never proof. (device, inode) additionally answers "is this the same file" for a case-only rename |

Hard links are not detected as one file in v1; the second tab's save is refused as changed.

### 4.2 The write

The wire request is note 10's `Replace(name, expect, new, content, opt)` and the server is note
10's `Local`. This note adds nothing to what happens on disk and takes back revision 1's
reference to today's `filestore.Local.Write` (exchange-and-undo was withdrawn by R8). From note
10 this note uses: there is no unconditional write (S6); the server checks that the received
bytes hash to `new` before the commit point; a refused save changed nothing (S5); `Displaced`
and leftovers are disk state that any later answer reports (S4, S7); in-place mode cannot
promise whole-or-nothing and says so (S2b).

Content travels inline (≤ 64 KiB) or as the bulk transfer. Delta save is cut (attack O4).

### 4.3 Noticing change

Kernel events are lossy and optional. **They are only a reason to look sooner; and a look
triggered by an event always hashes** (B4: an event followed by a tuple compare can land inside
one timestamp tick and learn nothing).

For each subscribed file, every 1 s:

1. Resolve the path. `fstatat` **the target** (the canonical file) and `lstat` each symbolic
   link on the way. The hint tuple is the target's hints plus each link's (inode, ctime, link
   text). (Revision 1 `lstat`ed the name: attacker-measured, a link's tuple does not move when
   its target is rewritten.)
2. If the tuple differs from the last look: hash; NOTE if the identity differs.
3. **Racy rule.** If the target's mtime or ctime is within 2 s of the server's clock at the
   look (either side of it), the tuple is not trusted to stand for the content: hash now and
   again at the next poll, until the times are older than 2 s. On a file system whose times come
   from another machine (NFS and the like, by `fstatfs` type) every look is racy.
4. Reads use the same rule: hash while reading, compare `fstat` before and after, and if the
   file is racy at the end read again until two consecutive reads agree in hash (three tries),
   else `ErrTorn` (note 10 §2.1 owns the read; this is the requirement on it).

Cost: one or a few `stat` calls per open file per second, plus a hash per second for files
modified in the last 2 s (100 KiB: 71 µs, **measured**). What still defeats it: a writer that
can set ctime (root), and then the save's condition is the backstop.

On the client everything is level-triggered (§4.4). Today's `Document.diskEvent` drops an event
that arrives during a save and never looks again; note 10 §5 fixes that.

### 4.4 The document's file state (changed: B1, R13)

Per document the client holds:

| | |
|---|---|
| `seen` | The identity the buffer was loaded from or last confirmed saved as, and `savedRev` |
| `disk` | The latest identity reported (or `unknown` while the link is down) |
| **Known revisions** `K` | hash → revision, for every text this document was loaded as, confirmed saved as, **or sent in a write, answered or not**. Never forgotten while the tab lives (a few entries) |
| **In-doubt set** `U` | Writes sent and not answered: `{expect, new, revision}` |
| Pending save | At most one snapshot |

**Rule**, evaluated whenever any of these changes (never on an event edge):

1. `disk = seen`: in sync. If `U` holds a write with `expect = seen` and it is still the save
   the user wants, send it again (for a create: ask, §3.2). Then the pending save, if any.
2. `disk ∈ K` (and ≠ `seen`): the disk holds the text of revision `K[disk]`. Set
   `seen := disk`, `savedRev := K[disk]`. **The buffer is not touched.** This is a statement of
   fact whoever wrote those bytes, so a lookup hit cannot be wrong. This is the row that makes a
   lost-reply save, a late frame, and a `Replace` answered `ErrChanged{Now = own earlier write}`
   all harmless.
3. `disk ∉ K`, `U` empty, and `savedRev` is a pinned revision whose text is `seen`'s content:
   an external change with a certain base. Read it; submit
   `Tx{Actor: Disk, Base: savedRev, change: diff(seen text, disk text)}`, `AllOrNothing`; the
   buffer rebases it over what was typed since (note 01 §4.8, buffer DECISIONS 7-9b). Applied:
   `seen := disk`. Conflict: nothing applied; CHANGED ON DISK; note 10 §5's choices.
4. `disk ∉ K` and (`U` non-empty **or** no revision holds `seen`'s text): **ask.** CHANGED ON
   DISK with reload / compare / overwrite (`Replace(expect = disk)`), and when `U` is non-empty
   the comparison is offered against both candidates (`seen`, and the in-doubt text). No diff is
   ever merged into the buffer from an uncertain base.

An entry leaves `U` when: its `Replace` is answered; or `disk` is observed equal to its `new`;
or `seen` moves to something other than its `expect` (a confirmed later write, or the user's
answer in row 4). After the last, a late copy can apply only if a third party restores `expect`
exactly (§3.2, late frame).

**Stated cost of row 4's second clause.** After row 3 succeeds while the user has unsaved
edits, `seen` is the agent's content and no log revision holds exactly that text. The *next*
agent write before the user saves therefore asks. Revision 1 proposed merging there with a diff
standing in for the recorded edits; the attack and I agree it must not ship unproven. The exact
route (compose the inverse of the applied disk change with the log since, trim as `Net` does,
rebase against that) needs a pure-rebase seam in `text/buffer` and an identity-oracle test; it
is build step 12 and until then the user is asked. Agents that write through the harness with a
stated base revision (note 01 Q1) do not hit this at all.

Note 10 S12 and §5 still say `(seen, disk, inflight)`; where document state is concerned this
section is the newer ruling (R13) and note 10 should adopt `K` and `U`. `inflight` is `U`
restricted to a live link.

### 4.5 Directories and quick-open (changed: mirror cut)

- `list {dir}`: one call returns all entries of one directory with kind (and, for links, the
  target text). Never one call per entry: a call costs about 0.9 µs in-process and about 3 µs
  through pipes (attacker-measured session skeleton; my 0.29 µs was a bare echo), three times a
  direct `lstat`.
- Quick-open is `names {root, query}` answered from an index the server builds by walking
  (428 ms for this repository with `refs/`, 41,172 files, **measured**, warm) and refreshes on
  events and on demand. **In remote mode quick-open needs a round trip per query**; this is the
  one typing-adjacent operation that does, and it is not text entry.
- The tree pane lists expanded directories on demand and re-lists them on focus and on a slow
  timer; entries show their age when the link is down.

### 4.6 Large files, special cases

- A read over 64 KiB is the bulk transfer. The client hashes as it receives; END carries the
  hash. **Resume:** `read {path, offset, expect}` continues a partial whose hash was stated at
  the start; the server answers `changed` if the file no longer hashes to `expect`. A link that
  dies during a 1 GiB read therefore does not start over (attack W1).
- Kinds are checked before any open; FIFO, socket, device, directory are typed errors and are
  never opened blocking (note 10 S9).
- Symbolic links are followed; the root is a convenience, not a sandbox.
- Not valid text: read-only, as today.

## 5. Git, ledger, language servers

### 5.1 What crosses the link for a review

Aligned with the code as of R9 (`review/DECISIONS.md`, "bytes in, no git"): the ledger runs no
program and reads the base through `gitobj.Supplier`:

```go
type File interface { io.ReaderAt; io.Closer; Size() int64 }
type Supplier interface { Open(name string) (File, error); List(dir string) ([]string, error) }
```

| Need | Wire call | Trust |
|---|---|---|
| Base objects | `store.list {objdir, dir}`, `store.read {objdir, name, ranges...}` (several ranges in one call), `store.size` | None needed. The client's `gitobj.Store` verifies every object against the id it asked by; pack indexes, offsets and delta chains are hints; a lying supplier can only make a read fail, which becomes a visible unreadable atom |
| Refs, `HEAD`, `.gitignore`, alternates file, nested `.git` | Plain `Read` | Labels only, and a base found through them is marked "chosen by the machine" |
| Working side | `walk {root}` → stream of `(path, kind, mode, size, hash as stated by the server)`, one consistent pass or `Torn`; then `Read` of files | The stated hash is a hint about what to fetch. See §5.2 |

Client caches: verified objects by id; pack index blocks by (pack name, size, range). Budget
2 GiB per workspace (**estimated** default), evicted by last use. An object over
`gitobj.Limits.MaxObject` (1 GiB), a delta chain over 4,096, or changed content beyond
`Options.LoadBytes` is a visible atom that cannot be marked, as the code already does.

**What the code does not have yet.** `review/changeset/walk.go` calls `os` directly. The split
needs the working side behind an interface of three calls (list a directory, `lstat`, guarded
read of a regular file), with the server's batched `walk` as its remote implementation. The
server-side walk reuses `gitobj.OpenRegular` and `Guard` (no blocking on FIFOs, 20 s limit).

**Unmeasured and likely the dominant remote cost.** Finding one object in a pack through
`ReadAt` is a fan-out lookup, a binary search in the index, then the object and its delta
bases: several dependent round trips per object unless index blocks are cached and ranges are
batched. A review of 500 changed files reads on the order of a few thousand objects. If
measurement shows this is slow, the remedy that keeps the trust model is an object-level
supplier (the server runs the same reader and sends whole objects; the client still verifies
each id), which needs a second supplier interface in `gitobj`. Not designed here.

### 5.2 How a review is loaded

1. The client holds the base as a **full object id** together with its **origin**:
   `held` (the client recorded it before the agent began: the harness's session-start id, or an
   id the user pasted) or `named on the machine` (the client resolved a name by reading ref
   files the agent can write; `Rev.ByName` in the code). The server is never asked to resolve
   anything.
2. The client reads the base tree with its own reader over the supplier.
3. `walk` gives the working side's entries with the server's stated hashes.
4. For every path whose stated (kind, mode, hash) differs from the base entry, and every path
   on one side only, **the client reads the file and hashes it itself**; that hash, not the
   stated one, enters the change set. A path stated equal to the base is not fetched; it is
   counted as "reported unchanged by the machine" and the count is shown.
5. The client builds the change set, ledger, partition and `Verify` (existing code), where the
   "disk" of `Verify`'s rebuild is the set of entries from steps 3-4.
6. Marks are matched by fingerprint from the client's store.

Submodules: per R9 and the code, a gitlink is an entry like any other, and a checked-out
submodule's files are compared with the files of the recorded commit when that commit can be
read and verified from the nested store, otherwise shown in full. The reviewer does see bytes.

### 5.3 Marks: what they cover and what green claims (changed: B2, B3, R13)

**A mark covers** one unit's fingerprint: its paths, kinds and modes, the SHA-256 of the old and
new bytes **as fetched and hashed by this client**, hunk base offsets; together with the base id
and its origin, and the wall time the bytes were fetched. The unit's snapshot (hunks as seen) is
stored with it so a later difference can be shown. Nothing in a mark comes from a server
statement except availability.

**Green claims:** every difference between base `B` and the bytes this client fetched at time
`t` carries a mark, and those bytes are the ones displayed.

**Green does not claim:**

| Not claimed | Why |
|---|---|
| That the machine's files equal those bytes now | A machine at level B can replay the old walk and old bytes for ever (attack B2, trace 1). Nothing the client computes can see that |
| That files "reported unchanged" are unchanged | They were not fetched. At level A the statement was true at walk time |
| That `B` is the right base, when its origin is `named on the machine` | The agent can point a ref at its own commit (trace 3) |
| That a waived tree holds anything in particular | A waiver names a path whose content was never read; it is replayable by construction (trace 2) |
| That whatever is later committed, pushed or deployed is what was reviewed | v1 has no commit or push through the editor, and a level-B machine pushes what it likes (trace 4). The claim reaches a third party only if they compare a tree id obtained from the client by another road. Signed attestations: owner question 2 |

**The view therefore never shows a bare 100%.** It shows, for example:
`reviewed 37/37 · bytes fetched 14:02 · base 3f2a…c1 (held since session start) · 1,204 files
reported unchanged by host · 1 tree waived, never read`, and with a `named on the machine` base
the base is flagged in the same line. Reloading fetches again; a changed byte drops the mark to
"changed since review" with the difference from the stored snapshot. That drop is **loud at
level A and absent at level B if the machine replays**; revision 1's "loud, not silent" is
withdrawn.

| Attack, remote mode | Result |
|---|---|
| Forge or erase a mark | Not possible: no message carries a mark (C13) |
| Corrupt or swap objects | Read fails; unreadable atom; never green |
| Two blobs with one SHA-1 id | `gitobj/sha1cd` makes a detected collision unreadable. Per the code's own doubt, the detection is "ported and cross-checked, not demonstrated" on a real collision file. Marks themselves use SHA-256 of bytes |
| Hide a changed file by stating the base's hash for it | The file is "reported unchanged" and counted as such; green does not cover it (above) |
| Replay an old tree; choose the base; repeat a waived manifest | Not detectable; this is exactly what green does not claim |
| Hostile names in rows (newline, bidi, zero-width, look-alikes) | Shown with visible escapes (R14) |

**Local mode: the honest limit (B3).** In local mode the client's state directory is on the code
machine under the uid the agent runs as. An agent can then add, delete or rewrite marks and the
object cache without touching the protocol at all. **This note claims no protection of marks in
local mode against a same-uid agent.** The options are an owner decision (question 1):

| Option | Gives | Costs |
|---|---|---|
| Sign the mark store with a key in the macOS keychain, readable only by the editor's signed binary | Forged or altered marks are detected | Deletion and rollback to an older signed store are not (a counter in the keychain narrows rollback); needs code signing; no equivalent for the same uid on Linux |
| Run agents as another user or in a container that cannot see the client's state directory | The remote-mode argument applies unchanged | Set-up burden on every user; the harness must support it |
| Accept "honest machine" locally | Nothing to build | Marks in local mode are a convenience, and the view should say `marks not protected on this machine` |

### 5.4 Language servers: deferred, with the constraints found

Not in v1 (R13: no mirror codec; ARCHITECTURE M5). Revision 1's choice (the server runs the LSP
client and holds a mirror of each open document; the editor speaks a narrow API) stands as the
direction, and returns together with the daemon. The attack's constraints on it, recorded so the
later design starts from them:

1. The buffer's codec (byte order mark, UTF-16) and change application must live in a package
   both sides import; the hash that checks a mirror is of the decoded text.
2. Edits a language server pushes back (`workspace/applyEdit` after `executeCommand`) are
   returned in the RES of the call that caused them, not as a NOTE.
3. On reconnect the server states the version it holds and the client sends `Net(that, head)`.
4. On link loss the server closes mirrors whose text equals the disk content at that moment.
5. A link epoch per session; frames of an older epoch are dropped (C18).
6. One file open in two sessions: one language server per session, or refuse.
7. Hover and completion markdown is rendered with no fetching and with link targets shown in
   full; `window/showDocument` to an external URI is shown, never followed.
8. Mirrors are capped by size.

## 6. The in-process transport

**Ruling (stands, R13): local mode runs the same encoded frames through the same session layer;
only the carrier differs.**

| | Codec only, one stat message | Bare echo round trip | Session skeleton round trip (priority writer, reader, handler goroutine, per-path lock, pending table) | Same with a real `lstat` | Direct `lstat` |
|---|---|---|---|---|---|
| p50 | 58 ns **measured**; 33 ns attacker-measured | 0.29 µs **measured** | 0.88 µs, 9 allocations, attacker-measured | 1.9 µs attacker-measured | 0.63 µs attacker-measured |

The price of the split is therefore about 1 µs per call and four goroutine hand-offs, not the
58 ns revision 1 quoted. It is still noise against a read plus SHA-256 (71 µs per 100 KiB,
**measured**), provided no operation is done one call per directory entry (§4.5).

What keeps one path one:

1. **The in-process carrier copies.** A frame is encoded bytes on both carriers; no payload is
   handed over by reference (revision 1's zero-copy is withdrawn: it would hide or create
   buffer-reuse bugs in one mode only). Cost: one copy, 73 µs per MiB (**measured**).
2. **The default test carrier has latency.** The in-process carrier used by tests runs on
   virtual time with a delay and a byte rate, so requests overlap, the bulk window fills and
   NOTEs arrive during reads in every ordinary test run, not only in remote use.
3. **Import rule, tested:** client packages import `link` and nothing under `server/`;
   `server/` imports neither `view` nor `text/buffer` nor `review/ledger`. Only `cmd/dt` wires
   a pair. There is no `Store` that bypasses the link, in tests either.
4. One conformance suite, run over the in-process carrier and over a child `dtserver` on pipes;
   a test cannot name its carrier. No `if local` in client code (grep test).
5. A pipe can block mid-frame and a channel cannot; the coalescing control queue (§2.3) is what
   makes that difference harmless, and the pipe run of the suite is what checks it.

## 7. Performance budget

Link figures (RTT 20 / 80 ms, 10 MiB/s) are assumptions. ssh adds roughly 30-40 bytes per packet
(**estimated**).

| Operation | Round trips | Bytes | Local | Remote, RTT 20 / 80 ms |
|---|---|---|---|---|
| Keystroke, selection, scroll, undo, find in buffer | **0** | 0 | Unchanged (buffer p50 2.6-5.8 µs, measured in buffer DECISIONS) | Same |
| Open a 23.5 KB file | 1 | ~60 up; content + ~120 down (**est.**) | Read + hash ≈ 20 µs + disk (**est.**) | ≈ 22 / 82 ms (**est.**) |
| Save 23.5 KB | 1 | Content + ~150 up; ~150 down (**est.**, note 10 `Result`) | Dominated by the full sync (ms; note 10 §4) | 1 RTT + sync |
| Save 100 MiB | 1 bulk | 100 MiB | ≈ 0.15 s copy and hash (**est.** from 690-817 MiB/s measured stop-and-wait in-machine) | ≈ 10-11 s at 10 MiB/s with `W` = rate × RTT (attacker-simulated 9.3-9.5 MiB/s). Revision 1's "10 s" with a fixed 256 KiB window was wrong at RTT 80 ms: about 34 s |
| Change NOTE for an open file | pushed | ~120 (**est.**) | Within the 1 s poll | + RTT/2, then one read |
| Liveness | PING/PONG per 2 s idle | ~14 each | n/a | Dead link seen in ≤ 6 s; a sleep at once |
| List one directory | 1 | Proportional to the directory | µs | 1 RTT |
| Quick-open query, 41k files | 1 | Query + top results | Index build 0.43 s once (**measured** walk), then a scan | 1 RTT + scan, per query |
| Load a review, 500 changed files | Many (§5.1) | ~20 MiB first time (**est.**) | Disk; `status` on a 200k-file case 5-8 s (review DECISIONS, measured there) | **Unknown.** Not estimated; see §5.1 |
| Interactive request during one bulk transfer, clean link | | | | RTT + ≤ 15 ms (attacker-simulated) |
| Same under 1% loss | | | | p50 47 ms, p99 127 ms at RTT 20; with the rate also loss-limited, 0.3-1.6 s (attacker-simulated). **This is the price of one TCP stream and is not fixed here** |

My in-machine bulk figure (690-817 MiB/s) grants one chunk per round trip; it measures copy and
hash, not the protocol over distance.

## 8. Security: channel and start-up

**ssh invocation.**
`ssh -T -a -x -o ClearAllForwardings=yes -o ControlMaster=no -o ControlPath=none
-o ServerAliveInterval=2 -o ServerAliveCountMax=3 host exec <path>/dtserver`.
No master is joined or created, so killing the child kills the connection (a persistent master
with a dead TCP connection would make every reconnect hang: attack W2). Not `BatchMode`:
host-key, password and key-touch prompts are shown by the client through `SSH_ASKPASS` with
`SSH_ASKPASS_REQUIRE=force`. An unknown host key is never accepted without the user.

**Install.**
1. A fixed POSIX `sh` probe prints, between two fixed sentinel lines (rc-file noise is skipped):
   `uname -sm`, and whether `~/.local/share/kaagaz/server/<build>/dtserver` is executable.
2. If absent, the client sends its own binary for that platform over the same ssh
   (`cat > tmp; chmod; mv`). The remote machine downloads nothing.
3. Handshake; `build` must be equal (§2.4).
4. Old server directories are deleted by **age of last use** (30 days), never because they are
   another client's version, so two machines of one user do not delete each other's server.

**Not fixed, stated:** the probe checks that the file exists, and the server reports its own
hash. An agent at level A that overwrites the binary is at level B and both checks still pass.
Reading the binary back to hash it on the client would cost its size on every connect and
proves only what was on disk at that moment. The design's answer is §1.2: nothing about review
depends on level A.

**Server state.** `~/.local/state/kaagaz/` (0700): the walk's stat cache and note 10's recovery
records. Not `$XDG_RUNTIME_DIR` (removed at logout), not inside a per-build directory. No
socket, lock file or pid file in v1.

**The server attacking the client (C15).** Fuzzed decoder; frames ≤ 1 MiB; bulk bounded by
credit the client granted; caches bounded (§5.1); no server string is used as a local path
(journals and caches are named by hashes), command or format; file names and all review text
show control, bidi, zero-width and look-alike characters as visible escapes (R14).

**Clocks.** No decision compares the two machines' clocks. The client compares its own two
clocks (§3.1). The server compares file times with its own clock in two places: the racy rule
(§4.3) and the stat cache's grace (review DECISIONS). A server clock that jumps makes more
looks racy (more hashing) or, set back, can make a racy file look settled for up to the jump;
the hash at the next save or review load is the backstop.

## 9. Invariants

"Δ" marks an invariant changed after attack 1; the attack's verdict is in brackets.

| # | Δ | Invariant | Checked by |
|---|---|---|---|
| C1 | | No code on the input-to-paint path waits on the link; journal writes and hashing are off the paint goroutine | A carrier that never answers: typing, undo, scroll benchmarks unchanged |
| C2 | Δ | The server holds no session state in v1. Its only durable state is the stat cache (a hint) and note 10's records and leftovers, which are disk state reported by any later answer [exception W3: resolved by note 10] | Every fault test restarts the server at the cut; there is no other kind of reconnect |
| C3 | Δ | Each request has exactly one outcome at the client: RES or `ErrLinkLost`. A link is alive only while PONGs answer own PINGs, so a one-way stall ends in `ErrLinkLost` within the timeout | Session-layer model test with one direction stalled |
| C4 | | No unconditional mutation exists | Message table; note 10 S6 |
| C5 | Δ | **Narrowed.** For a content write: looking and then sending, any number of times over any cuts, leaves the file as one application would, except ABA and its late-frame variant (§3.2). Create, delete, rename and commit are never repeated without the user | Simulation oracle; the fixture is §3.4 |
| C6 | Δ | Content appears under a name only as note 10 S2 / S2b state; the server checks received bytes against `new` before the commit point. This note adds no exception of its own | Note 10's crash table |
| C7 | Δ | The client uses no content it has not hashed and matched. **For plain file reads this detects accidents, not a lying server; only review bytes are bound to a mark** | Lying-server tests for the review path; bit-flip tests for the rest |
| C8 | Δ | Within the liveness timeout of a link death, and within one tick or input event after a sleep, every view of server state is marked stale and labelled with the wall time of the last frame | UI model test with virtual monotonic and wall clocks, including a 15 h gap |
| C9 | Δ | **Rewritten.** The document's file state is a function of `(seen, disk, K, U, pending)`. A disk content in `K` never changes the buffer. An automatic merge happens only with `U` empty and a pinned base. Dropping, duplicating or reordering NOTEs, followed by one fresh subscribe answer, gives the same end state | The attack's four B1 cases as tests; random NOTE mangling against a model |
| C10 | Δ | **Reworded.** While connected, a change to a subscribed file's content, directly or through a link, is reported within 2 poll periods + RTT, with kernel events disabled, unless the writer can set ctime. Every look within 2 s of a file time hashes | Server test with the watcher silent: symlink target rewrite; same-size rewrite with times restored; a fake `sys` whose clock ticks coarsely |
| C11 | Δ | No queue grows with outage length or event count: one pending NOTE per subject, one pending save, a few known revisions, one bulk transfer, a journal whose growth follows the edits | Heap bound test |
| C12 | Δ | No decision compares clocks **across machines**. Each machine may compare its own clocks: client wall vs monotonic (sleep); server file times vs its own clock (racy rule, stat cache) | Simulation with skew and steps on each side |
| C13 | Δ | No protocol message carries a mark. **Remote mode:** a mark cannot be forged or erased from the code machine. **Local mode: no such claim** (§5.3) | Message table; import rule |
| C14 | Δ | The partition and coverage are computed by the client from objects it verified and file bytes it hashed. Green claims exactly §5.3's sentence, and the base's origin and the fetch time are part of what is shown | `review/changeset` adversary tests behind a hostile supplier; view test that no rendering of full coverage omits origin and time |
| C15 | Δ | Nothing from the server is executed, used as a local path, or allowed to consume memory or disk beyond stated bounds (frame, credit, cache budget, object limits) | Decoder fuzzing; a hostile supplier with ten million entries and a 10 GiB object |
| C16 | Δ | Client and server meet only at `link`; both carriers carry encoded, copied frames | Import test; two-carrier conformance |
| C17 | Δ | A session exists only between a client and a server whose executable hashes to the client's carried binary, as the server states it (true at level A) | Handshake test |
| C18 | | Deferred with the mirror (§5.4, items 3 and 5) | |
| C19 | new | "Already" is answered only when the name holds exactly the requested content; no other operation has an "already" | Server test over every operation |
| C20 | new | The server never resolves a ref or revision name; a base id's origin travels with every mark and every rendering of coverage | No such message exists; view test |

## 10. Test plan

**Fault carrier.** The in-process carrier with virtual time, delay and rate (always on), plus a
script: cut after byte k in either direction; stall one direction; let the old server process
keep draining after the cut (late frames); start the new one before or after the old one ends.

**Crash points** are note 10's (its §2.6 table); this note's tests replay each request after
each of them through the link.

**Deterministic simulation.** One seed drives a client model (edits, saves, save-agains), a
second writer on disk, the fault carrier, both machines' clocks (monotonic and wall
separately, with sleeps and steps), and the real client and server over a temp directory or
note 10's fake `sys`. Oracle:

- The buffer never contains text that neither the user typed nor an external change with a
  certain base supplied. Concretely the attack's B1 table must give: own write comes back →
  buffer unchanged; own write then agent append → asked, no duplicate line.
- Each file's content is its initial content, a content some `Replace` named as `new` whose
  request reached a server, or the other writer's. Never a mixture (replace and create modes).
- No "saved at H" is shown unless the file held H at a commit point or at a look.
- Create is never applied twice without a user action between; delete, rename never repeat.
- C3, C8, C9, C11 as model equalities; convergence of every `disk` to the real hash in bounded
  virtual time after faults stop.

**Exhaustive small cases.** Each row of §3.4 × a cut at every byte of request and response ×
{no other writer, other writer before, other writer after the commit point} × {old process
drains late, does not}.

**Mutation run** as `review/mutate`: remove in turn the `K` lookup, the `U`-empty condition,
the hash on receipt, the pre-commit hash, the `gen` compare, the racy rule, the link-target
stat, the PONG requirement, the wall-clock compare; each must fail a test.

**Hostile supplier** for C7, C14, C15: wrong bytes, valid objects for other ids, oversize
lengths, a walk that states base hashes for changed files (must show up in the "reported
unchanged" count and nowhere as reviewed), ten million entries, hostile names.

**Real carriers.** The suite over a child process on pipes in CI. Real ssh to a near and a far
host, by hand, to replace §7's assumptions and to measure §5.1's object reads.

**Not covered:** real network stacks under partial failure; Linux and its timestamp
granularity (the racy rule is tested against a fake clock only); file systems simulated only
through note 10's `sys` (R10 forbids mounting images here).

## 11. Build order

| # | Step | Check |
|---|---|---|
| 1 | `link/wire`: frames (reuse `wire`'s layer; JSON bodies, DATA raw), message table as data | Round-trip and decoder fuzzing; §7 byte counts confirmed or corrected |
| 2 | `link`: handshake, requests, NOTE, cancel, PING/PONG, the writer with coalescing control queue, one bulk transfer with the link-wide window; in-process carrier with virtual time | C3 model test; §6 round trip re-measured on real code |
| 3 | Fault carrier and simulation skeleton over an echo server | A planted double outcome is found |
| 4 | Server file service = note 10's `Local` behind the link (after note 10 survives its attack and is built); subscribe with target stat and racy rule | Note 10's tables through the link; C10 tests |
| 5 | Client document state `(seen, disk, K, U, pending)`; the view's `Store` is the link client; two-clock staleness | The attack's B1 cases; §3.4 exhaustively; C1 benchmark; C8 with a 15 h sleep |
| 6 | `cmd/dtserver` on stdio; child-process run of the suite | Two-carrier conformance |
| 7 | ssh carrier: options, askpass, sentinels, install by upload, build hash | By hand against a real host; §7 remote numbers measured |
| 8 | Recovery journal | Kill the client at random points while cut; at most 1 s of typing lost |
| 9 | `list`, `names`; resumable reads | 41k-file repository; a cut every 100 MiB of a 1 GiB read |
| 10 | Supplier over the link (`store.list/read/size`, client block and object caches); working-side interface in `review/changeset` with the batched `walk` | Adversary and generated-repository tests behind a hostile supplier; **object-read round trips measured** (§5.1) |
| 11 | Mark store with base origin and fetch time; the coverage line of §5.3 | §5.3 attack table as tests |
| 12 | Pure-rebase seam in `text/buffer`; exact second external change (§4.4) | Identity-oracle comparison; ships only if it never merges where the oracle conflicts |
| later | Daemon, language-server mirror (§5.4), git writes, delete and rename with §3.2's rules, name mirror, delta save | |

## 12. Open questions

### Only Piyush can answer (most shaping first)

1. **Marks in local mode.** With the agent running as you on the same machine, no file layout
   keeps marks out of its reach. Choose: keychain-signed mark store (detects forgery, not
   deletion; macOS only), agents under another user or in a container, or accept an
   honest-machine bar locally with the view saying so. Until you rule, the note claims nothing.
2. **Who else must be able to rely on a review?** Today green is a statement to you, in this
   window. If another person, a merge gate, or another machine of yours must rely on it, marks need
   signatures, a key identity, and a check at the point of merge; and "reviewed" should then
   mean a commit, not a working tree.
3. **Where is the code, and what reaches it?** Plain `ssh` from the laptop, or only a channel
   the harness provides? This note assumes ssh.
4. **Where does a trustworthy base come from?** The harness recording the commit id at session
   start (and handing it to the editor, not to the machine) makes every base `held`. Without
   it, most bases will be `named on the machine` and flagged.
5. **How long is "disconnected" a first-class state?** Minutes of dropped ssh and a night's
   sleep (this note), or hours of offline work on remote code (then files not open must be
   cached and the pending save grows into sync).

### Ruled here (overrule freely)

| Ruling | Given up |
|---|---|
| ssh stdio, one stream, one link-wide bulk window; no daemon, no second ssh in v1 | Warm state across drops; isolation of bulk from interactive under loss |
| Own binary frames; serialise locally too, with a copying carrier | About 1 µs per call |
| No server session state; no replay; no memo | Cheaper reconnects |
| Look, then act; "already" only for content writes; create, delete, rename, commit ask | Fully automatic recovery of a lost create |
| Known revisions never forgotten; merge only from a certain base; otherwise ask | Automatic merging of a second agent write onto unsaved edits (until step 12) |
| Poll the target every 1 s with a 2 s racy rule; events force a hash | A hash per second for files being written |
| Sleep is a disconnect; staleness shown as wall time of the last frame | |
| The client builds the ledger over a byte supplier; the server has no git code | More round trips for object reads (unmeasured) |
| Files "reported unchanged" are counted and not fetched | A full fetch would cost the whole tree on every load |
| Waivers name paths, are shown as "never read", are never green | Waivers that lapse on change (no trustworthy digest exists to bind them to) |
| Build id is the binary's hash; delete servers by age | |
| No arbitrary remote command execution | Formatters and tests through the editor's channel |

### Unproven or weak, in my own judgment

1. **Object reads over the link** (§5.1): the cost of `gitobj` doing dependent ranged reads at
   80 ms RTT is unmeasured and may force an object-level supplier.
2. **One TCP stream under loss** (§7): simulated by the attacker, measured by nobody, not fixed.
3. **Level B** (§5.3): green is weaker than a reader of "reviewed" will assume; the wording of
   the coverage line carries the whole burden and has not been tried on a person.
4. **The second agent write onto unsaved edits asks** (§4.4): correct, and a usability cost at
   the centre of goal 1 until build step 12 is proven.
5. ABA and its late-frame variant (§3.2). No fencing of an old server process exists in v1.
6. The racy rule rests on documented Linux timestamp behaviour that nobody here ran; 2 s is a
   guess that covers known tick sizes with a wide margin.
7. `sha1cd` has not seen a real collision block (the code's own doubt).
8. Liveness thresholds (2 s, 6 s, 5 s sleep margin) and the cache budget are guesses.
9. Notes 09 and 10 disagree on the name of the document state (`inflight` vs `K`, `U`) until
   note 10 is updated.

## Sources

The first attack (findings, simulation and measurements quoted with attribution; not published); `RULINGS.md`
R5, R8, R9, R12, R13, R14; `10-save.md`; `review/DECISIONS.md` ("bytes in, no git"),
`review/gitobj`. Read in `refs/` for revision 1 (learned from, nothing copied; Zed is GPL-3.0):
Zed `crates/remote`, `remote_server`, `proto`; VS Code `ipc.net.ts` (`PersistentProtocol`),
`platform/files`; `golang_tools` `internal/jsonrpc2_v2`, gopls `lsprpc`. From memory: mosh's
state synchronisation, OpenSSH options and `SSH_ASKPASS`, HTTP/2 flow control.

## 2026-11-20: both halves are libraries that take a transport

Recorded by the control-channel builder (package `wire`, `wire/DECISIONS.md`). The host harness
is itself client and server (UI client local, server where the code and agents are). So neither
half of the editor owns a connection: the editor client (views, buffers, marks) embeds in the
harness client, the editor server (files, change events, ledger inputs) embeds in the harness
server, and the editor protocol is frames over a byte stream the host supplies (the harness
multiplexes it over its own connection). This revises §2.1 for the embedded case: the system
`ssh` child is our carrier only when `dt` runs standalone; inside the harness the harness's
stream is the carrier. We provide in-process and Unix-socket transports for standalone `dt` and
tests. The first piece built this way is the control channel (Show, Resolve, Subscribe; note
11 §4): `wire.Serve(ctx, rw, editor)` / `wire.NewClient(ctx, rw)`, note 09's frame layout and
kind numbers, JSON bodies, a version in HELLO rather than a build hash. A `dt open` typed in a
remote terminal will reach a socket of the server half on that machine and be forwarded to the
client half over the same stream (a relay = Client on one side, Serve on the other; not built).
The file protocol of this note is not built yet; when it is, it takes a stream the same way.

## 2026-11-20: second attack, in the light of the harness facts

By Claude (adversarial reviewer, second reading). Read against: the section above, `wire/`
(all files), `cmd/miniharness`, R1, R5, R13, R22, R25, R26, note 11 §4, note 13 §6-8.

**Summary.**
1. The note has no name for "which worktree on which machine". With one harness connection and
   many sessions, §4.4 row 3 and the journal can move text between sessions or lose the only copy.
2. §4.4 row 2 is wrong after a row 3 merge: `git checkout` there and back leaves the other
   branch's text in a tab, and Save writes it.
3. §2.4 (build hash), §3.1 (kill and restart the carrier) and §8 cannot work on a host's stream.
   The note needs a transport contract; it has one sentence.
4. `wire` as built breaks C3: a call on a stalled stream ignores its deadline (probe run).
5. R25 and R22 reprice §5.1: the client-side object reader over the link is a hostile-server
   defence and is the note's largest unknown cost.
6. About a quarter of the note is standalone-ssh detail or hostile-agent tables. List at the end.

Code claims are marked **read** (file opened) or **inferred**. `go vet ./wire/...` is clean.
`go test ./wire/...`: `TestImportRules` fails on this branch (`spikes/embed/*.go` import Fyne);
all other tests pass. Not caused by anything here; reported so it is not lost.

### Findings, worst first

**F1. No workspace identity on the stream. Data loss.**
§2.4: "There is no session id". HELLO_OK carries `build, incarnation, limits, caps` and nothing
that says which root, worktree or machine answers. `wire` is the same: `hello{V, Peer}`
(**read** `wire/conn.go:41-44`); `wire.Ref` has no workspace although note 11 §4.2's has
(**read** `wire/wire.go:48-56`); `ui.Control` has one root (**read** `ui/control.go:317`).
Three failing cases:
- *Same path, two sessions.* Sessions A and B run in containers that both mount the worktree at
  `/work`. The harness reattaches A's editor stream to B's server half after a reconnect (its
  bug, or a session picker race). A's tab `/work/main.go` subscribes; `disk ∉ K`, `U` empty, base
  pinned: row 3 merges B's file into A's buffer as an "external change". The next save writes
  A's edits into B's worktree.
- *Machine replaced.* Tab loaded at T5 (agent's unpushed work), user typed `u`. The machine is
  reclaimed; the harness recreates the worktree from the last push (R25: "work can be lost back
  to the last commit and push"). Disk is T3. Row 3 rebases `diff(T5→T3)` into the buffer. The
  buffer was the last copy of T3→T5; it is now gone from view without a question.
- *Journal.* §3.5 names journals "by a hash of (host, path) only". The client does not know the
  host (the harness does), and `/work/main.go` is the same key for A and B. A's journal is
  "offered directly" in B when the file hashes to its `seen` (same base commit).
Change: HELLO_OK carries `workspace{id (host-assigned, stable for the session), machine (random,
stored beside the worktree's git dir at creation), root}`. One stream = one workspace; frames
carry none. The client keys journals, caches and marks by `workspace.id`. If `machine` differs
from the last one seen for that id, no document takes row 1 or row 3: every open document asks,
with the line `worktree was recreated; your copy may be newer`. The control channel: a relay
stamps the workspace at HELLO (it knows its own root); `Origin.Session` stays a claim.

**F2. Row 2 after row 3 keeps text the disk no longer has. Data loss on the next save.**
§4.4 row 2: "The buffer is not touched." C9 makes it an invariant.
Scenario, no fault needed: tab clean at T0 (`K = {T0}`). The agent runs `git checkout other`;
disk T1 ∉ K; row 3 applies; buffer = T1, clean. The agent runs `git checkout -`; disk T0 ∈ K;
row 2 sets `seen := T0` and leaves the buffer at T1. A tab nobody typed in now shows
"modified" and holds the other branch's file; Save sends `Replace(expect T0, new T1)` and it
succeeds. With unsaved edits the same happens and is harder to see. Stash-and-pop, rebase and
bisect do this to every open file. (**inferred** from the note; nothing is built.)
Change: `K` entries carry the revision; row 2 applies only if no `Actor: Disk` change was
applied after `K[disk]`, or the entry is one of the client's own writes (the lost-reply case it
was made for). Otherwise fall through to rows 3 and 4. Add the sequence to §10's oracle: "a
clean tab equals the disk after any series of external changes".

**F3. The handshake cannot succeed embedded, and nothing is negotiated. Wasted work.**
§2.4: "`build` = SHA-256 of the server binary... the client installs and retries."
Embedded, the server half is linked into the harness server; its executable hash is the
harness's. The harness client carries no `dtserver`. Every HELLO ends `wrong-build`, and the
client cannot install anything. Harness UI and remote server images are also deployed at
different times, so unequal builds are the normal state. `wire` chose a version number, but by
strict equality (**read** `wire/conn.go:138`): one bump refuses every older harness server and
every `dt` left in a long-lived remote shell.
Change: code wins on the idea, neither on the rule. HELLO carries `{min, max}` protocol version
and `limits`; the lower `max` is spoken; unknown ops answer `unsupported` (wire does, **read**
`wire/server.go:266`). The build hash stays only as the standalone installer's check (§8), out
of the handshake. Delete C17.

**F4. Reconnect has no owner. Unsaved work can wait for ever, or two layers fight.**
§3.1: "the client kills the carrier and starts a new one with back-off... 10 s for ever".
The client cannot kill or start a host's stream. `NewClient(ctx, rw)` takes one stream and ends
with it (**read** `wire/client.go:30`); the reconnect loop lives in the host (**read**
`cmd/miniharness/main.go:135-167`). For the file protocol the client's state (`K`, `U`,
pending) must outlive the stream, and the note says nowhere how a second stream reaches it.
- *Neither retries:* the harness waits for the editor to reopen (standalone habit); the editor
  waits for a stream. Strip says `reconnecting` for ever; pending saves never go.
- *Both retry:* the harness resumes its connection after 20 s with its own replay; the editor
  declared death at 6 s and closed. The harness replays buffered bytes into a closed substream.
- *Gone for good:* the machine is reclaimed. The client cannot tell that from a drop, and
  retries for ever while dirty buffers have nowhere to go.
Change: the transport is a dialer, not a stream: `Open(ctx) (io.ReadWriteCloser, error)`, where
the error is transient or `ErrGone`. The library owns the session object and calls `Open`; the
host owns how. The host must not replay bytes into a new stream (the protocol resubscribes).
On `ErrGone` every dirty document and pending save offers "save a copy here" from the journal.
The same for the client half's three end causes; the strip should name the one it knows:

| What died | Who knows | In-doubt writes | Unsaved text | Comment batch |
|---|---|---|---|---|
| Harness connection | Harness; client sees end or stall | Server half lives, finishes them; look settles | Safe in buffer | Harness route: host must not auto-retry `Send` (R1); else uncertain plus a manual Retry sends twice |
| Editor server half (panic) | Nobody, unless recovered | Lost or done; look settles | Safe | Unaffected |
| Worktree machine | Harness only | Never settle | Buffer and journal only; see F1 | Held; session may be gone |

`wire` recovers handler panics (**read** `wire/server.go:161-164`); §2.3 must demand the same of
the file server: no panic of ours may take down a harness server that hosts every session.

**F5. `wire` breaks C3: a stalled stream hangs calls past their deadline. Wrong claim shown.**
C3: "Each request has exactly one outcome at the client".
`Client.call` writes the REQ under the link's write lock before it looks at `ctx`, and writes
CANCEL under the same lock after `ctx` ends (**read** `wire/client.go:172,195`). Probe (run,
then removed): peer completes the handshake and stops reading; `Resolve` with a 200 ms deadline
had not returned after 3 s. Behind a harness multiplexer that is busy with terminal output,
`dt open` passes its 15 s limit and the window's send waits. The client reader also writes
CANCEL itself on a full queue (**read** `client.go:123-125`), so one blocked write stops reads.
Change: the note wins. Give `wire` §2.3's writer (one goroutine, bounded queue, never called
from the reader), and on a write that outlives the caller's deadline close the stream. Add the
note's stalled-direction test to `wire_test.go`. Also: no PING exists in `wire` (**read**
`wire/frame.go:19-34`), so a silent stall is seen only by the 30 s `HandOverWait`.

**F6. The transport contract is one sentence. A host can break five things it does not name.**
§2.1: "assumes a reliable, ordered byte stream that may end at any byte".
Missing, each with its failure:
- *Close must unblock Read and Write.* Otherwise F5 has no fix and §3.1's "kill" is a no-op.
- *No message boundaries.* A host that carries messages (a websocket to a phone) must re-chunk;
  `ReadFrame` assumes bytes (**read** `wire/frame.go:76-106`).
- *Back-pressure, not buffering without bound; no drop, no reorder.* A host that buffers hides
  stalls: PONGs sit in its queue and liveness lies.
- *Separate substream per protocol.* Control requests travel from the code machine to the
  window (`dt open` relayed); file requests travel the other way. On one stream C15 ("Requests
  come only from the client") is false. Distinct magics (`dt9`, `dtw`; **read**
  `wire/frame.go:13`) already catch a cross-wired stream: keep them, say so.
- *Noise.* §2.3 "discards up to 64 KiB until it reads it" is for ssh rc files. On a host stream
  it hides a mis-routed substream. Strict first bytes there, as `wire` does (**read**
  `frame.go:114-124`); skipping only in the ssh carrier.
- *Limits.* `MaxFrame` is set per end with no exchange (**read** `wire/conn.go:15-16`); two ends
  that differ end in GOAWAY and a closed stream, with every subscription, for one large `Show`.
  Put `limits` in HELLO (F3).
Change: add a §2.1a "what the host must supply" with these six lines and a conformance carrier
that violates each in turn.

**F7. Liveness and the bulk window measure the harness's traffic, not the link. Wasted work.**
§3.1: "Dead = no PONG to an own PING for 6 s". §2.3: "`W` = measured throughput × measured RTT".
The harness streams agent output on the same connection. Head-of-line blocking behind a 50 MiB
log burst delays a PONG past 6 s: the editor declares death, every sent `Replace` goes in
doubt, every pane dims, every file is hashed again, while the link is healthy. `W` is computed
from throughput the other tenant took, under a multiplexer window the note cannot see (the
first attack showed a fixed 256 KiB window caps a far link at 2.9 MiB/s).
Change: embedded, death is the stream's end or the host's word (F4); PING is kept for RTT and
the staleness label only, and a missed PONG dims panes without putting writes in doubt. Ask the
host for a second substream for bulk: the reason §2.1 rejected two ssh processes (a second
authentication) does not exist on a multiplexer. Measure before keeping `W`.

**F8. §5.1's object reads over the link are priced for a hostile server. Wasted work.**
§1.1: "the server is a byte supplier". §7: "Load a review, 500 changed files... **Unknown.**"
R22 made the truth a difference of two content manifests; R25 made the default base "the commit
the session's worktree was created from, supplied by the harness" and stopped hostile rounds.
The section above already says the server half supplies "ledger inputs". Yet §5.1 still has
the client search packs by ranged reads at 80 ms a round trip, with a 2 GiB cache. A careless
case breaks it too: the agent commits, git repacks, the pack the client was reading by name is
deleted, and good objects become "unreadable atoms" until reload (**inferred**).
Change: default path: the server half builds both manifests with the same toolkit-free code
and sends the difference; the client fetches and hashes only changed files (it already does,
§5.2 step 4) and holds the marks. The coverage line says `base read by host`. The
client-verified supplier stays as the tested source-A path, not the default. This replaces
build step 10 and removes the note's largest unmeasured cost. Needs a ruling (it reverses R5's
escalated line for the default case only).

**F9. The import rule blocks a reader with no workspace. Wasted work.**
§6: "`server/` imports neither `view` nor `text/buffer` nor `review/ledger`".
Note 13 §8: the phone has no workspace, and the machine with the worktree must pack tours when
the laptop is shut ("it fits `dtserver`, note 09"). A change tour needs the ledger (13 §5.4).
The rule forbids the server half from importing it, so the packer cannot live there.
Change: the rule becomes "no toolkit, no `view`, no `ui`" for the server half; `review/*` and
the resolver are allowed. F8 needs the same. Nothing else in the note stops a client that
speaks only the control channel, once F3 removes the build hash.

**F10. The journal is written only when the link is down. Data loss.**
§3.5: "While a document is dirty and the link is down, or a save is pending or in doubt".
Scenario: the remote disk fills (many worktrees, build caches). Save is refused with the link
up; nothing is pending or in doubt; no journal. The user closes the laptop, the machine is
reclaimed overnight (F4). The text existed only in the window. Same for a typed error the note
never lists (`no-space`, `read-only`, `permission`: §3.2 has `ErrChanged`, `ErrTorn`,
`cancelled` only).
Change: journal every dirty document, link or no link. The rule gets shorter. Add the three
errors to §3.2 with their tab wording.

**F11. `disk = absent` has no row. Wrong claim shown, possibly data loss.**
§4.4 lists `disk` as an identity "(hash or absent)" and then gives four rows that assume bytes.
Scenario: the agent checks out a branch without the file, or removes and recreates the
worktree. Absent ∉ K, `U` empty: row 3 reads a file that is not there, or a builder decides
that the external change is "delete everything" and rebases that into a buffer with unsaved
edits. Change: absent never merges. The tab keeps its text, says `deleted on disk`, and Save is
§3.2's create (asks). Applies to an open file whose kind changed, too.

**F12. Two body encodings, and the hand-rolled one buys nothing now. Wasted work.**
§2.2: "codecs by hand, one table-driven fuzz test".
`wire` uses a JSON envelope `{op, args}` (**read** `wire/conn.go:46-54`) and admits the doubt
(DECISIONS, last section). §2.2's case against JSON was base64 for bytes and 1 µs a message;
against a 20-80 ms round trip and a 71 µs hash that is noise, and R25 removes the fuzzing
argument's urgency (bounds stay). Change: code wins. One frame layer (`wire`'s, with the kind
table made a parameter: `Kind.known()` is fixed today, **read** `wire/frame.go:28-34`), JSON
for REQ/RES/NOTE, raw bytes only in DATA frames, content always as DATA. Delete §2.2's codec
and build step 1's "field codec". Re-measure the 200k-entry walk before agreeing.
Related, smaller: `Batch.Key` is random per hand-over attempt (**read** `wire/hub.go:200`), not
`Prompt.Key`, the batch id (**read** `agentport/port.go:59-61`). A harness could refuse a
duplicate after a manual Retry (R1's reason was that ACP cannot); it cannot with this key.

### What survives

- Look, then act (§3.2, §4.4 rows 1 and 4). Tried: harness link lost mid-`Replace`, server half
  alive; machine replaced with `U` non-empty. Both end in "settled" or "ask".
- "Already" only for a content write (C19). Embedding changes nothing.
- NOTEs as state, resubscribe as the only recovery (§3.3). A host that drops a stream costs one
  message per open file.
- Agent kills the server (`pkill dtserver`, standalone): a drop like any other. Embedded it
  kills the harness server, which is the harness's to survive.
- Clock skew (C12): no cross-machine comparison found. The harness adds none.
- Late frames get better embedded: one process, so §2.3's per-path lock can be process-wide
  and "two server processes share no lock" stops being the common case. Say so in (b).
- Two agents in one worktree: note 10's conditional replace; the editor adds no new hazard.
- Marks on the client (C13) and "green claims" (§5.3): right under R25 as well; only the
  wording of the default base changes (F8).
- `wire`'s events-are-state with overflow-then-resubscribe matches §3.3 and C11.

### Delete from this note

- §8 "ssh invocation" and "Install", §2.1's table, §3.1's server exit ("stdin ends... the
  process exits"), W2/W4 rows: move to one short "standalone ssh carrier" appendix. Embedded,
  none applies.
- §2.4 `build` and C17 (F3). `incarnation` and NOTE `gen`: on one ordered stream with a
  coalescing writer they order nothing the stream does not; EVENT's id is the subscribe request
  (**read** `wire/frame.go:24`). C9 already tolerates reordering.
- §2.2 hand codec and its numbers (F12).
- §1.2 level A / level B and §5.3's attack table and local-mode options table: one paragraph
  citing R25 ("honest machine by default; source A is the hostile-proof path, tested, not
  default"). Owner question 1 is answered by R25; question 3 by the harness facts; question 4
  by R25's default base.
- §5.1's cache budget and pack-index detail if F8 is accepted.
- C2's "there is no other kind of reconnect": false embedded (same process, new stream).
  Restate as "the client never depends on server state".
- "No daemon in v1" (§0, §2.1, §12): the harness server is one. Keep only "the client must not
  need it".

### Not checked

- A real host harness: its multiplexer, whether it resumes or replaces streams, how it names
  sessions and machines. F1, F4, F6, F7 assume a generic one; `cmd/miniharness` is a local rig.
- Note 10 and `text/buffer`: whether row 3's reader or the log already blocks F2 or F11.
- `wire/hub.go` and `agentport/textsink` beyond `HandOver`; `ui/control.go` beyond `resolve`.
- F5's mutual-block case (both ends blocked in write) is **inferred**, not reproduced.
- No number here is measured. JSON cost on a large walk (F12) and review load under F8 need it.

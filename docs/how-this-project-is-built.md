# How this project is built

kaagaz is built by a team of AI agents (using Claude and Gemini) directed by one human maintainer. The maintainer sets intent, tries the editor in daily work, and decides design trade-offs. Agents write the design notes, code, tests, and reviews.

## Roles

Work splits across four roles so no single agent writes, checks, and merges its own work:

- **Lead session:** talks directly to the maintainer, records design rulings, tracks overall state, and pushes landed work.
  Code comments and test skips call it "the front" and cite "the manager's ruling"; both mean a decision recorded by these roles.
- **Managers:** each owns one stream of work (for example, review, embedding, or saving). A manager writes briefs, dispatches builders and reviewers, checks hand-backs, and lands finished branches.
- **Builders:** implement one scoped job in their own git worktree, run package tests, and commit their changes on their branch.
- **Reviewers:** separate agents that attack a finished branch before it lands. Cross-family review (Claude reviewing Gemini or vice versa) is used when available, especially on saving, closing, concurrency, and file-path handling.

## The review rule

A reviewer never sees the builder's reasoning or design write-up. It receives the promise the change is supposed to hold, the branch diff, and a list of neighbouring areas to probe.

Reviewers do not edit production code. They add failing tests only, in new `*_test.go` files prefixed `zz_` (the rest of the prefix names the review round). Those tests go back to the builder, who fixes the underlying cause rather than weakening the tests. Existing tests must pass unedited; if a test must be changed or skipped, the builder must name it on the first line of its report along with the promise it guarded, and the manager checks reviewer files with `cmp`.

## Landing under one lock

Finished branches merge onto the working branch through `scripts/land`. Under one machine-wide lock (`/tmp/kaagaz-check.lock`), `scripts/land` rebases the branch onto the latest tip, runs `scripts/check fast` across all five Go modules (`go test -short`, a serial pass for wall-clock tests, `go vet`, `gofmt -l`, and repo scans), and fast-forwards only on a clean pass. Holding the lock from rebase through fast-forward ensures only one writer lands at a time and no two full checks overlap.

## Rulings as numbered decisions

Design choices that a later reader or agent might dispute are written as numbered rulings (`R1`, `R2`, ...) in [notes/RULINGS.md](../notes/RULINGS.md). Each entry states the decision, the reason, and the rejected options. `scripts/rulings gen` builds [notes/RULINGS-IN-FORCE.md](../notes/RULINGS-IN-FORCE.md) from the headings, and `scripts/rulings check` fails if the generated index is stale or a replacement link is broken. Code comments cite `R<n>` directly so subtle invariants trace back to the ruling that demanded them. Package-level `DECISIONS.md` files hold local invariants that are not obvious from the code.

## What went wrong, and what changed

Most of the working rules came from real failures during parallel agent runs:

- **Shared `git stash` popped by another agent.** Git's stash stack is shared across all worktrees of a repository. One agent popped another agent's stash entry. `git stash` (push, pop, and apply) is now banned; agents commit work in progress on their own branch instead.
- **Pattern kills hit another agent's run.** During a fix round, an agent ran `pkill -f` to stop a helper and killed another agent's live process on the same machine. `pkill` and `killall` are now banned; agents record the PID of every process they start and kill only by that PID.
- **The Go build cache grew to 157 GB.** Each worktree's distinct path duplicated compiled artifacts (~370 MB per worktree without `-trimpath`), and private build caches compounded the growth until the disk nearly filled. Private `GOCACHE` overrides are now banned, `GOFLAGS=-trimpath` is exported on every check and land so worktrees share cache entries, and `scripts/land` trims old cache entries above a cap after each landing.
- **Builders' green reports missed real bugs.** Early builders reported passing tests while missing interactions with neighbouring state. An audit of 44 reviewer-proved bugs showed that builders tested mostly the happy path they wrote and were not given the attack cases reviewers received. "Done" is now tracked by level (built, verified by the builder, independently reviewed), independent review is mandatory before landing, and builder briefs include the promise, neighbouring state, and the attack list up front.
- **Parallel checks caused timing flakes and lost merge races.** When several managers ran full checks and merges at once, machine load broke wall-clock tests and managers repeatedly lost races to move the branch tip (two managers each lost three races in one day). A later check also caught that agent harnesses with different `TMPDIR` values could bypass a `TMPDIR`-based lock. Checks and lands now share one fixed lock path (`/tmp/kaagaz-check.lock`), and wall-clock tests run alone in a serial phase (`scripts/check.serial`).

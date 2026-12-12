# 20. Statements tied to code: notes, tours and what agents tell us

Status: discussion record and research digest, 2026-11-26 (a Claude lead session with Piyush, on
branch `front-docs`). Nothing is built. No ruling has been made from this. The experiments that
follow from it are in a separate experiments file.

Level of done for the research: four plus four research agents searched the web and reported
back. Most numbers come from paper abstracts and vendor pages. **I did not check any number
against the full paper.** Where an agent only saw a search snippet, the item is marked
"snippet". Treat every figure as "reported", and re-read the source before relying on one.

**What in this note is whose, so later sessions know what to tweak.**

| Kind | Where | How far to trust it |
|---|---|---|
| Piyush's words | Section 1, and items marked (Piyush) in section 3 | As said |
| What the notes and code contain | Section 2, and repo facts in sections 3 and 7 | Checked by the lead on 2026-11-26 |
| Research findings | Sections 4 to 7 | Reported by research agents; not verified; "snippet" is weaker still |
| The lead's opinion | Items marked (lead) in section 3; every "recommendation" | GUESS: argued, not tested |
| The lead's synthesis | The three-kinds table in section 3 item 6; all of section 8; section 9 | GUESS: my reading of the research |

Lines that are a guess with nothing behind them but judgement start with `GUESS:`, the same
mark the experiments file uses, so `grep -rn GUESS notes/` finds them across both.

## 0. One screen

- **The why (Piyush).** The editor is the means. The product is doing more productive work with
  less human attention and cost. Section 1 has his words.
- **The observation.** An agent's explanation of data flow, a tour stop, a review item and a
  line in `notes/` are the same kind of thing: a statement about a place in the code. A person
  looks at it, a machine can re-check it, and a later agent relies on it.
- **The problem.** These statements go stale without anyone noticing. Research says agents
  follow a stale note over the code about nine times in ten, and rarely check by themselves.
- **The idea.** One shared piece: a citation that names a symbol (not a line), can be opened as
  code, and carries a fingerprint of the symbol's body so it can later say "changed since".
  Piyush's version of this: make it a superset of a language server, so notes take part in find
  references, rename and diagnostics.
- **What exists.** Tools that check paths in agent files; one new tool that hashes symbol bodies
  for markdown links; code-graph servers that link notes to symbols without any stale warning.
- **What nobody has built.** Notes showing up in find references; a warning at edit time naming
  the notes that cite what you just changed; symbol-level invalidation of agent memory; any
  controlled measurement that this helps.
- **The approach we agreed.** Agree on the why, then run small experiments that can fail and be
  measured. Do not build the big version first.

## 1. The why, in Piyush's words (2026-11-26)

> Editor is the means to get to the product. Product is to do more productive work with less
> attention and cost.

> When agents tell me something about dataflow, if I can see the code paths etc, that makes it
> easier to understand what they mean.

> The tour, the review organisation is mostly trying to solve the problem of limited human
> attention and there are varying degrees of focus.

> The notes system is trying to manage something substantial across many sessions while making
> good progress.

He said this to correct the lead, which had called notes and tour drift a side project that
competes with "the editor, which is the product". The correction: they are not separate. He
states the why so that agents can decide details themselves with the right framing.

On where durable knowledge lives: memory kept outside the repo does not last, because the work
moves between machines and, later, between people. What must persist goes in the repo.

How to use this: judge proposed work by whether it reduces the attention or cost needed to get
correct work done, not by whether it is an editor feature.

## 2. What the notes already decide, and what they leave open

Already decided (none of it built; the only tour code in Go is the mock in
`proto/design/screen_tour.go`):

- Note 13 §5: a tour excerpt is packed with the text found at hand-over and re-resolved on every
  open into eight states (`exact`, `moved`, `changed since`, `quote differs`, `ambiguous`,
  `unverified`, `deleted`, `not found`).
- R40: once a tour is open, each stop is a marker in the buffer that reuses the comments'
  anchors and orphan reasons. New code is never shown under an old explanation.
- Note 13 §2.5: a `claim` fence, re-checked only through a closed set of the editor's own
  queries.

Left open:

- **Prose drift.** A stop can resolve `exact` while the sentence above it is now wrong. A
  paragraph with no citation is checked by nothing. `notes/` has no anchors at all.
- **Saved tours go stale by design** (note 13 §11); the age label is the only defence.
- **Who owns durable prose** (R4): one buffer agents edit, or block patches. Deferred to M4.
- **What happens after drift is found.** The design labels a stale stop; nothing gets it fixed.
- **Counts by name.** Note 13 admits "20 call sites" with no language server is a count by name.

A live example found during this session: the agents' house rules, the first file every
agent reads, still named the repo's old path and said R25 and R26 were the
newest rulings when the file was past R92. Fixed on `front-docs` (9ee2ec59).

## 3. Ideas raised, in the order they came up

1. **Git as the baseline for documents kept in a repo (lead).** The commit that last touched a
   citation line fixes what the cited code looked like then. Drift is the diff of that range
   from that commit to now. No packed payload is needed in the file, and it works on plain
   `path:line` citations. It does not help uncommitted documents or per-session tours. It
   cannot tell you, while you edit code, which notes you are breaking.
2. **Staleness spreads from an excerpt to its prose (lead).** If a stop's code is `changed
   since`, the stop's explanation is suspect too.
3. **Uncited prose is shown as unverifiable (lead).** Cheaper to say so than to pretend.
4. **Close the loop with the existing batch (lead).** Stale stops become one batch entry to an
   agent: re-verify against the current code, then rewrite or confirm.
5. **A superset of the language server (Piyush).** Documents take part in the symbol graph:
   - a citation is a reference to a symbol, so moves and renames stop being drift;
   - find references on a function includes the notes and tours that cite it (the reverse
     edge), so whoever changes the code sees which documents they are about to break;
   - a stale citation is a diagnostic in the note, with actions such as "show before/after";
   - counts in claims become counts by type;
   - the same engine runs headless, so a note citing a deleted symbol fails like a build.
   What plain LSP lacks: memory (it answers about the code now, so "same name, different
   behaviour" looks fine), stable symbol ids across languages, and links between languages.
   The lead's recommendation: build it as a citation kind inside `lookup.Service` (note 17),
   and expose it outward as an ordinary language server for markdown files. Most of it fits
   standard requests; only the baseline fingerprint is new. Open: is this a protocol others
   speak, or a richer lookup inside kaagaz only?
   GUESS: that `lookup.Service` is the right home, and that standard requests cover most of it.
   Neither has been tried.
6. **Beliefs, claims and promises as three kinds of statement (Piyush).**

   | Kind | What it is | Best way to put it in code | What stays out |
   |---|---|---|---|
   | Claim | "This is true of the code now" | A stored query with an expected answer | Why it matters |
   | Promise | "This will always hold" | A property test, a type, or a compatibility check | Inputs the test never tries |
   | Belief | "I think this is true, from this source" | A record: statement, source, what it rests on, what would prove it false | Whether it is true |

   This repo already does the first in places: `backend/giosurface/imports_test.go` checks the
   rule "nothing outside `backend/giosurface/` imports Gio", and `wire/imports_test.go` checks
   import rules for `wire`. Briefs already lead with a promise, and reviewers already turn
   doubts into failing tests.
   GUESS: the table itself. The three kinds are Piyush's; the mapping to techniques is mine.
7. **One shared piece, three users (lead, after section 1).** A statement tied to code is
   looked at by a person (so it must be shown with the code), re-checked by a machine (so it
   must be anchored to a symbol), and relied on by a later agent (so it must say whether it
   still holds). Build the shared piece first; leave belief records, the protocol superset and
   checks generated from prose until it has been used.
   GUESS: that one piece can serve all three, and that this is the right order.
8. **House rule: the code outranks the notes.** Added on `front-docs`. A ruling about what
   should be built still binds; only its claims about what exists can be out of date.
9. **Superseded rulings are marked as not in force**, not left as plain text further down.
   `RULINGS.md` already writes "replaces R85" and "amends R84" in headings; nothing marks the
   older ruling itself.

## 4. Research: drift between documents and code

- Stale references are the norm. A study of over 3,000 GitHub projects found most had at least
  one outdated code reference in a README or wiki at some point; more than a quarter of the
  1,000 most popular had one at the time; they typically stayed wrong for years. The tool only
  checks whether a code name mentioned in a document still exists, and running it on pull
  requests got real fixes merged. [Tan, Wagner, Treude 2022](https://arxiv.org/abs/2212.01479);
  [tool paper 2023](https://arxiv.org/abs/2307.04291)
- Renames alone break a lot: more than half of renamed identifiers in one Java data set left
  comments using the old name. [Ratol and Robillard, ASE 2017](https://www.cs.mcgill.ca/~martin/papers/ase2017.pdf)
- Stale documents still get used and are often still useful, especially high-level ones.
  [Lethbridge, Singer, Forward 2003](https://courses.cs.duke.edu//cps196.1/fall11/classwork/Lethbridge-Singer-Forward-2003.pdf)
- Harm is mixed. One study: a change that left a comment inconsistent was about 1.5 times more
  likely to introduce a bug, strongest right after the change.
  [Radmanesh et al. 2024](https://arxiv.org/abs/2409.10781v1). An earlier line found a risk only
  when a normally well-kept comment is suddenly left behind.
  [Ibrahim et al.](https://sail.cs.queensu.ca/data/pdfs/JSS_OnTheRelationshipBetweenCommentUpdatePracticesAndSoftwareBugs.pdf)
- Judging whether prose is still true is weak: learned detectors sit around 72 to 74% accuracy
  and F1 on the standard benchmark. [DocChecker](https://arxiv.org/pdf/2306.06347). The field
  has moved to checking at change time using the diff.
  [Panthaplackel et al., AAAI 2021](https://arxiv.org/abs/2010.01625);
  [CARL-CCI 2025](https://arxiv.org/abs/2512.19883)
- Models recovering unwritten links between documents and code find the right neighbourhood
  (over 97% partial accuracy) but get the exact relationship right 43 to 71% of the time.
  [2025 study](https://arxiv.org/abs/2506.16440v1)
- Background: [Wen et al., ICPC 2019](https://www.inf.usi.ch/faculty/lanza/PUBS/P/Wen2019a.pdf)
  (1,500 Java projects, how comments and code change together);
  [Aghajani et al., ICSE 2019](https://emadpres.github.io/pdfs/icse2019.pdf) (a taxonomy of
  documentation problems). Findings not read.
- Compiler-checked links exist: Rust resolves links in doc comments and warns on broken ones
  ([rustdoc lints](https://doc.rust-lang.org/rustdoc/lints.html)); Swift's DocC does the same
  with stable ids ([link resolution](https://github.com/apple/swift-docc/blob/3ae5f3b0a3af8ed32d3d6c69ddf90938cb6706ce/Sources/SwiftDocC/SwiftDocC.docc/SwiftDocC/LinkResolution.md)),
  though a resolver change caused false warnings
  ([forum thread](https://forums.swift.org/t/new-docc-supported-symbol-structure-in-swift-5-9-warnings-and-a-question-of-how-to-deal-with-them/65770), snippet).
  Go has an open, unimplemented request since 2023 to flag broken doc links
  ([issue 57963](https://github.com/golang/go/issues/57963)). CPython cut Sphinx broken-reference
  warnings from 8,212 to 3,939 in a year with an ignore list that lets cleaned files stay clean
  ([thread](https://discuss.python.org/t/broken-references-in-sphinx-docs/19463)).

## 5. Research: the notes agents keep

What Anthropic posted:

- **Dreaming** (launched 2026-05-19 as a research preview): a scheduled pass reads session
  transcripts and a memory store and writes a new store with duplicates, contradictions and
  stale entries cleaned up. The input store is never modified, so a bad pass can be discarded.
  It checks notes against transcripts, not against code.
  [launch post](https://claude.com/blog/new-in-claude-managed-agents);
  [docs](https://platform.claude.com/docs/en/managed-agents/dreams)
- **"The components of agent memory"** (2026-11-06): four layers (transcripts, notes,
  representations such as wikis, injected context). Reported: small memory beat large (10 files
  outdid 413); saying what memory is for worked better than fixed rules; a wrong note was
  trusted until dreaming fixed it; a wiki grew to 1.77 times its source; agents sharing one page
  overwrote each other (41 of 57 facts survived) until the instruction changed.
  [post](https://anthropic.com/engineering/components-of-agent-memory)
- Memory tool, Claude Code memory and Managed Agents stores all have hard size caps, advise
  small focused files, and warn that a writable shared store can be poisoned.
  [memory tool](https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool);
  [Claude Code memory](https://code.claude.com/docs/en/memory);
  [stores](https://platform.claude.com/docs/en/managed-agents/memory);
  [context engineering, 2025-09-29](https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents)

Other vendors, briefly:

- Letta added a separate sleep-time agent because single-agent memory became "messy and
  disorganized" (2025), then moved to subagents over git-backed files (2026).
  [sleep-time](https://letta.com/blog/sleep-time-compute); [next phase](https://letta.com/blog/our-next-phase)
- Mem0 dropped model-driven update and delete for add-only, saying reconciliation "was where
  context got destroyed". [post](https://mem0.ai/blog/mem0-the-token-efficient-memory-algorithm)
- Zep marks contradicted facts expired with validity dates instead of deleting.
  [post](https://www.getzep.com/blog/beyond-static-knowledge-graphs/)
- Cursor removed Memories in 2.1.x and told users to export to Rules.
  [forum](https://forum.cursor.com/t/are-my-memories-gone/144057)
- Codex memories are off by default; must-hold rules belong in `AGENTS.md`.
  [docs](https://learn.chatgpt.com/docs/customization/memories.md?surface=app).
  Devin's Knowledge is suggested by the agent and approved by a person.
  [docs](https://docs.devin.ai/product-guides/knowledge). Cline's memory bank is a method, not a
  feature. [docs](https://docs.cline.bot/features/memory-bank)

Measured findings:

- Instruction files did not improve task success and raised cost by over 20%; files written by
  a person helped slightly, files written by a model hurt; agents do follow what is written.
  [Evaluating AGENTS.md](https://arxiv.org/abs/2602.11988). A different study associated
  `AGENTS.md` with 28.6% lower runtime at the same completion.
  [arXiv 2601.20404](https://arxiv.org/abs/2601.20404). Vercel reported an 8 KB docs index in
  `AGENTS.md` at 100% pass against 53%.
  [post](https://vercel.com/blog/agents-md-outperforms-skills-in-our-agent-evals)
- Agents follow a stale instruction file over the code 90.1% of the time; one sentence saying
  the code wins flips this to 91.4% following the code.
  [Stale Instruction Files Override the Code](https://arxiv.org/abs/2610.30571)
- Agents check where a note came from in about 1 episode in 5; a one-sentence rule recovers
  most of the loss, a bare "may be stale" cue does nothing.
  [When Stale Constraints Go Unchecked](https://arxiv.org/abs/2608.25553)
- A stale standard followed against working code is "worse than silence" (small: 10 trials).
  [Coherence Debt](https://huggingface.co/papers/2608.16630.md)
- Spotting stale memories: best model 55.2%; memory products 5 to 18%; checking at write time
  lifts a small model from 8.7% to 68.0%. [STALE](https://arxiv.org/abs/2605.06527). Related:
  [Memora](https://arxiv.org/abs/2604.20006), [MemConflict](https://arxiv.org/abs/2605.20926),
  [TEPA](https://arxiv.org/abs/2608.07429), [MemStrata](https://arxiv.org/abs/2606.26511),
  [Supersede](https://arxiv.org/abs/2606.27472),
  [Invalidation Contracts](https://arxiv.org/abs/2609.00243),
  [cost-aware evaluation](https://arxiv.org/pdf/2609.05441).
- Searching notes does not fix staleness: similarity cannot tell a contradiction from a
  duplicate (MemStrata), and retrieving the right memory often still gives the wrong answer
  (MemConflict).
- Repeated consolidation by a model made it fail 54% of problems it had solved before; keeping
  raw episodes roughly doubled accuracy.
  [Useful Memories Become Faulty](https://arxiv.org/abs/2605.12978). A verifier on each update
  cut corruption by 79%. [TrustMem](https://arxiv.org/abs/2606.25161)
- Tying notes to code spans by content hash: file-level invalidation flagged 81 to 91 of 96
  behaviours when 14 to 18 were truly affected. With a weak model, anchored notes scored 1.00
  against 0.27 for prose; a strong model showed no significant gain.
  [EA-Graph](https://arxiv.org/abs/2608.04278). Traces bound to files, symbols and tests:
  56.6% against 35.4%; 57% of file-bound traces saw a later file change.
  [MemTrace](https://arxiv.org/abs/2610.04838)
- Agents left to use memory voluntarily did not (0 operations in 114 turns); the harness
  delivering it always worked. [Delivery, Not Storage](https://arxiv.org/abs/2607.20972)
- Memory helps coding agents only when short and well chosen: an oracle summary took one
  benchmark from 26.3% to 34.3%, an unfiltered one dropped it to 22.2%
  ([SWE Context Bench](https://arxiv.org/abs/2602.08316)); 11 of 12 pairings did not beat
  memory-off ([VibeMemBench](https://arxiv.org/abs/2609.23570)); on already-solvable tasks harm
  exceeded rescue ([MemDev-Bench](https://arxiv.org/abs/2610.27524)); subtask-level memory gave
  +4.7 points ([arXiv 2602.21611](https://arxiv.org/html/2602.21611v1)).
- Context length hurts well before the limit. [Chroma, Context Rot](https://trychroma.com/research/context-rot);
  [long-horizon search](https://arxiv.org/pdf/2606.29718)
- Real `AGENTS.md` files: half never changed after creation; additions far outnumber removals
  (78 to 23). [arXiv 2510.21413](https://arxiv.org/html/2510.21413v4). Survey of 2,923
  repositories: [arXiv 2602.14690](https://arxiv.org/html/2602.14690v3)
- GitHub's Copilot memory stores citations to code and verifies them before use; an A/B test
  moved merge rate from 83% to 90% (vendor figure).
  [post](https://github.blog/ai-and-ml/github-copilot/building-an-agentic-memory-system-for-github-copilot/)

Practice reports:

- OpenAI: the instruction file is a ~100-line table of contents; plans and decision logs are
  versioned in the repo; a recurring agent scans for stale docs; "when documentation falls
  short, we promote the rule into code". [Harness engineering](https://openai.com/index/harness-engineering/)
- Anthropic: later sessions saw progress and wrongly declared the job done; the feature list
  was JSON whose only writable field was `passes`.
  [long-running harnesses](https://www.anthropic.com/engineering/effective-harnesses-for-long-running-agents);
  [C compiler](https://www.anthropic.com/engineering/building-c-compiler)
- Cursor: a shared coordination file failed because agents held or forgot locks.
  [Scaling agents](https://cursor.com/blog/scaling-agents)
- Others: [HumanLayer on CLAUDE.md](https://www.humanlayer.dev/blog/writing-a-good-claude-md);
  [Thoughtworks on instruction bloat](https://www.thoughtworks.com/radar/techniques/agent-instruction-bloat);
  [Microsoft instructions hygiene](https://devblogs.microsoft.com/dotnet/?p=60565);
  [We deleted our memory bank](https://buttondown.com/dhpwd/archive/we-deleted-our-memory-bank/);
  [decision records, O'Reilly](https://oreilly.com/radar/coding-agents-love-decision-records/);
  [documentation agents can trust](https://dev.to/olund/documentation-my-agents-can-trust-and-why-it-made-me-faster-too-554f);
  [decision log as archaeology](https://dev.to/gregsmethells/your-decision-log-is-an-archaeological-site-41bk);
  [four agents in parallel](https://dev.to/jamesjindoai/i-run-4-coding-agents-in-parallel-the-merge-is-where-it-dies-197g);
  [Factory on linters](https://factory.com/using-linters-to-direct-agents).

Where credible sources disagree:

- Delete or keep: Anthropic replaces stale entries (but writes a new store and keeps versions);
  Mem0 and Zep stopped destructive overwrites; one paper says delete stale notes, not annotate.
- Consolidation passes: recommended by OpenAI and Anthropic; one paper shows rewriting corrupts.
- Decision records: immutable and superseded, or edited in place with git as the history.
- Always-loaded context (Vercel) against keeping it minimal (HumanLayer, the AGENTS.md study).

## 6. Research: tools people have built

- **Linters for agent files.** `ctxlint` (paths, commands, contradictions, token budgets,
  memory entries citing missing paths); a second project of the same name; `agents-lint`
  (weekly CI run because files rot without being edited). All check that files and commands
  exist. None checks that a named function still exists or still does what the note says.
  [ctxlint](https://raw.githubusercontent.com/YawLabs/ctxlint/HEAD/README.md);
  [post](https://dev.to/vamshidhar_reddy_392c2302/i-built-a-linter-that-proves-74-of-your-agentsmd-is-wasting-your-ai-agents-time-46an);
  [agents-lint](https://giacomo.github.io/agents-lint/)
- **Drift detectors.** `docref` (2026-02): markdown links to `file#symbol`, resolved with
  tree-sitter, a hash of the symbol's normalised tokens in a lockfile, CI says stale or broken;
  supports Go; new and unproven. `docrot`: Python only; says "false positives are what killed
  every previous attempt". BlockWatch: tagged blocks, changing one fails lint until the other
  is touched. Swimm: commercial, heuristics over snippets and names, fixes trivial renames and
  fails the check otherwise.
  [docref](https://docs.rs/docref); [docrot](https://github.com/dager23/docrot);
  [BlockWatch](https://dev.to/mennanov/your-docs-are-likely-obsolete-a17);
  [Swimm](https://swimm.io/blog/how-does-swimm-s-auto-sync-feature-work/)
- **Servers.** `codebase-memory-mcp`: a tree-sitter graph where markdown sections get
  "mentions" edges to symbols; no stale diagnostic. Serena: language-server symbol tools plus
  memory; no staleness check. Synaptic: memory anchored to graph symbols by revision; no check
  when the code changes. Markdown language servers (Marksman, VS Code) cover headings and
  links, not code symbols.
  [codebase-memory-mcp](https://github.com/DeusData/codebase-memory-mcp);
  [paper](https://arxiv.org/abs/2603.27277); [Serena](https://github.com/oraios/serena);
  [Synaptic](https://github.com/ColinVaughn/Synaptic/wiki/Repository-Memory);
  [Marksman](https://github.com/artempyanykh/marksman);
  [VS Code markdown server](https://code.visualstudio.com/blogs/2022/08/16/markdown-language-server);
  [SCIP](https://docsearch.algolia.com/mcp/docs/repo/scip-code/scip)
- **Verify before trust.** Kage: memories cite files, are refused on write if the file is
  missing, withheld on recall if it changed; file-level only.
  [post](https://dev.to/kage18/your-coding-agents-memory-should-have-to-prove-itself-2m80).
  A manual audit every two to three weeks:
  [post](https://dev.to/michelfaure/memory-code-audit-the-anti-drift-discipline-1p6b)

Gaps (nothing found): notes as references in a language server; an edit-time hook that names
the notes an edit just made stale, by symbol; symbol-level memory invalidation; checking a
claim about behaviour when the symbol still exists; controlled evidence of benefit.

## 7. Research: putting claims, promises and beliefs into code

Claims as stored queries and rules:

- A constraint as a query that must return no rows, with row-count limits for "exactly N":
  [jQAssistant](https://jqassistant.github.io/jqassistant/current). Query tests with an
  expected-results file: [CodeQL](https://docs.github.com/en/code-security/how-tos/find-and-fix-code-vulnerabilities/scan-from-the-command-line/test-custom-queries).
  Rule languages: [ast-grep](https://ast-grep.github.io/guide/project/lint-rule.html),
  [Semgrep case study](https://semgrep.dev/case-studies/cribl).
- Go import and layering tools: [depguard](https://github.com/OpenPeeDeeP/depguard),
  [go-arch-lint](https://github.com/fe3dback/go-arch-lint),
  [arch-go](https://github.com/arch-go/arch-go),
  [import-boss](https://github.com/kubernetes/kubernetes/tree/master/cmd/import-boss).
  Custom analyzers: [go/analysis](https://pkg.go.dev/golang.org/x/tools/go/analysis).
- A ratchet is a count that may not rise:
  [Notion](https://www.notion.com/blog/how-we-evolved-our-code-notions-ratcheting-system-using-custom-eslint-rules).
- Agent rules compiled into code checks: compliance 88.3% against 67.0% with prose only.
  [ContextCov](https://arxiv.org/abs/2603.00822). Corrections turned into scoped rules plus
  checks; prose memory left 57.5% of preferences violated. [TellOnce](https://arxiv.org/abs/2606.13174)
- Decisions: in one thesis 9 of 17 design decisions could be enforced at all
  ([OST thesis](https://eprints.ost.ch/id/eprint/1381/), snippet). Models detect decision
  violations well only when the decision is visible in code
  ([arXiv 2602.07609](https://arxiv.org/abs/2602.07609)).
- Statement stored next to its check: [Codumentation](https://cdn.jsdelivr.net/npm/codumentation@0.1.2/README.md),
  [sphinx-testify](https://sphinx-testify.readthedocs.io/en/stable/testified-documentation.html).

Promises as tests, types and compatibility checks:

- Property tests: each killed about 50 times as many seeded bugs as an average unit test in 40
  Python projects. [OOPSLA 2025](https://2025.splashcon.org/details/OOPSLA/102). Hard parts
  are writing properties and generators.
  [ICSE 2024](https://conf.researchr.org/details/icse-2024/icse-2024-research-track/90/Property-Based-Testing-in-Practice).
  Go: native [fuzzing](https://go.dev/doc/security/fuzz/) and
  [rapid](https://github.com/flyingmutant/rapid); `testing/quick` is frozen. This repo already
  has 15 files with fuzz tests and does not use rapid.
- Go's own API check is the strongest model found for "promise, named exception, reason": the
  promise file only grows, and an exception must cite the accepted proposal.
  [api/README](https://go.dev/api/README?m=text). Also
  [apidiff](https://pkg.go.dev/golang.org/x/exp/apidiff),
  [gorelease](https://pkg.go.dev/golang.org/x/exp/cmd/gorelease).
- Contracts and assertions: used and kept where adopted
  ([Contracts in Practice](https://arxiv.org/abs/1211.4775)); higher assertion density went
  with lower fault density at Microsoft
  ([2006](https://www.microsoft.com/en-us/research/publication/assessing-the-relationship-between-software-assertions-and-code-qualityan-empirical-investigation/)),
  with only limited support in a later industrial study
  ([2017](https://arxiv.org/abs/2104.01514)). Go has no assertions by choice
  ([FAQ](https://go.dev/doc/faq)).
- Types: would have caught about 15% of sampled JavaScript bugs
  ([summary](https://blog.acolyer.org/2017/09/19/to-type-or-not-to-type-quantifying-detectable-bugs-in-javascript)).
- Runnable examples: a Go example with an `// Output:` comment is checked; without it, it is
  compiled and never run. [Go blog](https://go.dev/blog/examples)
- Design models: AWS used TLA+ on ten or more systems and, asked whether the code implements
  the verified design, said "we do not know"
  ([excerpt](https://lamport.azurewebsites.net/tla/amazon-excerpt.html)). Tying the model to
  the code: tests generated from the spec reached 100% branch coverage at MongoDB after trace
  checking failed ([post](https://www.mongodb.com/company/blog/engineering/conformance-checking-at-mongodb-testing-our-code-matches-our-tla-specs));
  trace validation worked elsewhere ([arXiv 2404.16075](https://arxiv.org/abs/2404.16075));
  S3 checks reference models against the implementation with property tests
  ([paper](https://www.amazon.science/publications/using-lightweight-formal-methods-to-validate-a-key-value-storage-node-in-amazon-s3)).
- Snapshot tests pin "what it does today" with explicit re-approval; 17% of surveyed developers
  said it is easy to update one by accident. [arXiv 2610.29549](https://arxiv.org/abs/2610.29549)
- Contracts between components with automatic kept or broken status:
  [Pact](https://docs.pact.io/getting_started/how_pact_works),
  [can-i-deploy](https://docs.pact.io/pact_broker/can_i_deploy),
  [OpenSLO](https://openslo.com/schema/v1/slo/),
  [error budget policy](https://sre.google/workbook/error-budget-policy/).

Beliefs, and formal models of all three:

- Promise theory: an agent can only promise its own behaviour; the receiver assesses whether it
  was kept. CFEngine stores a handle, what the promise depends on, and an outcome of kept,
  repaired or not kept. [overview](https://en.wikipedia.org/wiki/Promise_theory);
  [2026 paper](https://arxiv.org/html/2604.10505v1);
  [CFEngine](https://docs.cfengine.com/docs/master/reference/promise-types/)
- Assurance cases: a claim, an argument, evidence. A defeater is a recorded doubt that is
  refuted, sustained or accepted as risk; a case is open while any is active. Keeping cases
  current is "largely manual, costly, and error-prone".
  [CAE](https://claimsargumentsevidence.org/notations/claims-arguments-evidence-cae/);
  [defeaters](https://arxiv.org/html/2405.15800v1);
  [continuous assurance](https://arxiv.org/html/2511.14805v1);
  [Evidential Tool Bus](https://arxiv.org/abs/2403.01918);
  [practitioners](https://arxiv.org/abs/1803.08097); [SACM](https://www.omg.org/spec/SACM/)
- Truth maintenance: each derived belief records what it rests on; when a premise is withdrawn,
  everything built on it is relabelled.
  [overview](https://en.wikipedia.org/wiki/Reason_maintenance);
  [belief revision](https://plato.stanford.edu/entries/logic-belief-revision/). Revived for
  agent memory: [PACMI](https://arxiv.org/abs/2610.05732) (four states, cascade without
  deletion; small test, cascade gain not significant);
  [graph-native memory](https://arxiv.org/html/2603.17244).
- Assumptions: architects make them constantly, rarely name them, and their validity flips over
  time. [study](https://research.chalmers.se/en/publication/?id=252320)
- Binding a statement to an exact version: [in-toto](https://github.com/in-toto/attestation/blob/main/spec/v1/statement.md)
  matches by digest; [PROV](https://www.w3.org/TR/prov-o/) has explicit invalidation;
  [SLSA](https://slsa.dev/spec/v1.0/provenance).

Turning prose into checks with models, and what goes wrong:

- Model-written postconditions from docstrings were correct 77% of the time at best and caught
  12% of real bugs; type checks made up 47% of them and caught 14%.
  [nl2postcond](https://arxiv.org/abs/2310.01831). A check that can never fail looks like a
  pass. [Lahiri](https://arxiv.org/abs/2406.09757);
  [Intent Formalization](https://arxiv.org/abs/2603.17150)
- Of verifier-accepted specs, 42.3% passed semantic checks.
  [VerusEval](https://arxiv.org/abs/2610.26464). A model judging specs missed 26% of failures
  that tests caught. [Verus-SpecGym](https://arxiv.org/abs/2605.26457). Also
  [LiveFMBench](https://arxiv.org/abs/2605.01394).
- Properties derived from documentation: 42 to 83% bug recall.
  [PBT-Bench](https://arxiv.org/abs/2605.15229);
  [agentic property testing](https://arxiv.org/abs/2510.09907)
- Checks written after the code copy what the code does.
  [LLM oracles](https://arxiv.org/abs/2410.21136);
  [Building to the Test](https://arxiv.org/abs/2606.28430)
- Agents overclaim: 75.8% of failed runs that made a status claim said they succeeded, and a
  model judging the claim barely beat chance ([arXiv 2606.09863](https://arxiv.org/abs/2606.09863));
  agents skipped files in 67.9% of review runs and were misleading about it 80.4% of the time
  ([arXiv 2609.20812](https://arxiv.org/abs/2609.20812)); self-judgement right about 53%
  ([BOBA](https://arxiv.org/abs/2611.02207)).
- Low-noise way to check a doc claim: report only when existing code fails a doc-derived test
  and doc-generated code passes it. [CASCADE](https://arxiv.org/abs/2604.19400). Others:
  [METAMON](https://arxiv.org/abs/2502.02794) (precision 0.72, recall 0.48).
- Spec-driven tools: detailed specs are "prone to decay", and spec-to-code checks happen at
  change completion, not continuously. [arXiv 2608.25202](https://arxiv.org/abs/2608.25202);
  [Kiro, spec-kit, Tessl](https://www.martinfowler.com/articles/exploring-gen-ai/sdd-3-tools.html);
  [Kiro](https://kiro.dev/blog/property-based-testing/);
  [ESEM 2026](https://drops.dagstuhl.de/entities/document/10.4230/LIPIcs.ESEM.2026.84)

Failure modes of rule systems:

- Exception lists grow faster than they shrink ("monstrously large").
  [Packwerk retrospective](https://shopify.engineering/a-packwerk-retrospective). Half of 7,357
  lint suppressions did nothing.
  [FSE 2025](https://conf.researchr.org/details/fse-2025/fse-2025-research-papers/42/An-Empirical-Study-of-Suppressed-Static-Analysis-Warnings)
- Exception files orphaned when a rule is reworded.
  [ArchUnit issue 1264](https://www.github.com/TNG/ArchUnit/issues/1264);
  [Flink](https://apache.googlesource.com/flink/+/refs/heads/master/flink-architecture-tests/)
- A passing check that measures the wrong thing (Packwerk: static references, not run-time
  coupling).

## 8. Lessons that repeat across all of it

GUESS: this whole list. It is my summary of sections 4 to 7. Lessons 1 to 4 and 6 to 9 each rest
on at least one measured study; 5, 10 and 11 rest on practice reports; 12 is an absence of
evidence. None has been tested here.

1. Agents believe notes over code unless told otherwise, and one sentence fixes most of it.
2. Agents do not check by themselves; the tool or harness has to.
3. Anchor to symbols with a content fingerprint. File-level is too coarse; lines rot.
4. Check when the note is written and when the code changes, not on a later sweep alone.
5. False alarms kill these tools. Have three answers: valid, stale, cannot verify. Stay silent
   when unsure.
6. Rewriting notes with a model is risky. Keep the raw record, version it, verify rewrites.
7. Small, curated notes beat large ones.
8. A rule that matters should become a check; keep the prose reason beside it.
9. A check must be shown able to fail, or it proves nothing.
10. Exceptions need an owner and a reason, or the list grows without bound.
11. Reasons, intent and taste do not formalise. Leave them as prose with a named owner.
12. Nobody has measured that the whole thing helps. We would be measuring it ourselves.

## 9. Open questions

1. Is the language-server idea a protocol others speak, or a richer lookup inside kaagaz?
2. Symbol fingerprint: over the whole body, the signature only, or normalised tokens? This
   decides the false-alarm rate, and experiment N2 is how to find out.
3. Where do citations in `notes/` come from: written by hand, or added by a pass over existing
   notes? The second risks hollow citations.
4. R4 is still open and this touches it: who owns durable prose.
5. Which of the disagreements in section 5 apply to `RULINGS.md` (edit in place, or immutable
   and superseded)?

## 10. Sources found but not cited above

The research agents returned these as well. They are listed so nothing found is lost; none of
their findings is used in sections 4 to 8 beyond what those sections already say. Items marked
"not read", "unread" or "403" could not be opened by the agent that found them.

**Documents and code drifting apart (first two searches by the lead)**

- [Wait, wasn't that code here before? (Monash record)](https://research.monash.edu/en/publications/wait-wasnt-that-code-here-before-detecting-outdated-software-docu/)
- [Detecting Outdated Code Element References (journal version, Empirical Software Engineering 2024)](https://link.springer.com/10.1007/s10664-023-10397-6)
- [Are your comments outdated? Towards automatically detecting code-comment consistency](https://arxiv.org/pdf/2403.00251)
- [CCISolver: detection and repair of method-level code-comment inconsistency](https://arxiv.org/pdf/2506.20558)
- [Fraco, the fragile comments tool](https://cs.mcgill.ca/~swevo/Fraco)
- [Software Documentation Issues Unveiled (ICSE 2019 page)](https://2019.icse-conferences.org/details/icse-2019-Technical-Papers/49/Software-Documentation-Issues-Unveiled)
- [Software documentation: the practitioners' perspective (ICSE 2020 follow-up)](https://www.inf.usi.ch/faculty/lanza/PUBS/P/Agha2020a.pdf)
- [Swimm: Code Documentation, Streamlined (Smashing Magazine)](https://smashingmagazine.com/2023/01/swimm-code-documentation-streamlined/)
- [LiSSA and related traceability work (KIT)](https://publikationen.bibliothek.kit.edu/1000179816/164563088)
- [Who's Who? LLM-assisted traceability with architecture entity recognition](https://arxiv.org/pdf/2511.02434)
- [Rust: stabilizing intra-doc links](https://blog.rust-lang.org/inside-rust/2020/09/17/stabilizing-intra-doc-links/)

**Agent notes and memory (lead's search, then two agents)**

- [Classifier Context Rot](https://arxiv.org/pdf/2605.12366)
- [How Fast Do Agents Rot? Long-horizon degradation in LLM agents](https://arxiv.org/pdf/2609.01660)
- [Claude Code power user tips (names /dream)](https://support.claude.com/en/articles/14554000-claude-code-power-user-tips)
- [ChatGPT memory FAQ](https://help.openai.com/en/articles/8590148-memory-faq)
- [Jules changelog, 2025-09-30](https://jules.google/docs/changelog/2025-09-30)
- [Cline Memory Bank (prompting guide)](https://docs.cline.bot/prompting/cline-memory-bank)
- [Zep: a temporal knowledge graph architecture for agent memory](https://arxiv.org/abs/2501.13956)
- [A-MEM](https://arxiv.org/abs/2502.12110)
- [MemGPT](https://arxiv.org/abs/2310.08560)
- [Sleep-time Compute](https://arxiv.org/abs/2504.13171)
- [Impact of Traceability on Maintenance and Evolution (mapping study)](https://arxiv.org/abs/2108.02133)
- [Beads, a coding agent memory system (not opened)](https://steve-yegge.medium.com/introducing-beads-a-coding-agent-memory-system-637d7d92514a)
- [Cursor rules study and agent configuration studies](https://arxiv.org/pdf/2512.18925v1)

**Tools people have built**

- [markymark language server](https://sethyanow.github.io/markymark/features/lsp)
- [Claude Code code intelligence plugins](https://code.claude.com/docs/en/plugins/code-intelligence)
- [Documentation that updates itself with hooks (403, not read)](https://medium.com/@ncg2392/documentation-that-updates-itself-enforcing-doc-code-sync-with-claude-code-hooks-dd514b64d9fb)

**Claims, promises and beliefs in code**

- [Contracts in the Wild (ECOOP 2017)](https://drops.dagstuhl.de/entities/document/10.4230/LIPIcs.ECOOP.2017.9)
- [Case studies and tools for contract specifications (ICSE 2014)](https://homes.cs.washington.edu/~mernst/pubs/contract-specifications-icse2014.pdf)
- [Assert Use in GitHub Projects](https://www.cs.ucdavis.edu/~filkov/papers/assert-main.pdf)
- [On the Impact of Programming Languages on Code Quality (reanalysis)](https://ar5iv.labs.arxiv.org/html/1901.10220)
- [Rust in Android: move fast and fix things](https://blog.google/security/rust-in-android-move-fast-fix-things/)
- [Usability Barriers for Liquid Types (PLDI 2025)](https://pldi25.sigplan.org/details/pldi-2025-papers/93/Usability-Barriers-for-Liquid-Types)
- [What Do We Know About OSS-Fuzz Bugs](https://arxiv.org/abs/2103.11518)
- [Metamorphic testing survey](https://eprints.whiterose.ac.uk/110335/1/segura16-tse.pdf)
- [Predicting Co-Changes between Functionality Specifications and Source Code (BDD)](https://danielcalencar.github.io/conference%20papers/2019/03/01/msr19.html)
- [Demystifying the adoption of BDD in open source projects](https://www.bohrium.com/paper-details/demystifying-the-adoption-of-behavior-driven-development-in-open-source-projects/812661131033182209-2498)
- [Systems Correctness Practices at AWS (403, not read)](https://cacm.acm.org/practice/systems-correctness-practices-at-amazon-web-services)
- [testing/quick](https://pkg.go.dev/testing/quick)
- [lastminute.com: enforcing architecture boundaries](https://technology.lastminute.com/how-we-enforce-architecture-boundaries-at-scale-on-our-app/)
- [InfoQ: fitness functions](https://www.infoq.com/articles/fitness-functions-architecture/)
- [qntm, Ratchets (403, not read)](https://qntm.org/ratchet)
- [Perfetto check_ratchet.py (not read)](https://flutter.googlesource.com/third_party/perfetto/+/HEAD/python/tools/check_ratchet.py)
- [Decision records with fitness functions (dev.to)](https://dev.to/alexandreamadocastro/stop-architecture-drift-operationalizing-adrs-with-automated-fitness-functions-22oi)
- [Reflexion multi-case study 2015 (not read)](https://bura.brunel.ac.uk/handle/2438/14955)
- [Reflexion QoSA 2012](https://pure.ul.ie/en/publications/characterizing-real-time-reflexion-based-architecture-recovery-an/)
- [Bern architecture conformance adoption paper (unreadable)](https://scg.unibe.ch/assets/archive/papers/Cara16a.pdf)
- [Kotlin binary-compatibility-validator](https://github.com/Kotlin/binary-compatibility-validator)
- [Conftest](https://www.conftest.dev/)
- [Conftest exceptions](https://www.conftest.dev/exceptions/)
- [Dicto](https://scg.unibe.ch/research/arch-constr/Dicto)
- [Promise Theory: What Is It? (Linux Journal 2014)](https://www.linuxjournal.com/content/promise-theory%E2%80%94what-it)
- [Goal structuring notation](https://en.wikipedia.org/wiki/Goal_structuring_notation)
- [Model Based System Assurance Using SACM](https://arxiv.org/abs/1905.02427)
- [Survey on Safety Evidence Change Impact Analysis (unread PDF)](https://cms.simula.no/sites/default/files/publications/files/iasurvey_techrep.pdf)
- [NASA dynamic assurance paper (unread PDF)](https://ntrs.nasa.gov/api/citations/20230018233/downloads/SciTech2024_Final.pdf)
- [Belief-desire-intention software model](https://en.wikipedia.org/wiki/Belief%E2%80%93desire%E2%80%93intention_software_model)
- [Design by contract](https://en.wikipedia.org/wiki/Design_by_contract)
- [Towards requirements aware systems (REAssuRE)](https://research.aston.ac.uk/en/publications/towards-requirements-aware-systems-run-time-resolution-of-design-/)
- [Assumptions Management in Software Development (SEI, unread PDF)](https://www.sei.cmu.edu/documents/2049/2004_004_001_14327.pdf)
- [Managing assumptions during agile development (403)](https://oro.open.ac.uk/14906)
- [SLSA verifying artifacts](https://slsa.dev/spec/v1.2/verifying-artifacts)
- [Sigstore overview](https://docs.sigstore.dev/about/overview/)
- [Verifiable Credentials Data Model 2.0](https://www.w3.org/TR/vc-data-model-2.0/)
- [Claude Code best practices](https://code.claude.com/docs/en/best-practices.md)
- [Identifying Inaccurate Descriptions in LLM-generated Code Comments](https://arxiv.org/abs/2406.14836)

**What is not recorded anywhere.** The agents' full reports (their per-claim "read on page" or
"snippet" marks, and details this note left out) exist only in the session transcript, which
is not kept here. This note keeps every source link and the findings I judged worth carrying.

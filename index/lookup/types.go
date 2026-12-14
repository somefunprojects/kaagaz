// Package lookup is the one lookup interface of note 17: Search, Refs and
// Def for the editor and for agents, over exactly one worktree. One layer
// answers and the result names it: gopls (through an Answerer, the front)
// for Refs and Def, waited for; the index for search and for the
// candidates of a name gopls is not asked (none, several, or one in an
// unsaved file) or cannot be (another process holds it, R49a). Anything else is a refusal saying why. Every hit passes one finish pass: the root guard, freshness by
// exact numbers (R49(3)), classes, coverage and the cut. See DECISIONS.md.
package lookup

import (
	"context"
	"errors"
	"time"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/wire"
)

// Kind is what a Request asks.
type Kind uint8

const (
	KindSearch Kind = iota
	KindRefs
	KindDef
	KindImpl // implementations, at a position, from gopls alone
)

func (k Kind) String() string {
	switch k {
	case KindRefs:
		return "refs"
	case KindDef:
		return "def"
	case KindImpl:
		return "impl"
	}
	return "search"
}

// Request is one lookup. Search takes Query only; Refs and Def take a Name,
// or a Pos with the name there if the editor read one.
type Request struct {
	Kind  Kind
	Query index.Query // KindSearch only (its Limit is the search limit)
	// Pos is a buffer position (cmd-click): in the editor's text of the
	// file, saved or not; gopls reads that text (the feed). dt asks by name
	// only (R68). Name may come with Pos: the name in the buffer there,
	// which the index goes by (it never reads a buffer position on disk).
	Pos    *Pos
	Name   string           // by name: "ItemID", "view.ItemID", "T.M"
	Limit  int              // KindRefs/KindDef: per-group cut; 0 = index.DefaultLimit
	Dirty  map[string]int64 // editor: every dirty buffer, root-relative path → version fed to the front; agents: none
	Budget time.Duration    // the longest gopls is waited for: past it, TimedOut; 0 = wire.DefaultBudget
	// Seen (hover) is the text the tab shows: the sha256 of the disk bytes
	// it last read. Answered only on a walk that holds those bytes.
	Seen workspace.Blob
}

// Pos is a position in the worktree.
type Pos struct {
	Path      string // root-relative slash path; absolute: inside the root, or a file under the answering gopls's GOROOT or GOMODCACHE (an External file asked from)
	Line, Col int    // 1-based; Col in bytes
}

// Hit is one answer location.
type Hit struct {
	index.Hit
	Stale    bool // freshness not proved; classed as code, Classified false
	External bool // absolute Path under GOROOT/GOMODCACHE, read-only; no class
	// Lib is where an External file is from, in import-path words
	// ("net/http · go1.25.1", "github.com/x/y@v1.2.3"): set only for a
	// file under the roots of the gopls that answered (Answer.GoRoot,
	// ModCache). In-process only (wire.LookupHit.Lib).
	Lib         string
	Unconverted bool // Col is gopls's UTF-16 column: the client could not check it (R64a); also Stale, but for an External hit or an import spec finish proved (importOf)
	PkgName     bool // a Stale unaliased import spec at the hit, not proved (importSpec): the walk's word
	// Disk is the file's bytes in the snapshot (R49b): zero for an External hit.
	Disk workspace.Blob
	// Fed is the revision of the unsaved buffer gopls was fed (Request.Dirty); 0: none;
	// -1: unsaved but not fed (too large, or the send refused), so gopls read the disk;
	// FedMoved: counted in disk bytes newer than the snapshot's, which no one checks.
	Fed int64
}

// Result is a lookup's answer.
type Result struct {
	Workspace  workspace.ID
	Kind       Kind
	Layer      index.Layer // LayerLanguageServer or LayerIndex; "" = none (Fallback says why)
	Fallback   string      // "" when the preferred layer answered; else why not
	TimedOut   bool        // gopls gave no answer within Budget: not ready, no hits (NoteNotReady)
	Build      string      // gopls: the configuration it covers, "darwin/arm64 tags=..."
	Counts     [index.NumGroups]int
	Hits       []Hit     // grouped, then path, line, column
	Notes      []string  // one per reason
	NotCovered int       // Go files gopls does not load by rule (Refs); a note per rule
	Checked    time.Time // the snapshot used for guard, classes and freshness
	Truncated  bool      // the per-group limit cut
	Partial    bool      // part of the scope not covered: Dropped and NotCovered say which
	Dropped    int       // gopls hits dropped by the guard
	Stale      bool      // any Hit.Stale, or the answer as a whole not proved fresh
	Changed    bool      // the worktree boundary moved, or the text fed to gopls did: no hits; refresh
	Asked      int64     // gopls: the revision fed of the file asked in (Request.Dirty); 0: it read the disk; -1: unsaved, not fed (gopls read the disk)
	Outside    int       // of Dropped, those outside the worktree (R75)
}

// Service answers lookups for one workspace.
type Service interface {
	Lookup(ctx context.Context, r Request) (*Result, error)
}

// Fast is a Service that may answer a definition at a position from the
// last snapshot, before walking (LookupFast).
type Fast interface {
	Service
	// LookupFast is Lookup, answered from Last when the question is quiet
	// (a Last, the asked file in the root, saved, its disk bytes Last's) and
	// gopls gives one hit, not moved: then confirm checks it against a
	// fresh walk. Else the answer is Lookup's and confirm nil.
	LookupFast(ctx context.Context, r Request) (res *Result, confirm Confirm, err error)
}

// AsIs is an Answerer that answers a definition from what gopls holds,
// sending it nothing (LookupFast's first leg); it refuses when gopls does
// not hold snap's Go files as last sent (the question then walks first).
type AsIs interface {
	DefinitionAsIs(ctx context.Context, at Loc, snap *workspace.Snapshot) (Answer, error)
}

// Confirm walks and checks a fast answer: same, no Go-relevant file
// changed since its snapshot; else res is the answer asked again.
type Confirm func(ctx context.Context) (res *Result, same bool, err error)

// Request errors (before any layer runs).
var (
	ErrBadRequest = errors.New("bad lookup request")
	ErrOutside    = errors.New("position outside the worktree")
)

// Loc is a location the Answerer takes or gives.
type Loc struct {
	Path        string // absolute realpath
	Line, Col   int    // 1-based; Col in bytes
	Unconverted bool   // answers only: Col is gopls's UTF-16 column (goplsclient ColumnsUnconverted)
	Outside     bool   // questions only: Path is an External file, asked by the snapshot's worktree
}

// Answer is the front's answer.
type Answer struct {
	Locs  []Loc  // as computed; never mapped or dropped by the front
	Build string // GOOS/GOARCH/tags of the view; "" = unknown
	// Unfed counts Go files gopls may read that the snapshot leaves out
	// (gitignored, over workspace.MaxFile), counted at each query: their
	// edits never reach gopls (R49b). UnfedDirs counts the collapsed
	// untracked folders the snapshot did not list: Go files in them are
	// not counted in Unfed. Gitignored folders are not counted at all.
	Unfed     int
	UnfedDirs int
	// GoRoot and ModCache are `go env GOROOT GOMODCACHE` as the gopls that
	// answered sees them (its environment and folder, read once per gopls
	// start), real paths; "" unknown. A location under one is External.
	GoRoot, ModCache string
	GoVersion        string // `go env GOVERSION` there, "go1.25.1"; "" unknown
	// Others are the files (absolute) whose unsaved text another editor of
	// the process had fed gopls while it answered: it counted there in text
	// the asker never saw. Hits there, or all if asked there, are FedMoved.
	Others []string
}

// Answerer is the gopls side: the front (note 16 §12). Each query first
// tells gopls of the Go files that changed in snap, the caller's snapshot
// of the worktree holding at.Path.
type Answerer interface {
	Definition(ctx context.Context, at Loc, snap *workspace.Snapshot) (Answer, error)
	References(ctx context.Context, at Loc, snap *workspace.Snapshot) (Answer, error) // declarations included
}

// Implementer is an Answerer that also answers implementations: an
// interface's concrete types, a concrete type's interfaces. KindImpl
// without one says ErrOff.
type Implementer interface {
	Implementations(ctx context.Context, at Loc, snap *workspace.Snapshot) (Answer, error)
}

// Hoverer answers gopls's plain hover text ("" none) as AsIs answers a
// definition: sending nothing, refusing unless gopls holds snap as sent.
type Hoverer interface {
	Hover(ctx context.Context, at Loc, snap *workspace.Snapshot) (string, error)
}

// HoverSender is a Hoverer that may first send snap, never starting gopls.
type HoverSender interface {
	HoverSend(ctx context.Context, at Loc, snap *workspace.Snapshot) (string, error)
}

// Hovers is a Service answering a hover at r.Pos: gopls's text, or "" and
// why (for logs); err is a request's or the context's error.
type Hovers interface {
	LookupHover(ctx context.Context, r Request) (text, why string, err error)
}

// The front's errors (note 16 §12). A RetryError matches ErrRetry.
var (
	ErrOff      = errors.New("gopls off for this repo")
	ErrRetry    = errors.New("gopls restarting")
	ErrNoFolder = errors.New("not in a Go module")
	ErrNoIdent  = errors.New("not a Go identifier here (comment or string?)")
	// ErrElsewhere: another editor holds this repo's gopls (R49a). The
	// Service answers by name from the index then, this the Fallback.
	ErrElsewhere = errors.New("lookup is served by the other window on this repo")
	// ErrIndexOnly: this editor's lookups are set to the index alone
	// (lookup/front ModeIndex): search only, refs and def refuse; other
	// editors may use gopls.
	ErrIndexOnly = errors.New("search only in this editor (gopls is off)")
)

// NoteNotReady starts the answer of a lookup whose Budget ran out.
const NoteNotReady = "gopls not ready"

// NoteCandidates follows a by-name Refs that gopls was not asked: its hits
// are the name's definitions, for the caller to pick one.
const NoteCandidates = "references come from gopls only: these are the definitions; ask for one (pkg.Name or T.Name)"

// NoteRefsElsewhere is the Fallback of references while another process
// holds gopls (ErrElsewhere): the hits, if any, are the name's definitions.
const NoteRefsElsewhere = wire.NoteRefsElsewhere

// NoteLookupsOff answers every lookup of an editor whose lookups are off
// (lookup/front ModeOff).
const NoteLookupsOff = "lookups are off in this editor"

// NoteFolder answers a lookup by name or position in a folder outside any
// git worktree (workspace.OpenFolder): there, only search answers.
const NoteFolder = "no symbol lookups here (not a git worktree): search only"

// A definition click that walked first (LookupFast) ends its answer's
// notes with why: NoteWalked+"gopls not running", "gopls loading",
// "unsaved buffer", "several places", "package name" (one place, an unaliased
// import spec importSpec could not prove: Hit.PkgName), NoteWalkedElsewhere
// (the index answered: another process holds gopls), or NoteWalkedOther
// (any cause not proved). A fast answer adds none, and so does an answer
// with no Layer (nothing walked); gopls's own answer drops a gopls state
// word (no longer true), and an answer by name has none (NoteByName).
const NoteWalked, NoteWalkedOther = "walked: ", "walked: other"

// NoteWalkedElsewhere: the walk met ErrElsewhere; the index answered by name.
const NoteWalkedElsewhere = NoteWalked + "gopls elsewhere"

// NoteWalkedLoading: gopls has not loaded the worktree yet.
const NoteWalkedLoading = NoteWalked + "gopls loading"

// NoteByName is the Fallback of a definition click answered by name from
// the index (LookupFast) while gopls does not hold the worktree, " · " and
// the moved first after it when moved; no word about gopls and no walk word
// (whether gopls starts is not known when shown: the warm may start it, or
// the cap, a stop or a crash's backoff refuse). The next click asks gopls.
const NoteByName = "by name"

// ByName begins every NoteByName Fallback (lookup/serve's warm matches it).
const ByName = NoteByName

// NotAsIs: DefinitionAsIs did not ask, and the click walks first; Why is
// its note's word ("gopls loading", "unsaved buffer", ...).
type NotAsIs struct{ Why string }

func (e *NotAsIs) Error() string { return NoteWalked + e.Why }

// RetryError is ErrRetry with its reason: "restarting", "crashed", "hung".
type RetryError struct{ Reason string }

func (e *RetryError) Error() string        { return "gopls " + e.Reason }
func (e *RetryError) Is(target error) bool { return target == ErrRetry }

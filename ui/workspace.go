// Package ui is the editor's window above the text view: two panes (a file
// and the review document of the change), the comment box and tray, the send
// action with its delivery states, and a strip that always says which keys
// do something now. It draws through package port and imports no UI toolkit.
//
// Everything a pane shows of a text is a view.Editor; everything it knows of
// an agent goes through agentport.Port. See DECISIONS.md.
package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/closegate"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/fileid"
	goidpkg "github.com/somefunprojects/kaagaz/internal/goid"
	"github.com/somefunprojects/kaagaz/internal/posixpath"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/review/gitobj"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/view/syntax"
	"github.com/somefunprojects/kaagaz/wire"
)

// DirEntry is one entry in a directory listing returned by Config.ReadDir.
type DirEntry struct {
	Name string
	Dir  bool
}

// Config is what a Workspace is made of. Everything in it is the caller's
// choice: where files live, where comments and marks are kept, and which
// agent connection is behind Port.
type Config struct {
	// Root is the workspace directory (absolute); files are named by their
	// slash-separated path under it.
	Root string
	// RootCanonical: the caller has already spelled Root as the disk does
	// (symlinks resolved, each component as its directory lists it; embed's
	// comments.Canonical): file identity does not list Root's ancestors
	// again (fileid.NewCanonical). False, Root is spelled at New.
	RootCanonical bool
	// Remote reports that Root and Store live on another machine. When true
	// (or when Store is non-local), local disk probes (fileid, gitTop,
	// os.ReadDir, filepath.EvalSymlinks) are never called on Root.
	Remote bool
	// ReadDir lists a directory for breadcrumb dropdowns when set.
	// When nil and not Remote, os.ReadDir is used.
	ReadDir func(ctx context.Context, dir string) ([]DirEntry, error)
	// ReviewLoad, when set, loads the review change set and workspace facts
	// remotely instead of calling changeset.Load and wsfacts.Gather locally.
	ReviewLoad func(ctx context.Context, base string, opts changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error)
	// ReviewMoved, when set, checks whether the remote working tree changed
	// since cs was loaded (R61) instead of calling cs.Moved locally.
	ReviewMoved func(ctx context.Context, cs *changeset.ChangeSet) (string, error)
	// Blame, when set, runs whole-file git blame at HEAD remotely where the
	// files live instead of invoking local git.
	Blame func(ctx context.Context, path string, maxBytes int64, wantText bool, prevHead, prevBlob string) (*gitlist.Blame, error)
	// ReviewBase, when set, was formerly called by HELLO before the first
	// review load; HELLO no longer calls it (2026-12-04 ruling).
	ReviewBase func(ctx context.Context, sessionHead string) (string, error)
	// Base is a commit (or tree) read from the repository (source B),
	// complete only as far as the repository is honest, and the review
	// title says so.
	Base  string
	Store filestore.Store
	Font  port.FontSpec
	Book  *comments.Book
	Marks reviewdoc.Store
	Port  agentport.Port
	// Poke, if set, makes the stand-in agent change its work again (F2):
	// a demo of marks lapsing. paths are the files open in the editor.
	Poke func(paths []string) error
	// Strict makes a panic inside the workspace propagate (tests). Without
	// it a panic is logged, counted and shown, and the window stays up, so
	// that typed text is not lost with the process.
	Strict bool
	// MadeOnHost says New is called on the host's UI goroutine: until the
	// first Frame, that goroutine is the UI goroutine (onUI), so a host call
	// before any frame (Open, DocumentOf) names without the disk. New's own
	// work (the file to open, named on disk) is done before it counts.
	// OpenLoop sets it; embed, which makes the workspace off the host's
	// thread, does not, and runs its calls inside EnterUI instead. Without
	// it, a host call before the first Frame outside EnterUI is out of the
	// port's contract (port.Client; manager ruling 2026-11-27): the armed
	// guard reports it ("host thread unknown", hostCall).
	MadeOnHost bool
	// OnPanic, if set, is told of a panic in the workspace's own code (its
	// UI goroutine's entry points under guard, the goroutines it starts)
	// instead of the log and the strip: the host reports it and stops
	// (embed, R100). A panic in a foreign call that becomes that call's
	// error (shield) is not told here. Not with Strict. Close may wait for
	// it: it must not wait for the UI goroutine or call Close.
	OnPanic func(what string, r any, stack []byte)
	// OnServiceDown, if set, is told of a panic in a smart layer the
	// workspace runs for itself (the review's load and its tree look): the
	// layer's features go absent with one line, the editor runs on
	// (R100, front's ruling). nil: logged and noted. Close may wait for
	// it: it must not wait for the UI goroutine or call Close.
	OnServiceDown func(service, what string, r any, stack []byte)
	// SolidCaret keeps every caret from blinking, whatever theme a host
	// sets (view.Theme.SolidCaret): the scenario rig's frames.
	SolidCaret bool
	// OpenElsewhere, if set, takes a reference the user follows (alt-enter
	// on PATH:LINE in the file pane) that is not a file of this workspace,
	// or any reference when the user asks for elsewhere (alt-shift-enter):
	// the host shows it in its own UI. Called on the UI goroutine; it must
	// return quickly. The Ref is unchecked when outside the workspace.
	OpenElsewhere func(wire.Ref)
	// Layout is how the window is divided; the zero value is the split
	// window, LayoutFile a narrow side pane.
	Layout Layout
	// TabMarks: every code view draws its tabs, read at paint (R123; CmdToggleTabMarks).
	TabMarks bool
	// QuestionWait is how long an agent's question (a permission request)
	// waits for the person before dt declines it and the strip says so.
	// Zero means DefaultQuestionWait; negative, never.
	QuestionWait time.Duration
	// Quit ends the program as its close does once the close prompt is
	// answered (closing.go: the save key once saved, or discard); nil where the workspace
	// does not own the program (an embedded view's host closes it).
	Quit func()
	// SaveWait bounds each save of SaveDocs (a close's Save all); zero is
	// DefaultSaveWait.
	SaveWait time.Duration
	// Gate is the editor's close gate (R98, closegate.Gate): every delivery
	// that may change a buffer or write a file passes it. nil: the
	// workspace makes its own (the standalone window); a host that has
	// input of its own to gate (embed) passes the one it uses.
	Gate *closegate.Gate
	// HostKeys are the keys the host keeps while the workspace has the
	// keyboard (an embedding harness's shortcuts): they never reach the
	// workspace, so the key strip does not offer them (hints).
	HostKeys []port.Stroke
	// Keys is the commands' keys in a host (HostKeymap); nil means the
	// standalone keymap. SetCapture makes the standalone one live instead.
	Keys *Keymap
	// Window is the keys of a window of its own (dt -keys: WindowKeymap);
	// nil means StandaloneKeymap. It is the standalone keymap: live without
	// Keys, and while a host captures the keys.
	Window *Keymap

	// BaseRef, if set, is the name whose id the caller read through refs
	// and gave as Base: the claim says so (R23). NoBase, if set, is why
	// there is no Base to give: there is then no review.
	BaseRef, NoBase string
	// AutoBase, when true (and Base == ""), computes the
	// review's base at each load as the merge base of HEAD and the repository's
	// default branch via review/gitlist, off the UI thread (R25a).
	AutoBase bool

	// HostSaysOpen: the host says in its own line what the Book holds at
	// open (embed's session line): New does not say it again.
	HostSaysOpen bool

	// BookPending, when set, says why Book stands in for the comments' own
	// (embed: the host's Book is still held by the editor closing before
	// this one). Drafts are kept in it; sending waits and says this line,
	// until AdoptBook brings the Book in or SetBookPending("") gives up.
	BookPending string

	// Reserve names the tabs a session puts back (session.go), in their
	// order: each takes the first places in the strip, before every other
	// tab, whenever it becomes a tab.
	Reserve []string
}

type paneID uint8

// The panes: the two sides (tabs.go; their values index Workspace.sides),
// the comment box, the input slot.
const (
	paneLeft paneID = iota
	paneRight
	paneComposer
	paneNone
	paneInput // the input slot's box (find.go)
)

// tab is one open file: its document, and its file tab's editor. The
// document is held while a file tab shows it (fileTab) or a list does
// (holds, buffers.go); a file nothing holds is closed (sweep).
type tab struct {
	path  string // under Root, slash-separated
	doc   *view.Document
	ed    *view.Editor
	holds int // lists (results, and the review's code view) that show it
	// placed: a request (a host's or agent's open, a jump) put its caret,
	// so a session's PutBack does not (line 1 too, where it looks untouched)
	placed      bool
	rawMarkdown bool // per-tab Markdown Raw Source toggle (false => Prose Mode by default)
	// what poll last saw of the file, to notice a save or a merge
	seen     filestore.Hash
	lastNote string
	saved    buffer.Rev
	// entryAsked: its document's entry (R108: its identity) is being, or
	// was, resolved for a file that was not on disk when read (noteEntries);
	// entryMoved: its path led elsewhere at the last look (lookEntry)
	entryAsked bool
	entryMoved bool
	// chg is its change marks: its own diff against the review's base
	// (changediff.go)
	chg chgState
	// sum is its text hashed as saved, at a revision (tabLoaded)
	sum tabSum
	// blameOpen: w.blame.openSeq when a view of it last opened (addTab)
	blameOpen uint64
}

// Workspace is the window's content: a port.Client. Its methods are for the
// UI goroutine; what happens elsewhere (the outbox, a review being loaded, a
// file changing) reaches it through flags and a wake-up.
type Workspace struct {
	// sess: the histories one person's undo order runs across (R51,
	// R52; history.Session): this workspace's documents, so workspaces
	// side by side (embedded panes, test scenarios) do not join or drop
	// each other's groups.
	sess *history.Session
	// undo is the window's one post-undo highlight slot: every editor and
	// list of the workspace shares it, and the next action ends it (Event).
	undo view.UndoSlot
	cfg  Config
	ids  *fileid.Names // which file a path names (rel); set by New
	libs libFiles      // outside files a lookup named, read-only (libfiles.go)
	tabs map[string]*tab
	// sides: the window's two sides and their tabs (tabs.go). cur is the
	// file the file side shows, mb the results the list side shows (nil:
	// the review); setCur keeps them so.
	sides [2]side
	cur   *tab
	rv    reviewPane
	comp  *composer
	ptr   pointerAt // the last pointer position, for its shape (pointershape.go)
	// inp is the one-line input slot (find.go), nil while closed; never
	// open with comp. lastFind is the last query typed into find this
	// session (not saved).
	inp        *input
	pasteAsk   any      // who had the keys when the paste being waited for was asked (keysHost); nil: none
	dropFor    *opening // a person's open under way: typing into the file left is dropped (opening.go)
	lastFind   string
	lastRepl   string // the last replacement typed into replace this session (replace.go)
	lastSearch string // the last text searched across files (search.go)
	// quick open (quickopen.go): the index's file list, the files shown
	// this session (most recent first), the last text typed
	files    fileIndex
	recent   []string
	lastOpen string
	// workspace symbols (symbol.go): the last text typed
	lastSymWS string
	// enterHeld: a physical key was pressed while a surface that takes the
	// keys was up and is not let go yet: once none is, that key (heldKey,
	// modifiers aside) does nothing (heldKeyEvent; find.go)
	enterHeld bool
	heldKey   port.Stroke
	modalHold // the close modal and what of heldKey it reads (modal.go)
	// imeNowhere: the input method's call in hand goes to no text (the
	// right-click menu or close modal took it); the gate's picture still follows it
	imeNowhere bool
	// ime is the window's one input-method gate (view/imegate.go): the
	// platform's picture of the text, whichever text has the keys.
	ime *view.IMEGate
	// gate is the close gate (R98, closegate.Gate; Config.Gate): input, the
	// jobs a frame runs, every document's flights and the multi-file
	// applies pass it; a close's check shuts it.
	gate      *closegate.Gate
	pathsFn   atomic.Pointer[PathsFunc]   // the file list it asks (any goroutine)
	symbolsFn atomic.Pointer[SymbolsFunc] // the workspace symbols it asks (any goroutine)
	renameFn  atomic.Pointer[RenameFunc]  // the Go rename service it asks (any goroutine)

	placed     bool // something placed the keys since New (setFocus): a session's kept side yields (PutKeysSide)
	hold       bool // a refusal held the code view's keys (holdKeys): see held
	keysOff    bool // keys are held off all code (R84 hold)
	again      bool // the hold is a comment key's "Try again" (codeMoved): that key may act again (run)
	winFocused bool
	// kside is the side with the keys (sides.go); bottom: the second side is
	// below the first, not to its right; reviewAt the side the review's tab
	// was last in (toReview).
	kside, reviewAt paneID
	bottom          bool
	split           float32 // the first side's share of the width (of the height, bottom)
	dragSplit       bool
	capture         paneID // the pane a pointer press went to, until release (or the jump that ends it: endPress)
	captureTab      *vtab  // the tab that held capture when capture is paneLeft/paneRight (cancelled if it leaves)
	jumped          bool   // a jump landed since the last first press: the rest of that click does nothing
	// keysCaptured: the host captures the keys (SetCapture, safe from any
	// goroutine); standalone is the keymap live then, and without Config.Keys
	// (keymap.go). captureSnap is the value snapshotted on the UI goroutine
	// (pinned for one Event or Frame while capturePinned is true) so the
	// keymap, reserved keys, key strip and liveKeys layers never disagree
	// mid-call.
	keysCaptured  atomic.Bool
	captureSnap   bool
	capturePinned bool
	standalone    Keymap
	// keysGen counts the changes of the live text table (SetCapture); the
	// editors' key layers (keys.go) take the new one at their next key.
	// layers is the compiled layers of generation layerGen.
	keysGen, layerGen int
	layers            map[keysKind]*view.KeymapLayer

	outbox      *agentport.Outbox
	outboxWatch atomic.Bool // a goroutine waits for the outbox to settle (idle.go)
	traySel     comments.ID
	// parked is the drafts left unfinished in the comment box (a click out
	// of it, esc, another view): their marks open them in the box again.
	parked map[comments.ID]bool
	// pressClosed is the draft the pointer press being handled took out of
	// the comment box: its mark, pressed, closes it (pressMark)
	pressClosed comments.ID
	sendPending bool
	sealing     bool // from the send's read of its files to its seal (finishSend)
	// sendBufs holds, for a send, the document of each draft's file
	// (sendFiles): a file with no tab is read for the send itself, off the
	// UI goroutine, and let go after the seal. No tab is opened for it.
	sendBufs *wsBuffers
	sendHeld []string
	sendWait map[string]bool // names sendFiles asked read and waits for
	msg      string
	msgAt    time.Time // on the frame clock: zero until a frame looks at it (noteUp)
	msgN     uint64    // notes said, so the same words said again are a change
	msgSend  uint64    // msgN of the last note the send said (sendNotes): a look's line waits behind it

	size   port.Point
	scale  float32
	shaper port.Shaper
	lay    layout
	cache  *view.ShapeCache
	uiFont port.FontSpec
	// codeSize is the one size (R78): what the next frame paints the code
	// at, Config.Font's until the keys change it. Config.Font.Size is kept
	// as the start cmd-0 gives back.
	codeSize float32
	now      time.Time

	wake atomic.Pointer[func()]
	// stopMarksWake ends the marks store's wake of this workspace (Close).
	stopMarksWake     func()
	reviewDirty       atomic.Bool
	frameLive         atomic.Int32 // 0: infer from Frame/SetWake; 1: host hidden/unattached; 2: live
	mu                sync.Mutex   // rvRes, resolvedBase, resolvedBaseLabel, rv.baseOverride/sessionHead, script results, panics
	rvRes             *rvResult
	resolvedBase      string     // last resolved review base hash (mu)
	resolvedBaseLabel string     // how resolvedBase was chosen (mu)
	gitRes            *gitResult // git's list before the first review (gitlistpane.go)
	treeRes           *treeLook
	chk               shownCheck // the shown review's own check (mu)
	bg                sync.WaitGroup
	rtext             reviewTexts // the review as text for the control channel, made off the UI goroutine (reviewtext.go)
	script            *player
	panics            int
	lastPanic         string
	panicNote         bool                     // a panic off the UI goroutine, not shown yet
	closed            bool                     // written under mu (control requests read it)
	jobs              []job                    // control requests waiting for the UI goroutine (mu)
	posted            []job                    // Post's, run at the top of Frame (runPosted; mu)
	views             map[string]wire.ViewInfo // views a host opened, by its ID (mu)

	// chgLook counts the times every file tab is to read its base again
	// (changediff.go): the window's return, a review load.
	chgLook uint64
	// blame holds the inline git blame state and per-file cache (blame.go).
	blame blameState

	// Files being read (see "loading files" below).
	names     map[string]*view.Document // the open tabs' documents by name, for Load and Unsaved off the UI goroutine (mu)
	entries   atomic.Int32              // entries being resolved (noteEntries): Busy
	rechecks  atomic.Int32              // open names being resolved again (recheck): Busy
	flights   map[string]*flight        // reads under way, by name (mu)
	checks    int                       // follows asking the store whether a file exists (mu)
	loaders   sync.WaitGroup            // the read goroutines and the closes of unwanted documents
	order     uint64                    // the asked numbers: requests to show a file and tabs share the one sequence (mu)
	kept      map[string]uint64         // Config.Reserve's places not taken yet (mu)
	modal     *closeModal               // the close modal, nil while closed (closemodal.go)
	notKept   error                     // what parkComposer could not keep (NotKept; mu)
	boxDoc    atomic.Pointer[typedBox]  // the comment box's text while it is open (UnsavedNow)
	pending   map[uint64]*place         // the requests to show a file not ended yet, by asked number (mu): their notes, esc, Close
	onScreen  uint64                    // the asked number of what is on screen: the request that showed it, or a fresh one when anything else did (UI goroutine)
	used      atomic.Uint64             // the person's uses of the screen: keys and text reaching a pane, a move of the keys to another tab (written on the UI goroutine)
	life      context.Context           // cancelled by Close (cause errClosed): the requests' I/O
	objMemo   *gitobj.Memo              // facts by git object id kept across this workspace's review loads (gitobj.Memo: keyed by content, R16, bounded); set in New, dropped with the workspace
	endLife   context.CancelCauseFunc
	uiG       atomic.Uint64                     // the goroutine of the last Frame: the host's UI goroutine (onUI)
	madeOn    uint64                            // the goroutine New ran on, when Config.MadeOnHost: the UI goroutine till a Frame (onUI)
	uiMu      sync.Mutex                        // guards ui0, ui0n, uiIn, leave0 (its own: onUI is asked under w.mu too)
	ui0       uint64                            // a goroutine inside a host call, in the one slot that needs no map (onUI; its depth ui0n > 0)
	ui0n      int                               // ui0's depth; ui0 changes only at 0
	uiIn      map[uint64]int                    // the other goroutines inside a host call (Frame, Event, EnterUI) -> depth (onUI)
	leave0    func()                            // leaves the slot (enterUI's leave for ui0: made once, no allocation per call)
	copying   int                               // reads of files for read-only copies in a multibuffer (mu)
	noteOwner any                               // the request whose "opening…" note is in the strip (UI goroutine)
	inRequest int                               // > 0 while a request shows its file, after shown (UI goroutine)
	reqAt     uint64                            // that request's asked number (UI goroutine)
	note      string                            // that note
	touches   uint64                            // the person's inputs so far: keys, typing, pointer presses, scrolls (UI goroutine)
	defFn     atomic.Pointer[DefFunc]           // the lookup cmd-click asks (definition.go)
	defFastFn atomic.Pointer[DefFastFunc]       // its answer-first definition (defconfirm.go)
	hoverFn   atomic.Pointer[HoverFunc]         // the hover a rest asks (hoverpop.go)
	openedFn  atomic.Pointer[func(path string)] // told a person's own open act on a .go file (SetOpened)
	defConf   *defConfirm                       // the confirm in flight, or its Stale mark (UI goroutine)
	doingFn   atomic.Pointer[DoingFunc]         // what the waiting line asks while a Go lookup waits (definition.go)
	waitTick  func() (<-chan time.Time, func()) // test hook for waitLine; nil uses time.NewTicker(time.Second)
	searchSvc atomic.Pointer[searchSvc]         // the search cmd-shift-F asks (search.go)
	nav       navState                          // back and forward (nav.go; UI goroutine)
	keys      uint64                            // the inputs by key alone (keys, typing, paste): moving on, for a definition (UI goroutine)
	defAt     *place                            // the newest definition request's place: the next one replaces it (UI goroutine)
	msgForms  []string                          // msg and shorter forms of it, while msg is forms[0] (sayForms; UI goroutine)
	inBg      *bgOpen                           // the newest request completed in the background, not shown yet (UI goroutine)
	bgByPath  map[string]bgOpen                 // per-file newest backgrounded open, keyed by path, cleared on show or tab close (UI goroutine)

	syntax *syntax.Service // token colours of the open files
	// hoverComment is the comment whose gutter mark or tray row the pointer
	// is on; caretComment the one whose mark is on the caret's line.
	hoverComment, caretComment comments.ID
	hoverChg                   chgHover  // hovered change triangle/bar (removedlines.go)
	defHover                   defHover  // cmd-hover underlined token (definition.go)
	hov                        hoverRest // the rest, its ask and the hover shown (hoverpop.go)
	// baseDoc is the review document whose base files the Book has
	// (attachBases); baseAttached tracks which paths of baseDoc were attached.
	baseDoc      *reviewdoc.Doc
	baseAttached map[string]bool
	trayHover    comments.ID

	box  boxState   // which comment boxes are open, and their texts (boxes.go)
	ag   agentWatch // the agent session's state and questions (agentwatch.go)
	host port.Host  // of the frame being painted

	bookVer atomic.Uint64 // moved on by every change of the Book ui makes
	// restoreSeen: per open buffer, the revision noticeRestores read to
	restoreSeen map[*buffer.Buffer]buffer.Rev
	bv          bookView // UI goroutine only
	bookReads   int      // Book.List calls, for the cost tests
	carried     int      // edits comment ranges were carried through, for the cost tests

	onChange func() // the host's (SetOnChange); UI goroutine
	lastSeen hostState
	inChange bool
	th       view.Theme           // what everything is painted with, resolved (SetTheme)
	thIssues []view.ContrastIssue // of th, from the check made when it was applied
	fonts    fontLoad             // th's font files handed to the frame's shaper (hooks.go, loadFonts)
	refAt    refMemo              // the reference under the caret, by revision and caret

	// the file header's crumbs (crumbs.go, R71)
	crumbRoot string // where they start: the repository's top once topKnown
	topKnown  chan struct{}
	// noFile mirrors emptyTab solely for tests (write-only in settle);
	// emptyTab backs w.cur while no real file tab exists, and hasFile mirrors
	// the tab list atomically (HasFile).
	noFile        *vtab
	emptyTab      *vtab
	hasFile       atomic.Bool
	dropdown      *dirList // the dropdown: open, or just closed (dirList)
	menuPressHeld bool     // the press that closed the right-click menu, taken to its release (menu.go)
	linkStatus    string   // remote link banner (SetLinkStatus; mu)
}

func isRemoteConfig(cfg Config) bool {
	return cfg.Remote
}

// New opens the workspace with the file open (a path under cfg.Root, or
// absolute inside it) in the file pane.
func New(cfg Config, open string) (*Workspace, error) {
	return NewContext(context.Background(), cfg, open)
}

func (w *Workspace) abortNew() {
	w.abortJobs()
	w.cancelLoads()
	w.endRequests()
}

// NewContext is New whose initial file read is cancelled when ctx ends.
func NewContext(ctx context.Context, cfg Config, open string) (*Workspace, error) {
	w, err := newWorkspace(cfg)
	if err != nil {
		return nil, err
	}
	// The first file is read through the same flight as every other open
	// (load.go's mechanism, below), but New waits for it: a workspace
	// made by New has a file in its pane. New is called before a window
	// runs frames (cmd/dt), so this wait freezes no window.
	name, err := w.rel(open)
	if err != nil {
		w.abortNew()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		w.abortNew()
		return nil, err
	}
	f, err := w.fetch(name, false)
	if err != nil {
		w.abortNew()
		return nil, err
	}
	stop := context.AfterFunc(ctx, f.cancel)
	<-f.read
	stop()
	w.land(nopHost{}, f)
	if f.err != nil {
		w.abortNew()
		return nil, f.err
	}
	if err := ctx.Err(); err != nil {
		w.abortNew()
		w.cfg.Book.Detach(f.tab.path)
		f.tab.ed.Close()
		f.tab.doc.Close()
		return nil, err
	}
	w.openTab(f.tab)
	w.setCur(paneLeft, w.fileTab(f.tab))
	w.hasFile.Store(true)
	w.finishNew()
	return w, nil
}

// NewEmpty makes the workspace with no file open (an embedded editor
// before its first Open; DECISIONS, "A workspace with no file"). While no
// real file tab exists, sides[p].tabs holds no placeholder and settle() keeps
// emptyTab on w.cur (and mirrored on w.noFile for tests) so w.cur is never
// nil. It reads nothing: the disk is asked by its loaders (gitTop) and opens.
func NewEmpty(cfg Config) (*Workspace, error) {
	w, err := newWorkspace(cfg)
	if err != nil {
		return nil, err
	}
	w.finishNew()
	return w, nil
}

// newEmptyTab creates the blank backing tab used for w.cur and painting the
// empty screen when no real file tab exists; never inserted into sides[p].tabs.
func (w *Workspace) newEmptyTab() *vtab {
	doc := view.NewDocument("", buffer.Options{})
	t := &tab{doc: doc, ed: w.newEditor(doc)}
	w.dressEditor(t, t.ed)
	return &vtab{kind: kindFile, file: t, ed: t.ed}
}

// HasFile reports whether a file is open as a tab: false while no real
// file tab is in any side (derived from the tab list in settle). Any goroutine.
func (w *Workspace) HasFile() bool { return w.hasFile.Load() }

// newWorkspace is what New and NewEmpty share: the workspace with no tab
// yet. It reads nothing on the caller's goroutine: where the crumbs start
// (gitTop) is found by a loader, and no file lands before it is (readFile
// waits for topKnown), so no crumb is drawn from a root not yet known.
func newWorkspace(cfg Config) (*Workspace, error) {
	if cfg.Store == nil {
		cfg.Store = filestore.Local{Poll: 300 * time.Millisecond}
	}
	if cfg.Book == nil || cfg.Marks == nil || cfg.Port == nil {
		return nil, errors.New("ui: Config needs a Book, a mark store and an agent Port")
	}
	w := &Workspace{
		cfg: cfg, tabs: map[string]*tab{}, names: map[string]*view.Document{}, flights: map[string]*flight{}, views: map[string]wire.ViewInfo{}, split: 0.5, capture: paneNone, reviewAt: paneRight,
		cache: view.NewShapeCache(), winFocused: true,
		syntax: newSyntax(), standalone: StandaloneKeymap(),
		sess: history.NewSession(),
	}
	w.syntax.SetOnPanic(w.ownerReport) // a scan's panic reaches the host (R100)
	w.gate = cfg.Gate
	if w.gate == nil {
		w.gate = closegate.New()
	}
	w.ime = view.NewIMEGate(w.imeLeaf)
	w.ime.Say = func(line string) { w.say("%s", line) }
	w.ime.Other = w.imeOther
	w.reserve(cfg.Reserve)
	if cfg.Window != nil {
		w.standalone = *cfg.Window
	}
	w.topKnown = make(chan struct{})
	if isRemoteConfig(cfg) {
		w.crumbRoot = path.Clean(filepath.ToSlash(cfg.Root))
		close(w.topKnown)
	} else {
		if cfg.RootCanonical {
			w.ids = fileid.NewCanonical(cfg.Root)
		} else {
			w.ids = fileid.New(cfg.Root)
		}
		w.crumbRoot = filepath.Clean(cfg.Root) // till the loader below finds the top
		w.loader("finding the repository's top", func() {
			defer close(w.topKnown)
			top, _ := gitTop(cfg.Root) // the disk is asked here, never at a frame
			w.post(func(port.Host) { w.crumbRoot = top })
		})
	}
	w.th = w.resolve(view.Theme{})
	w.codeSize, w.cfg.Font.Size = w.th.Code.Size, w.th.Code.Size
	w.thIssues = w.th.Check()
	w.uiFont = w.th.UI(view.StepSmall, 400)
	w.life, w.endLife = context.WithCancelCause(context.Background())
	w.objMemo = gitobj.NewMemo()
	return w, nil
}

// finishNew is the rest of New and NewEmpty once the file side has its tab:
// the review's tab, the outbox (batches sealed or held by an earlier run go
// out now, file or no file), the agent's watch.
func (w *Workspace) finishNew() {
	cfg := w.cfg
	review := &vtab{kind: kindReview}
	w.addTab(paneRight, review)
	w.setCur(paneRight, review)
	w.initReview()
	w.rv.off = reviewOff(cfg)
	w.chgLook = 1 // every file tab reads its base at its first poll (changediff.go)
	w.startOutbox()
	w.watchAgent()
	if w.rv.off == "" {
		w.reviewDirty.Store(true)
	} else {
		w.refreshReview()
	}
	if n := cfg.Book.TooLong(); n > 0 && !cfg.HostSaysOpen { // kept by another writer: shown whole, sent once shortened
		w.say("%d draft(s) over %s limit — shorten to send", n, sizeName(cfg.Book.MaxBody()))
	}
	if b, ok := cfg.Marks.(reviewdoc.Behind); ok {
		// a marks write that fails while nothing else happens wakes the
		// frame that says it (poll: "review marks not saved")
		w.stopMarksWake = b.OnFailure(w.wakeUp)
	}
	if cfg.MadeOnHost {
		w.madeOn = goid() // from here: New's own naming above asked the disk
	}
}

// startOutbox makes the outbox over the Book. Batches an earlier run sealed
// or held and never handed over go out now, in their order; what was being
// sent when that run stopped is Uncertain (the Book says so) and waits for
// the user.
func (w *Workspace) startOutbox() {
	// The outbox's goroutines are not ui's, but what they call of ui's is
	// guarded at that boundary (safety.go).
	w.outbox = agentport.NewOutbox(w.guardPort(w.cfg.Port), bookSink{w}, agentport.OutboxOptions{OnPanic: w.ownerReport, OnChange: func(d agentport.Delivery) {
		w.shield("delivery change", func() error {
			if d.State.Final() || d.State == comments.Uncertain {
				w.reviewDirty.Store(true)
			}
			w.bookChanged()
			return nil
		})
	}})
	if s, err := agentport.Active(context.Background(), w.cfg.Port); err == nil {
		for _, b := range w.cfg.Book.Batches() {
			if b.Delivery == comments.Sealed || b.Delivery == comments.Held {
				to := s.ID
				if b.Target != "" {
					to = agentport.SessionID(b.Target)
				}
				w.outbox.Send(b, to)
			}
		}
	}
}

// AdoptBook makes next the workspace's Book in place of the one that stood
// in for it (Config.BookPending): the drafts kept meanwhile move into next
// with their ids and places (comments.Book.TakeDrafts: once, never doubled),
// the open files' comments are placed from next, and the outbox works from
// next. The stand-in is the caller's to close. If next cannot take the
// drafts (its journal fails), nothing changes but the drafts it took (kept
// by id: a later AdoptBook passes them over) and the error is returned; the
// stand-in still holds every draft. UI goroutine.
func (w *Workspace) AdoptBook(next *comments.Book) error {
	old := w.cfg.Book
	if next == nil || next == old || w.closed {
		return nil
	}
	for name := range w.tabs {
		old.Checkpoint(name, nil) // the places the person sees
	}
	took, err := next.TakeDrafts(old)
	if err != nil {
		return err
	}
	// Nothing was sent from the stand-in (sending waits for the Book), so
	// its outbox holds nothing.
	w.outbox.Close()
	for name := range w.tabs {
		old.Detach(name)
	}
	w.cfg.Book, w.cfg.BookPending = next, ""
	for name, t := range w.tabs {
		if _, err := next.Attach(name, t.doc.Buf); err != nil && !errors.Is(err, comments.ErrAttached) {
			w.say("comments of %s could not be placed: %v", name, err)
		}
	}
	w.baseDoc = nil
	w.attachBases(w.rv.shown)
	w.bv.valid = false
	w.startOutbox()
	w.bookChanged()
	if len(took) > 0 {
		w.say("Restored %d draft(s) into session", len(took))
	}
	return nil
}

// SetBookPending says why sending waits (Config.BookPending); "" lets it go
// on the Book the workspace has. UI goroutine.
func (w *Workspace) SetBookPending(why string) { w.cfg.BookPending = why }

// SetLinkStatus sets or clears the remote connection status banner (e.g.
// "reconnecting, last heard 14:05" or "remote workspace gone") without
// disturbing open buffers or unsaved edits. Passing "" clears the banner.
// Safe to call from any goroutine.
func (w *Workspace) SetLinkStatus(line string) {
	line = display.SafeLine(line)
	w.mu.Lock()
	changed := w.linkStatus != line
	w.linkStatus = line
	w.mu.Unlock()
	if changed {
		w.wakeUp()
	}
}

// LinkStatus returns the current remote connection status banner, or "".
func (w *Workspace) LinkStatus() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.linkStatus
}

// Close stops the outbox and background work and closes the open files.
// The Book and the mark store are the caller's to close.
func (w *Workspace) Close() {
	if w.closed {
		return
	}
	w.abortJobs() // sets closed
	w.hoverEnd()  // its ask cancelled, never waited for
	w.endCheck()
	if w.stopMarksWake != nil {
		w.stopMarksWake()
	}
	if m := w.modal; m != nil {
		w.modal = nil
		for _, fn := range m.dones {
			fn(Outcome{Kind: OutcomeCancelled})
		}
	}
	w.cancelLoads()
	w.endRequests()
	// A comment being typed is kept as a draft: closing the window is not
	// "esc" (DECISIONS 7). It goes nowhere until the user sends it.
	w.keepComposed(nopHost{})
	w.unwatchAgent()
	w.outbox.Close()
	w.bg.Wait()
	w.closeBlame()
	for _, p := range w.results() {
		p.close()
	}
	for _, t := range w.tabs {
		if !discardedOverSave(t.doc) { // a hung save the person discarded is not waited for (R97)
			t.doc.WaitSave()
		}
		w.cfg.Book.Detach(t.path)
		for _, ed := range w.fileEditors(t) {
			ed.Close()
		}
		w.syntax.Forget(t.doc.Buf) // a scan still running stops
		t.doc.Close()
	}
	w.syntax.Close() // stops any remaining retry timers
	if v := w.emptyTab; v != nil {
		v.ed.Close()
		v.file.doc.Close()
	}
	if w.comp != nil {
		w.comp.ed.Close()
		w.comp.doc.Close()
	}
	if w.inp != nil {
		w.inp.ed.Close()
		w.inp.doc.Close()
		w.inp.closeOther()
	}
	w.closeFlows()
	w.rv.code.list.Close()
	w.rv.code.src.Close()
}

// rel turns a path the user gave into the workspace's name for it: the one
// identity of a file. The file system decides it (fileid: every spelling of
// one file, a case-folded one on macOS, an NFD one, a symlink, gives one
// name), so tabs, multibuffer documents, comments and the control channel,
// which all key by this name, see one file as one key.
func (w *Workspace) rel(p string) (string, error) {
	if w.isLib(p) { // an outside file a lookup named: its own real path
		return p, nil
	}
	if w.ids != nil && w.onUI() {
		return w.relNow(p)
	}
	return w.relDisk(p)
}

// relNow is rel on the UI goroutine, which never asks the file system
// (R102: the host's thread waits for it): the name fileid decided for p
// before (Names.Lookup: at a review's load, an Open's goroutine, a file
// list's walk, all off the UI goroutine), or p's own text inside the
// workspace. A path never named and spelled other than its directory
// spells it (another case, NFD, a link of its own) is taken by its text
// here (ui/DECISIONS.md, R102, Doubt).
func (w *Workspace) relNow(p string) (string, error) {
	if n, ok := w.ids.Lookup(p); ok {
		return n, nil
	}
	if n, ok := w.ids.Text(p); ok {
		return n, nil
	}
	return "", fmt.Errorf("%s is not inside the workspace %s", p, w.cfg.Root)
}

// namedThen calls fn with path's name on the UI goroutine: at once when
// it was named before (or names nothing on disk), else once the file system
// named it, off the UI goroutine (R102: identity is never decided from a
// path's text there; an other-case or linked spelling of an open file
// finds its tab). Busy meanwhile.
func (w *Workspace) namedThen(path string, fn func(name string, err error)) {
	if w.ids == nil || !w.onUI() {
		fn(w.rel(path))
		return
	}
	if n, ok := w.ids.Lookup(path); ok {
		fn(n, nil)
		return
	}
	w.mu.Lock()
	w.checks++
	w.mu.Unlock()
	w.spawn("naming a path", func() {
		name, err := w.relDisk(path)
		w.postDone(w.checkDone, func(port.Host) {
			fn(name, err)
		})
	})
}

// onUI reports whether the caller is the host's UI goroutine, where rel
// names without the disk (relNow) and Load refuses to wait (R102 names,
// front's design 2026-11-27). It is, in this order:
//   - a goroutine inside a host call now: Frame, Event, or a caller that
//     runs the workspace's methods for the host (EnterUI: embed's view
//     jobs), per goroutine and for that call only: an Event sent from
//     another goroutine marks it while it runs, never after;
//   - the goroutine of the last Frame: frames come from the host's UI
//     thread only, so its calls outside Frame and Event (Open, DocumentOf,
//     CheckDisk) are the UI goroutine's;
//   - before any Frame, the goroutine that made the workspace, when its
//     maker says that is the host's (Config.MadeOnHost: OpenLoop).
//
// Out of the port's contract, not covered: a host whose frames come from
// changing goroutines and which calls the workspace outside Frame and Event
// on yet another goroutine; and a host that calls it before its first Frame
// outside EnterUI on a workspace made without MadeOnHost (hostCall reports
// that one in tests).
func (w *Workspace) onUI() bool {
	g := goid()
	if u := w.uiG.Load(); u != 0 {
		if u == g {
			return true
		}
	} else if w.madeOn != 0 && w.madeOn == g {
		return true
	}
	w.uiMu.Lock()
	defer w.uiMu.Unlock()
	return (w.ui0n > 0 && w.ui0 == g) || w.uiIn[g] > 0
}

// enterUI marks the calling goroutine as inside a host call until leave
// runs (onUI); marks nest, per goroutine. The usual case (one goroutine,
// the host's, in a call at a time) takes the slot: no map and no
// allocation (review round 2: a Frame's marks cost 3.8 µs and 3
// allocations).
func (w *Workspace) enterUI() (leave func()) {
	g := goid()
	w.uiMu.Lock()
	defer w.uiMu.Unlock()
	if w.ui0n == 0 || w.ui0 == g {
		w.ui0 = g
		w.ui0n++
		if w.leave0 == nil {
			w.leave0 = func() {
				w.uiMu.Lock()
				if w.ui0n > 0 { // a leave called twice ends the mark, never owes one (as the map's)
					w.ui0n--
				}
				w.uiMu.Unlock()
			}
		}
		return w.leave0
	}
	if w.uiIn == nil {
		w.uiIn = map[uint64]int{}
	}
	w.uiIn[g]++
	return func() {
		w.uiMu.Lock()
		if w.uiIn[g]--; w.uiIn[g] <= 0 {
			delete(w.uiIn, g)
		}
		w.uiMu.Unlock()
	}
}

// hostCall is said first by the host's calls outside Frame and Event that
// name a path (Open, DocumentOf, CheckDisk, CloseFile, Opening.Show). The
// port's contract (manager ruling 2026-11-27): before the first Frame the
// workspace knows the host's thread only when it was made there
// (Config.MadeOnHost) or the call runs inside EnterUI; a host that calls
// one of these before its first Frame otherwise is out of contract (the
// call takes its goroutine for another one and names on the disk). With
// the guard armed (tests), such a call is a hit ("host thread unknown"),
// whatever it then touches.
func (w *Workspace) hostCall(call string) {
	if !diskguard.Armed() || w.ids == nil || w.uiG.Load() != 0 || w.madeOn != 0 || w.onUI() {
		return
	}
	diskguard.HostUnknown(call)
}

// EnterUI tells the workspace that the calling goroutine runs the host's
// UI-thread work until leave runs: a caller that runs the workspace's
// methods for the host outside Frame and Event (embed's view jobs,
// client.run, before the workspace's own Frame or Event). Until told, rel
// takes that goroutine for another one and names on the disk (R102: never
// on the host's thread). See onUI.
func (w *Workspace) EnterUI() (leave func()) { return w.enterUI() }

// relDisk is rel asking the file system: off the UI goroutine.
func (w *Workspace) relDisk(p string) (string, error) {
	if w.isLib(p) {
		return p, nil
	}
	if w.ids != nil {
		n, err := w.ids.Name(p)
		if err != nil && filepath.IsAbs(p) { // spelled through a link (R73)
			n, err = w.ids.Name(fileid.Real(p))
		}
		if err != nil {
			return "", fmt.Errorf("%s is not inside the workspace %s", p, w.cfg.Root)
		}
		return n, nil
	}
	rel, ok := posixpath.Rel(w.cfg.Root, p, false)
	if !ok {
		return "", fmt.Errorf("%s is not inside the workspace %s", p, w.cfg.Root)
	}
	return rel, nil
}

// storePath joins w.cfg.Root and workspace-relative rel for Config.Store calls.
// For remote workspaces (w.ids == nil) it preserves ".." segments without
// calling filepath.Join / filepath.Clean so the remote store evaluates symlinks
// before "..".
func (w *Workspace) storePath(rel string) string {
	if w.isLib(rel) { // an outside file's name is its path (libfiles.go)
		return rel
	}
	if w.ids == nil {
		return posixpath.Join(w.cfg.Root, rel)
	}
	return filepath.Join(w.cfg.Root, filepath.FromSlash(rel))
}

// ---------------------------------------------------------------- loading files
//
// A file not open yet is read off the UI goroutine: a store may be slow (a
// network file system, a hung disk, a remote worktree) and the window keeps
// painting and taking keys meanwhile. Every way to open a file goes through
// one mechanism, a flight per name:
//
//   - fetch starts the read on its own goroutine, or joins the one under way
//     for that name: two requests for a file being read are one read.
//   - When the read ends, its result is posted to the UI goroutine (the jobs
//     queue the control requests use, run at the next frame) and land
//     installs the tab there, at the place of the earliest request that
//     asked for it (tabs appear in the order asked). Who asked then gets the
//     tab, or the error, on the UI goroutine: openThen's continuation (keys,
//     the hooks, jumps), Load's return (callers off the UI goroutine: control
//     requests, embed), or the code view's rebuild.
//   - While a file loads the pane keeps showing the file it showed, with the
//     keys; the hint strip says "opening PATH…". There is no empty tab.
//   - A read nobody wants any more (every requester cancelled) is cancelled
//     (its context), and if it ends anyway its document is closed, not
//     installed.
//   - A jump (to a line, a comment, a review item) is the continuation of
//     its open: the selection lands after the file does.
//   - Close cancels every read; a read that ends after Close closes its
//     document and installs nothing. Close does not wait for reads (a hung
//     store would hang the window's close); the goroutine ends when the
//     store's Read returns.
//   - Errors reach the user as before: the message strip for keys and jumps,
//     the returned error for Load, Open's error for a path outside the
//     workspace.

// flight is one read of a file.
type flight struct {
	name   string
	cancel context.CancelFunc
	want   int  // requesters still waiting (w.mu)
	keep   bool // a multibuffer wants it whatever happens (w.mu)
	// tabs: the asked numbers of the requesters whose file becomes a tab
	// when it lands; it goes at the earliest (w.mu)
	tabs map[uint64]struct{}
	// the read: doc, rerr and real are set before read is closed. real is
	// the file's name as the file system gives it (fileid, asked by the
	// read off the UI goroutine), when that is not name: the spelling asked
	// was a link's, another case's (R102: the UI goroutine names by what
	// was named before, or by text; the read decides, before any tab).
	read     chan struct{}
	readOnce sync.Once // read is closed once, by closeRead only
	doc      *view.Document
	rerr     error
	real     string
	// followers: reads of other spellings that named the same file while
	// this one read it (readFile): they read nothing and end with this
	// one's outcome (R96: one read per file); leader: the one a follower
	// follows. The read is let go only when neither it nor any follower
	// is wanted (drop). w.mu.
	followers []*flight
	leader    *flight
	// ctx is the read's; open: it read nothing, its file being open in a
	// tab by the name it found (land takes that tab; if it closed
	// meanwhile, the file is read after all)
	ctx  context.Context
	open bool
	// also: an open file's name that is another name of this one's file
	// (a hard link: two documents, R108): land says so
	also string
	// the outcome: tab or err, set once, before done is closed
	once sync.Once
	done chan struct{}
	tab  *tab
	err  error
	// UI goroutine
	then []func(h port.Host, t *tab, err error)
}

var (
	errClosed   = errors.New("the editor window closed")
	errUnwanted = errors.New("no one wants the file any more")
	errLoading  = mbuf.ErrLoading // a read under way: the multibuffers tell it from a failure
)

// fetch starts reading name, or joins the read under way. It returns nil,
// nil if name is open already. Any goroutine.
func (w *Workspace) fetch(name string, keep bool) (*flight, error) {
	return w.fetchAt(name, keep, tabNow)
}

// tabNow is fetchAt's n for a tab claimed at the next place.
const tabNow = ^uint64(0)

// fetchAt is fetch for a requester whose file becomes a tab at asked number
// n when the read lands (openTabAt; 0: no tab, a lookup's).
func (w *Workspace) fetchAt(name string, keep bool, n uint64) (*flight, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil, errClosed
	}
	if w.names[name] != nil {
		// open in a tab by that name: shown at once, as switching to an
		// open file always is; the name is resolved again off the UI
		// goroutine, and if it leads to another entry now (a folder swapped
		// for a link since), that entry opens as its own document (recheck).
		// A save of this one goes only to its own entry regardless (A).
		w.recheck(name)
		return nil, nil
	}
	// Every other open resolves first (R108). A request is filed under its
	// spelling only while it resolves (one of the same spelling then joins
	// it, the same answer at the same moment); resolved, it goes by its
	// entry (readFile).
	// a multibuffer that waits for the file (keep) is not a requester of
	// a tab: the file is read for it whatever happens, and is no tab of
	// the person's unless someone else asks (land)
	if n == tabNow {
		w.order++
		n = w.order
	}
	f := w.flights[name]
	if f == nil {
		ctx, cancel := context.WithCancel(context.Background())
		f = &flight{name: name, cancel: cancel, ctx: ctx, tabs: map[uint64]struct{}{}, read: make(chan struct{}), done: make(chan struct{})}
		w.flights[name] = f
		w.loader("file read", func() { w.readFile(ctx, f, false) })
	}
	if keep {
		f.keep = true
		return f, nil
	}
	f.want++
	if n != 0 {
		f.tabs[n] = struct{}{}
	}
	return f, nil
}

// readFile reads f's file (again: a second time for f, its first having
// found the file open and that tab closed before it landed).
func (w *Workspace) readFile(ctx context.Context, f *flight, again bool) {
	if err := ctx.Err(); err != nil {
		w.finishRead(f, err)
		return
	}
	select {
	case <-w.topKnown: // no file lands before the crumbs' root is known (newWorkspace)
	case <-ctx.Done():
		w.finishRead(f, ctx.Err())
		return
	}
	// The name is asked of the file system now (fileid resolves every path
	// anew, R108: a document is its directory entry, resolved now). The
	// file is read, and its document saves, by that name.
	read := f.name
	f.real = "" // a read again resolves again: nothing of an earlier resolution stands
	var open []string
	if w.ids != nil {
		late := func() { // never a hang (R108): past the bound, a plain error
			w.finishRead(f, fmt.Errorf("cannot resolve %s", shortPath(f.name)))
		}
		r, ok := w.resolveWithin(f.name, late)
		if !ok {
			return // the bound passed first: the request ended with late's error
		}
		w.mu.Lock()
		f.real, read = r, r // its entry: the tab's key, and the flights' from now
		if g := w.flights[r]; g != nil && g != f && !g.settled() && g.leader == nil {
			// an entry being read already: this request follows it (R96: one
			// read per file) and leaves the flights: nothing follows a
			// follower (one level; a chain of them hung)
			g.followers = append(g.followers, f)
			f.leader = g
			w.forget(f)
			w.mu.Unlock()
			return
		}
		if !again && w.names[r] != nil {
			// that entry is open in a tab: that tab, nothing read (R108: two
			// paths are one document when they resolve to one entry)
			f.open = true
			f.closeRead()
			w.mu.Unlock()
			w.queueLand(f)
			return
		}
		if w.flights[r] == nil {
			w.flights[r] = f // to be read: by its entry from now (a request that resolves to it joins)
		}
		for name := range w.names {
			open = append(open, name)
		}
		w.mu.Unlock()
	}
	// a panic in the store is this read's error: the flight still ends
	// a save goes only to the folder and entry opened: the document's
	// held folder (R109) and its save record's entry, checked by the store (R106)
	store := w.cfg.Store
	err := w.shield("file read", func() (err error) {
		if w.isLib(read) { // an outside file: still where the lookup found it, at every read
			if err := libStill(read); err != nil {
				return err
			}
		}
		f.doc, err = view.OpenDocument(ctx, store, w.storePath(read), buffer.Options{})
		if err == nil {
			if w.isLib(read) {
				f.doc.SetFixed(libReadOnly) // before anything shows it
			}
			f.doc.Hist.SetSession(w.sess)
			f.doc.SetOnPanic(w.ownerReport) // its saves, reloads and merges report to the host (R100)
			f.doc.SetGate(w.gate)           // R98: its saves, reloads and merges start through the close gate
		}
		return err
	})
	if err == nil && w.ids != nil && f.doc.OnDisk() && !w.isLib(read) { // an outside file has no workspace entry
		w.ids.LearnLinks(filepath.Dir(w.storePath(read))) // the links beside it (Names.Known)
		if e, ok := w.ids.EntryOf(w.storePath(read)); ok {
			f.doc.SetEntry(e) // its identity, and where a save finds it again (R108; the R106 save record)
		}
		f.also = w.alsoOpenAs(read, open)
	}
	w.finishRead(f, err)
}

// finishRead records err on f, closes read, and lands or discards f.
func (w *Workspace) finishRead(f *flight, err error) {
	f.rerr = err
	f.closeRead() // a second read of f (again) finds it closed: nothing more
	w.queueLand(f)
}

// queueLand asks the UI goroutine to land f; closed, f is unlanded at once
// (as Close's abort would), so no flight outlives Close and every waiter
// settles.
func (w *Workspace) queueLand(f *flight) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		w.unland(f)
		return
	}
	w.jobs = append(w.jobs, job{run: func(h port.Host) { w.land(h, f) }, abort: func() { w.unland(f) }})
	w.mu.Unlock()
	w.wakeUp()
}

// loader runs fn on its own goroutine, like spawn, but Close does not wait
// for it: a read of a hung store must not hang the window's close. Close
// cancels the reads instead; the tests wait for loaders.
func (w *Workspace) loader(what string, fn func()) {
	w.loaders.Add(1)
	safego.GoDone(&w.loaders, what, w.panicked, fn)
}

// recheck resolves name, open in a tab, again off the UI goroutine: when
// it leads to another entry now, that entry is opened (its own document)
// and the status line says so. Busy meanwhile. w.mu held.
func (w *Workspace) recheck(name string) {
	if w.ids == nil {
		return
	}
	w.rechecks.Add(1)
	w.loader("resolve an open name", func() {
		r, ok := w.resolveWithin(name, func() { w.rechecks.Add(-1) })
		if !ok {
			return
		}
		if r == name {
			w.rechecks.Add(-1)
			return
		}
		w.postDone(func() { w.rechecks.Add(-1) }, func(h port.Host) { // the open it asks is Busy from here
			if w.tabs[name] == nil {
				return
			}
			w.say("%s now leads to %s — opened as own tab", shortPath(name), shortPath(r))
			if err := w.Open(h, r, nil); err != nil {
				w.say("Failed to open %s: %v", shortPath(r), err)
			}
		})
	})
}

// resolveBound is how long an open waits for its path to resolve (a
// stalled mount): past it, the open is a plain error, never a hang (R108).
var resolveBound = 10 * time.Second

// resolveWithin is name's entry (its workspace name, resolved now; a path
// that cannot be named, a file not there yet, keeps its own name), asked
// on this goroutine, as fast as before. If it has not answered within
// resolveBound (a stalled mount), late runs once, on a timer's goroutine,
// and the answer, when it comes, is dropped: ok is false. Off the UI
// goroutine.
func (w *Workspace) resolveWithin(name string, late func()) (r string, ok bool) {
	var done atomic.Bool
	t := time.AfterFunc(resolveBound, func() { // the timer's goroutine: guarded as safego.Go's are (R100)
		defer safego.Catch("resolve bound", w.panicked)
		if done.CompareAndSwap(false, true) {
			late()
		}
	})
	rr, err := w.relDisk(w.storePath(name))
	if !done.CompareAndSwap(false, true) {
		return "", false
	}
	t.Stop()
	if err != nil {
		return name, true
	}
	return rr, true
}

// noteEntries gives each document whose file is on disk but has no entry
// one (a file first written by a save of ours: R108, a document's identity
// is its entry, resolved when it comes to be), resolved off the UI
// goroutine. A replace by rename keeps the entry: nothing else changes it.
// UI goroutine (poll).
func (w *Workspace) noteEntries() {
	if w.ids == nil {
		return
	}
	for _, t := range w.tabs {
		if t.entryAsked || !t.doc.OnDisk() || w.isLib(t.path) {
			continue
		}
		if _, ok := t.doc.Entry(); ok {
			continue
		}
		t.entryAsked = true
		doc, p := t.doc, w.storePath(t.path)
		w.entries.Add(1)
		w.loader("entry of a file", func() {
			defer w.entries.Add(-1)
			if e, ok := w.ids.EntryOf(p); ok {
				doc.SetEntry(e)
			}
			w.wakeUp()
		})
	}
}

// lookEntry re-resolves doc's entry where the editor looks at the disk
// already (the outside-change check: R108 has no folder watcher). When the
// path of the tab name leads elsewhere now, the status line says so, once
// a change; its saves are refused meanwhile (entryStore), and what the
// path now holds comes in as an outside change (R39). Off the UI
// goroutine.
func (w *Workspace) lookEntry(name string, doc *view.Document) {
	e, ok := doc.Entry()
	if !ok || w.ids == nil {
		return
	}
	now, ok := w.ids.Lands(w.storePath(name))
	moved := !ok || !w.ids.SameEntry(now, e)
	w.post(func(port.Host) {
		t := w.tabs[name]
		if t == nil || t.doc != doc || t.entryMoved == moved {
			return
		}
		t.entryMoved = moved
		if moved {
			w.say("%s now leads to another file — saves refused, reopen to edit", shortPath(name))
		}
	})
}

// alsoOpenAs is an open file (of names) that is another name of read's
// file, a hard link, or "": a note only (R108: two names of one file are
// two documents; an edit saved in one reaches the other as an outside
// change), asked only of a file with more than one name. Off the UI
// goroutine: it asks the file system.
func (w *Workspace) alsoOpenAs(read string, names []string) string {
	fi, err := diskguard.Stat(w.storePath(read))
	if err != nil || !fileid.Linked(fi) {
		return ""
	}
	for _, name := range names {
		if name == read {
			continue
		}
		if gi, err := diskguard.Stat(w.storePath(name)); err == nil && os.SameFile(fi, gi) {
			return name
		}
	}
	return ""
}

// closeRead says f's read is over: the one way its read channel is closed,
// once, whichever of the read's hand-offs gets there first (a read that
// found its file open in a tab, that read again when the tab closed, that
// followed a leader whose landing closes its followers' reads).
func (f *flight) closeRead() { f.readOnce.Do(func() { close(f.read) }) }

// settle records f's outcome, once.
func (f *flight) settle(t *tab, err error) {
	f.once.Do(func() {
		f.tab, f.err = t, err
		close(f.done)
	})
}

// takeFollowers takes f's followers and theirs, at any depth (a flight
// that follows may have had followers of its own when it began to: R109,
// promise B, every one of them gets this outcome). w.mu.
func (f *flight) takeFollowers() []*flight {
	var out []*flight
	for _, g := range f.followers {
		out = append(out, g)
		out = append(out, g.takeFollowers()...)
	}
	f.followers = nil
	return out
}

func (f *flight) settled() bool {
	select {
	case <-f.done:
		return true
	default:
		return false
	}
}

// unland is a landing's abort (the close gate or Close dropped it): f is
// forgotten, as land forgets a read nobody takes, so no flight outlives
// it (Busy), then discarded.
func (w *Workspace) unland(f *flight) {
	w.mu.Lock()
	w.forget(f)
	w.mu.Unlock()
	w.discard(f, errClosed)
}

// discard closes the document of a read nobody installs.
// Its followers end with the same error: nothing waits on a read that
// will not land (R109, promise B). Never called with w.mu held.
func (w *Workspace) discard(f *flight, err error) {
	if f.doc != nil {
		f.doc.Close()
	}
	w.mu.Lock()
	fs := f.takeFollowers()
	w.mu.Unlock()
	f.settle(nil, err)
	for _, g := range fs {
		g.settle(nil, err)
	}
}

// drop gives up the claim on f of the requester asked as n (0: no tab);
// the read is cancelled when no one wants it any more: not f's requesters,
// nor those of the reads that follow it, or of the one f follows (a
// follower reads nothing: its leader's read is the one). Any goroutine.
func (w *Workspace) drop(f *flight, n uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	f.want--
	delete(f.tabs, n)
	r := f
	if f.leader != nil {
		r = f.leader
	}
	if r.wanted() {
		return
	}
	w.forget(r)
	for _, g := range r.followers {
		w.forget(g)
	}
	r.cancel()
	if r != f {
		f.cancel()
	}
}

// wanted reports whether f's read is wanted: by its requesters, a
// multibuffer, or those of a read that follows it. w.mu.
func (f *flight) wanted() bool {
	if f.want > 0 || f.keep {
		return true
	}
	for _, g := range f.followers {
		if g.want > 0 || g.keep {
			return true
		}
	}
	return false
}

// forget takes f out of the flights, by its spelling and its name. w.mu.
func (w *Workspace) forget(f *flight) {
	if w.flights[f.name] == f {
		delete(w.flights, f.name)
	}
	if f.real != "" && w.flights[f.real] == f {
		delete(w.flights, f.real)
	}
}

// cancelLoads cancels every read (Close).
func (w *Workspace) cancelLoads() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for name, f := range w.flights {
		f.cancel()
		delete(w.flights, name)
	}
}

// land takes a read's result in on the UI goroutine: installs the tab if
// someone still wants it (a tab of the person's at the earliest asked
// number of its requesters, if any), then runs the continuations.
func (w *Workspace) land(h port.Host, f *flight) {
	if f.settled() {
		return // New took it in already
	}
	w.mu.Lock()
	wanted := f.want > 0 || f.keep
	var at uint64 // 0: only a lookup's or a multibuffer's read, no tab of its own
	for _, g := range append([]*flight{f}, f.followers...) {
		wanted = wanted || g.want > 0 || g.keep
		for n := range g.tabs {
			if at == 0 || n < at {
				at = n
			}
		}
	}
	if !wanted || f.rerr != nil {
		w.forget(f) // a read let go or failed: a request from now reads again
	}
	w.mu.Unlock()
	switch {
	case !wanted:
		// Closing a document may tidy what saves left (R35): not on the
		// UI goroutine. A document just read has no save running.
		f.settle(nil, errUnwanted)
		if doc := f.doc; doc != nil {
			w.loader("close of an unwanted file", doc.Close)
		}
	case f.rerr != nil:
		f.settle(nil, f.rerr)
	default:
		name := f.name
		if f.real != "" {
			name = f.real // one file, one tab: the name the read found (R102)
		}
		if t, ok := w.tabs[name]; ok { // open by its name already (asked by another spelling): that tab
			if doc := f.doc; doc != nil {
				f.doc = nil
				w.loader("close of an unwanted file", doc.Close)
			}
			f.settle(t, nil)
		} else if f.open {
			// its tab closed before this landed: the file is read after all
			f.open = false
			w.loader("file read", func() { w.readFile(f.ctx, f, true) })
			return
		} else {
			t := w.install(name, f.doc)
			if at != 0 && t.doc.OnDisk() { // a file not on disk is a tab only when shown (be-flake ruling 1)
				w.openTabAt(t, at)
			}
			if f.also != "" && w.tabs[f.also] != nil { // a hard link's other name (R108)
				w.say("also open as %s (same file)", f.also)
			}
			f.settle(t, nil)
		}
	}
	// The tab is in w.names now: only from here does a request for the
	// file find it open rather than join this read (R96: no second read
	// between the two).
	w.mu.Lock()
	w.forget(f)
	followers := f.takeFollowers()
	w.mu.Unlock()
	then := f.then
	f.then = nil
	for _, fn := range then {
		fn(h, f.tab, f.err)
	}
	for _, g := range followers { // other spellings' reads of this file: this outcome
		w.mu.Lock()
		w.forget(g)
		w.mu.Unlock()
		g.rerr = f.rerr
		g.closeRead()
		g.settle(f.tab, f.err)
		gthen := g.then
		g.then = nil
		for _, fn := range gthen {
			fn(h, g.tab, g.err)
		}
	}
	h.Invalidate()
}

// Load opens path (under Root, or absolute inside it) in a tab, reading it
// through Config.Store, and returns when the tab is there or the read
// failed; a file open already returns at once. It does not show the file:
// Open (or a control request) does that next, on the UI goroutine, without
// reading. For callers off the UI goroutine (it waits for a frame to
// install the tab); a cancelled ctx gives up this caller's claim on the
// read, which stops when no one else wants it.
func (w *Workspace) Load(ctx context.Context, path string) error {
	name, err := w.rel(path)
	if err != nil {
		return err
	}
	return w.load(ctx, name, nil)
}

// ErrOnUIGoroutine is Load's error when called on the UI goroutine, where
// it would wait for a frame that goroutine is to run.
var ErrOnUIGoroutine = errors.New("ui: Load called on the UI goroutine (it waits for a frame there); use Open")

// load is Load of a name; the end of p (cancelled, given back, the window
// closed) gives the claim up too. p may be nil.
func (w *Workspace) load(ctx context.Context, name string, p *place) error {
	if w.onUI() {
		return ErrOnUIGoroutine
	}
	n := tabNow // Load: a host's
	var ended <-chan struct{}
	if p != nil {
		n, ended = p.tabAt(), p.ctx.Done()
	}
	f, err := w.fetchAt(name, false, n)
	if err != nil || f == nil {
		return err
	}
	select {
	case <-f.done:
		return f.err
	case <-ctx.Done():
		w.drop(f, n)
		return ctx.Err()
	case <-ended:
		w.drop(f, n)
		return context.Cause(p.ctx)
	}
}

// noteFrame records the calling goroutine as the host's UI goroutine (a
// Frame's: onUI).
func (w *Workspace) noteFrame() {
	if g := goid(); w.uiG.Load() != g {
		w.uiG.Store(g)
	}
}

// goid is the calling goroutine's number (internal/goid: a few ns, no
// allocation; runtime.Stack took 1 to 9 µs by stack depth, twice a Frame).
func goid() uint64 { return goidpkg.ID() }

// openThen calls fn with path's tab on the UI goroutine when the file is
// shown for this request: now if the file is open, after its read lands
// otherwise ("the order of opens": not at all if it lands as a tab only,
// cancelled, or the window closed). fn gets the error of a path outside the
// workspace or of the read.
func (w *Workspace) openThen(h port.Host, path string, fn func(h port.Host, t *tab, err error)) *place {
	name, err := w.rel(path)
	if err != nil {
		fn(h, nil, err)
		return nil
	}
	p := w.takePlace()
	w.openAt(h, p, name, fn)
	return p
}

// openAt is openThen of a workspace name whose request p was asked
// earlier (follow asks at the key, before it asks the store whether the
// file exists). Ended already (cancelled), it does nothing.
func (w *Workspace) openAt(h port.Host, p *place, name string, fn func(h port.Host, t *tab, err error)) {
	if w.ended(p) {
		return
	}
	show := func(h port.Host) {
		if t, ok := w.tabs[name]; ok { // else closed before it was shown
			fn(h, t, nil)
		}
	}
	w.mu.Lock()
	p.name = name
	w.mu.Unlock()
	f, err := w.fetchAt(name, false, p.tabAt())
	switch {
	case err != nil:
		w.withdraw(p)
		fn(h, nil, err)
		return
	case f == nil: // open already
		w.arrive(h, p, name, show)
		return
	}
	note := fmt.Sprintf("opening %s…", shortPath(name))
	w.mu.Lock()
	p.f, p.note = f, note
	w.mu.Unlock()
	w.sayOpening(p, note)
	f.then = append(f.then, func(h port.Host, t *tab, err error) {
		w.mu.Lock()
		if p.f == f {
			p.f, p.note = nil, ""
		}
		w.mu.Unlock()
		w.unsayOpening(p)
		switch {
		case w.ended(p):
			return // cancelled (esc) or the window closed meanwhile
		case err != nil:
			w.withdraw(p)
			fn(h, nil, err) // said, whatever else is asked (a failed read holds nothing back)
			return
		}
		if t != nil && t.path != name { // the read named the file otherwise (flight.real)
			name = t.path
			w.mu.Lock()
			p.name = name
			w.mu.Unlock()
		}
		w.arrive(h, p, name, show)
	})
	h.Invalidate()
}

// sayOpening puts "opening PATH…" in the strip for the request owner. The
// note belongs to its request: unsayOpening takes it away when that
// request ends, however it ends (shown, a tab only, failed, cancelled),
// and only then; a newer request's note replaces it. UI goroutine.
func (w *Workspace) sayOpening(owner any, note string) {
	if _, ok := owner.(*place); ok {
		note += escHint // a request to show a file: esc cancels it
	}
	w.say("%s", note)
	w.noteOwner, w.note = owner, w.msg
}

// escHint follows a pending request's note in the strip.
const escHint = " (esc cancels)"

// unsayOpening takes owner's "opening…" note away, if it is still there.
// UI goroutine.
func (w *Workspace) unsayOpening(owner any) {
	if w.noteOwner != owner {
		return
	}
	if w.msg == w.note {
		w.msg = ""
	}
	w.noteOwner, w.note = nil, ""
}

// ---------------------------------------------------------------- the order of opens
//
// R96 in four sentences: one read per path; every asked file becomes a
// tab in asked order; a file is shown when it lands unless something newer
// is already on screen; a late file never takes the screen or the keys
// from what he is using.
//
// Every request to show a file (the keys and jumps: openThen; a follow, at
// its key; a lookup; a host or agent off the UI goroutine: Place, Want)
// is a place: it gets an asked number when it is asked, before any I/O of
// its own, and notes the person's uses of the screen then (w.used). It is
// pending (w.pending) until it ends, and its file lands (arrive) with no
// wait for any other request:
//
//   - Shown, if nothing asked later is on screen (w.onScreen, the asked
//     number of what is shown: the request that showed it, or a fresh
//     number when anything else showed a file: a tab clicked, a jump, back)
//     and the person has not used the screen since it was asked (typed,
//     pasted or keys that reached a pane, a move of the keys to another
//     tab or side). The screen never goes back to an older request.
//   - Otherwise it ends as a tab only (toBackground): its file is a tab at
//     its place, the strip says "PATH ready: ctrl-alt-shift-O shows it",
//     and its caller is told (Opening.Background: control answers ok with
//     ViewInfo.Background, embed EvOpened with Background). The same file
//     on screen already is kept as it is: a newer request's lines stand.
//     The close prompt, while it is up, keeps the pane and the keys the
//     same way.
//   - A lookup (definition.go) keeps its own rule (R72): lookLands, and
//     lookAway instead of the uses of the screen; a newer file shown drops
//     it.
//
// A request whose read fails says so and ends; esc cancels the request
// whose note is in the strip (ErrCancelled: its claim on the read goes, and
// the read with it if no one else asked); Close ends them all (errClosed).
// Nothing else ends a request before its file lands: no request waits for
// another, and none is superseded.
//
// Every pending request is visible and cancellable: its note is in the
// strip ("following PATH…" while a follow asks the store whether the file
// exists, "opening PATH…" while a file is read); when one ends, the newest
// still pending says its note again if the strip is empty. Its I/O runs
// under its context, cancelled when it ends however it ends. Esc cancels
// only when nothing else takes esc: the comment box, the review pane (back
// to the file pane), and the editor with the keys (a composition, a
// selection, several cursors, a key sequence under way) come first.

// place is one request to show a file, from its asking until it ends
// (w.pending). Its fields are set under w.mu.
type place struct {
	n      uint64                  // its asked number
	used   uint64                  // w.used when it was asked
	ctx    context.Context         // its I/O's; cancelled when it ends, with why
	cancel context.CancelCauseFunc // ends ctx
	f      *flight                 // its read, while it reads
	note   string                  // its "following…"/"opening PATH…" note while in I/O
	name   string                  // the file, once known
	lands  func() bool             // a lookup's, asked at its landing (R72): lookLands, and its landing's checks
	look   *lookAsk                // a lookup's question (definition.go)
}

// ErrCancelled is the error of a request to show a file the person
// cancelled (esc) before it was shown.
var ErrCancelled = errors.New("Cancelled")

// errGivenBack ends a request that showed nothing.
var errGivenBack = errors.New("the request ended without showing a file")

// errBackground ends a request whose file landed as a tab only.
var errBackground = errors.New("the request completed in the background")

// ended reports whether p ended (shown, a tab only, given back, cancelled,
// the window closed). Any goroutine.
func (w *Workspace) ended(p *place) bool { return p == nil || p.ctx.Err() != nil }

// tabAt is the asked number at which p's file becomes a tab when its read
// lands: every request's but a lookup's (R72: an answer not shown is no
// tab).
func (p *place) tabAt() uint64 {
	if p.look != nil {
		return 0
	}
	return p.n
}

// askedOrder returns the highest asked order number allocated so far. Any goroutine.
func (w *Workspace) askedOrder() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.order
}

// takePlace asks a request now: its asked number, its context. Any
// goroutine.
func (w *Workspace) takePlace() *place {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.order++
	life := w.life
	if life == nil { // a Workspace not made by New (tests)
		life = context.Background()
	}
	ctx, cancel := context.WithCancelCause(life)
	p := &place{n: w.order, used: w.used.Load(), ctx: ctx, cancel: cancel}
	if w.closed {
		cancel(errClosed)
		return p
	}
	if w.pending == nil {
		w.pending = map[uint64]*place{}
	}
	w.pending[p.n] = p
	return p
}

// endRequests ends every request (Close): their I/O is cancelled.
func (w *Workspace) endRequests() {
	w.mu.Lock()
	w.pending = nil
	w.mu.Unlock()
	if w.endLife != nil {
		w.endLife(errClosed)
	}
}

// arrive is p's file landing (its tab is loaded): shown now (show), or a
// tab only (toBackground). UI goroutine.
func (w *Workspace) arrive(h port.Host, p *place, name string, show func(h port.Host)) {
	if w.ended(p) {
		return
	}
	// a lookup: lands decides whether it is dropped, toBackground (lookAway) whether it lands
	if p.lands != nil && !p.lands() {
		return
	}
	if late, _ := w.toBackground(h, p, name, show); late {
		return
	}
	w.shown(p)
	w.asRequest(p, func() { show(h) })
}

// shown ends p as the request that showed its file: what is on screen is
// p's from now, the person's typing is no longer dropped for a file left
// (another file is on screen), and a lookup asked before it is dropped
// (R72 c: a newer file shown). UI goroutine.
func (w *Workspace) shown(p *place) {
	w.end(p, nil)
	w.unsayOpening(p)
	w.onScreen = max(w.onScreen, p.n)
	w.dropFor = nil // keys go to what is on screen now (opening.go)
	if q := w.defAt; q != nil && q != p && q.n < p.n {
		w.dropLook(q)
	}
}

// otherShown is another file shown by no request (a tab, a jump, back):
// everything asked so far is older than what is on screen, and the pending
// lookup is dropped unless it was asked in keep (that tab shown again:
// lookAway). UI goroutine.
func (w *Workspace) otherShown(keep *vtab) {
	w.onScreen = w.nextOrder()
	w.dropFor = nil // keys go to what is on screen now (opening.go)
	if q := w.defAt; q != nil && (keep == nil || q.look == nil || q.look.asker != keep) {
		w.dropLook(q)
	}
}

// dropLook ends the pending lookup q, said, never silently (R72 c).
func (w *Workspace) dropLook(q *place) {
	if w.ended(q) {
		return
	}
	w.withdrawWhy(q, errGivenBack)
	w.unsayOpening(q)
	if q.look != nil {
		w.say("%s dropped: another file was shown", q.look.what)
	}
}

// end takes p out of the pending requests, ending its I/O with why, and
// gives up its claim on its read. It reports whether p was pending. Any
// goroutine.
func (w *Workspace) end(p *place, why error) bool {
	w.mu.Lock()
	if w.pending[p.n] != p {
		w.mu.Unlock()
		return false
	}
	delete(w.pending, p.n)
	p.cancel(why)
	f := p.f
	p.f, p.note = nil, ""
	w.mu.Unlock()
	if f != nil {
		w.drop(f, p.tabAt())
	}
	return true
}

// letGo closes t's document if nothing holds it and no pending request
// names it: a file a lookup read but never showed. UI goroutine; t may be
// nil.
func (w *Workspace) letGo(t *tab) {
	if t == nil {
		return
	}
	w.mu.Lock()
	for _, q := range w.pending {
		if q.name == t.path {
			w.mu.Unlock()
			return // another request for it is under way
		}
	}
	w.mu.Unlock()
	w.sweep(t)
}

// withdraw ends p's request, which shows nothing. Nothing if p ended
// already. Any goroutine.
func (w *Workspace) withdraw(p *place) { w.withdrawWhy(p, errGivenBack) }

// withdrawWhy is withdraw, ending p's I/O with why (ErrCancelled: esc).
func (w *Workspace) withdrawWhy(p *place, why error) {
	if !w.end(p, why) {
		return
	}
	w.post(func(h port.Host) {
		w.unsayOpening(p)
		if p.look != nil && why != errBackground {
			w.letGo(w.tabs[p.name]) // read for a lookup, never shown
		}
		if why != errBackground { // its "ready" line stays
			w.sayPending()
		}
		h.Invalidate()
	})
}

// sayPending says the newest pending request's note when the strip is
// empty (the note of one that ended went with it). UI goroutine.
func (w *Workspace) sayPending() {
	if w.noteOwner != nil || w.msg != "" {
		return
	}
	w.mu.Lock()
	var top *place
	for _, q := range w.pending {
		if q.note != "" && (top == nil || q.n > top.n) {
			top = q
		}
	}
	w.mu.Unlock()
	if top != nil {
		w.sayOpening(top, top.note)
	}
}

// cancelPending cancels the pending request whose note is in the strip,
// or the newest pending request still in I/O (esc): it shows nothing, its
// I/O is cancelled, and the others go on. It reports whether there was one.
// UI goroutine.
func (w *Workspace) cancelPending() bool {
	p, ok := w.noteOwner.(*place)
	note := ""
	if ok && !w.ended(p) {
		note = w.note
	} else {
		w.mu.Lock()
		var top *place
		for _, q := range w.pending {
			if q.note != "" && (top == nil || q.n > top.n) {
				top = q
			}
		}
		if top != nil {
			p, note = top, top.note
		}
		w.mu.Unlock()
		if top == nil {
			return false
		}
	}
	note = strings.TrimSuffix(strings.TrimSuffix(note, escHint), "…")
	w.withdrawWhy(p, ErrCancelled)
	w.unsayOpening(p)
	w.say("cancelled: %s", note)
	return true
}

// bgOpen is a request completed in the background ("the order of opens"):
// ctrl-alt-shift-O shows its file.
type bgOpen struct {
	n    uint64
	name string
	show func(h port.Host) // shows the file as the request would have
}

// late reports whether p, landing now, must not take the screen: something
// asked later is on it, the person used it since p was asked, the close
// modal is up, or a comment or input box opened after p was asked (a
// lookup: only if the asking side's tab went, R72). UI goroutine.
func (w *Workspace) late(p *place) bool {
	bg := p.n < w.onScreen || w.used.Load() != p.used
	if p.look != nil {
		bg = w.lookAway(p) // not the uses of the screen: only the asking side's tab (R72)
	}
	if w.modal != nil { // the close modal keeps the file pane: what opened is ready behind it
		bg = true
	}
	if p.look == nil && (w.comp != nil && p.n <= w.comp.openedAt || w.inp != nil && p.n <= w.inp.openedAt) { // an open comment or input box keeps the screen from opens asked before it
		bg = true
	}
	return bg
}

// toBackground reports whether p, whose file landed, is late ("the order
// of opens"): something asked later is on screen, or the person used the
// screen since p was asked (a lookup: lookAway, R72), or the close prompt
// is up. If so it ends p as a tab only and, unless its file is in front
// (front: nothing goes to the background, nothing is said), says the file
// is ready. show is what showing it would do. UI goroutine.
func (w *Workspace) toBackground(h port.Host, p *place, name string, show func(h port.Host)) (late, front bool) {
	if !w.late(p) {
		return false, false
	}
	w.withdrawWhy(p, errBackground)
	w.unsayOpening(p)
	if t := w.tabs[name]; t != nil && w.fileTab(t) == nil && !t.doc.OnDisk() {
		w.letGo(t) // a file not on disk is no tab (be-flake ruling 1): nothing is ready
		return true, false
	}
	if t := w.tabs[name]; t != nil {
		w.openTabAt(t, p.n) // its tab is open (with no file open, it is shown now: NewEmpty)
	}
	if p.look == nil && w.inFront(name) {
		return true, true // keep its caret, focus and close prompt untouched
	}
	if prev, ok := w.bgByPath[name]; !ok || p.n >= prev.n {
		if w.bgByPath == nil {
			w.bgByPath = map[string]bgOpen{}
		}
		b := bgOpen{n: p.n, name: name, show: show}
		w.bgByPath[name] = b
		w.inBg = &b
		w.say("%s ready%s", shortPath(name), w.keySaid(CmdShowBackground, ": %s shows it"))
	}
	h.Invalidate()
	return true, false
}

// inFront reports whether a file tab of name is the tab its side shows, on
// a side the window shows: one pane (LayoutFile, or too narrow at the last
// frame) shows only the side with the keys. UI goroutine.
func (w *Workspace) inFront(name string) bool {
	for p := range w.sides {
		if v := w.sides[p].cur; v != nil && v.kind == kindFile && v.file.path == name && (!w.twoSides() || paneID(p) == w.kside || w.cfg.Layout != LayoutFile && !w.lay.onePane) {
			return true
		}
	}
	return false
}

// clearBg removes any pending background target for path. UI goroutine.
func (w *Workspace) clearBg(path string) {
	delete(w.bgByPath, path)
	if w.inBg != nil && w.inBg.name == path {
		w.inBg = nil
		for _, b := range w.bgByPath {
			if w.inBg == nil || b.n > w.inBg.n {
				b := b
				w.inBg = &b
			}
		}
	}
}

// showBackground shows the file of the newest request completed in the
// background (ctrl-alt-shift-O). It reports whether there was one.
func (w *Workspace) showBackground(h port.Host) bool {
	b := w.inBg
	if b == nil {
		return false
	}
	return w.showBg(h, *b)
}

// showBg consumes and shows a backgrounded open entry. UI goroutine.
func (w *Workspace) showBg(h port.Host, b bgOpen) bool {
	w.clearBg(b.name)
	if _, ok := w.tabs[b.name]; !ok {
		return false
	}
	w.say("%s shown", shortPath(b.name))
	b.show(h) // its own word last: an unsaved file's sentence (showAt)
	return true
}

// keysMoved is the person moving the keys to another tab or side by a
// tab switch, the other side's key or the Keys tab (not a press in a
// pane: R72's hand does not turn a definition away): a use of the screen
// (every request asked before lands as a tab without taking the keys:
// toBackground), and typing is no longer dropped for it (opening.go). A
// request's own landing moving the keys is no use of the person's. UI
// goroutine.
func (w *Workspace) keysMoved() {
	w.dropFor = nil
	if w.inRequest == 0 {
		w.useScreen()
	}
}

// useScreen counts one use of the screen by the person: keys or text that
// reached a pane, the keys moved (toBackground). UI goroutine.
func (w *Workspace) useScreen() { w.used.Add(1) }

// touch counts one input of the person's (the multibuffer's placement, the
// session's layout, back's host runs); one the close prompt takes is none.
// UI goroutine.
func (w *Workspace) touch() {
	if w.modal == nil {
		w.touches++
	}
	w.hoverEnd() // any input, the prompt's too: nothing rests under a prompt
}

// asRequest runs fn, a request's showing of its file just after shown(p):
// the file's tab goes at p's place, and a lookup asked after p still lands
// over it (lookAway). UI goroutine.
func (w *Workspace) asRequest(p *place, fn func()) {
	w.inRequest++
	was := w.reqAt
	w.reqAt = p.n // the tab of the file it shows goes at its place
	defer func() { w.inRequest, w.reqAt = w.inRequest-1, was }()
	fn()
	if q := w.defAt; q != nil && q.n > p.n && q.look != nil && !w.ended(q) {
		if s := w.sideOf(w.whereIs(q.look.asker)); s != nil {
			q.look.under = s.cur
		}
	}
}

// Post runs fn on the UI goroutine at the top of the next Frame, before
// that frame does anything else, in the order posted (runPosted; never at
// an Event: attack 1 of the mailbox design); it passes the close gate as
// the workspace's own jobs do (R98). Those (a file landing, a control
// request, a timer's result) run later in the same frame (runJobs). onDrop (if not nil) is called instead when fn will never
// run: the workspace closed, or a close decided first. It never blocks
// and calls nothing of the host (R101). Any goroutine. It reports whether
// fn was taken (false: closed already, and onDrop was called).
func (w *Workspace) Post(fn func(h port.Host), onDrop func()) bool {
	if onDrop == nil {
		onDrop = func() {}
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		onDrop()
		return false
	}
	w.posted = append(w.posted, job{run: fn, abort: onDrop})
	w.mu.Unlock()
	w.wakeUp()
	return true
}

// Queued reports whether work waits for the UI goroutine's next frame:
// Post's, or a control request's (embed's WritePNG takes no picture
// while any does). Any goroutine.
func (w *Workspace) Queued() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.posted) > 0 || len(w.jobs) > 0
}

// post runs fn at the next frame, on the UI goroutine; nothing if closed.
// Any goroutine.
func (w *Workspace) post(fn func(h port.Host)) { w.postDone(func() {}, fn) }

// postDone is post for a job that raised a busy count: done brings it
// down whichever way the job ends: run (done first), dropped by the close
// gate (drain) or by Close (abortJobs), or posted after Close. A count
// never outlives its job. done may run on any goroutine.
func (w *Workspace) postDone(done func(), fn func(h port.Host)) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		done()
		return
	}
	w.jobs = append(w.jobs, job{run: func(h port.Host) { done(); fn(h) }, abort: done})
	w.mu.Unlock()
	w.wakeUp()
}

// checkDone brings w.checks down: a postDone's done.
func (w *Workspace) checkDone() {
	w.mu.Lock()
	w.checks--
	w.mu.Unlock()
}

// Opening is a request to show a file made off the UI goroutine (a host,
// an agent): Place (or Want) asks it, Load reads the file there, Show
// shows it on the UI goroutine (or makes it a tab only: Background).
//
// The request's "opening PATH…" note in the strip is the request's own:
// every way it ends takes it away. Show and a failed Load do; a caller
// that gives up otherwise (its own checks failed, nothing to show, a closed
// connection) calls End; End is safe to call always, so callers defer it.
type Opening struct {
	w     *Workspace
	p     *place
	name  string
	ended atomic.Bool
	bg    atomic.Bool // Show completed it in the background
	kept  atomic.Bool // late, and its file was in front: nothing went to the background
}

// Want asks for path to be shown and puts "opening PATH…" in the hint
// strip at the next frame. Any goroutine; the error is a path outside the
// workspace (then nothing is asked). It is Place, then For.
func (w *Workspace) Want(path string) (*Opening, error) {
	if _, err := w.rel(path); err != nil {
		return nil, err
	}
	o := w.Place()
	if err := o.For(path); err != nil { // cannot fail: checked above
		o.End()
		return nil, err
	}
	return o, nil
}

// Place asks for a file not known yet to be shown: a caller asks the
// moment the request is made, before any I/O of its own (resolving a
// reference, asking the store whether the file exists), so that its tab
// goes where the order of asking puts it and anything asked later wins
// the screen, whatever order the checks answer in. For names the file
// next. A request that then shows nothing (its checks failed) ends with
// End. Any goroutine. Callers defer End.
func (w *Workspace) Place() *Opening {
	return &Opening{w: w, p: w.takePlace()}
}

// For names the file o asks for and puts "opening PATH…" in the hint strip
// at the next frame (unless the file is open already or o has ended).
// Once, before Load. Any goroutine; the error is a path outside the
// workspace.
func (o *Opening) For(path string) error {
	w := o.w
	name, err := w.rel(path)
	if err != nil {
		return err
	}
	o.name = name
	w.mu.Lock()
	o.p.name = name
	w.mu.Unlock()
	note := fmt.Sprintf("opening %s…", shortPath(name))
	w.post(func(h port.Host) {
		if _, open := w.tabs[name]; open || o.ended.Load() || w.ended(o.p) {
			return
		}
		w.mu.Lock()
		o.p.note = note
		w.mu.Unlock()
		w.sayOpening(o.p, note)
		h.Invalidate()
	})
	return nil
}

// End ends the request if it has not ended: it shows nothing, and its
// "opening…" note goes at the next frame if it is still there. Any
// goroutine; any number of times. Show, and Load failing, end it too.
func (o *Opening) End() {
	if o.ended.Swap(true) {
		return
	}
	o.w.withdraw(o.p)
	o.w.post(func(h port.Host) {
		o.w.unsayOpening(o.p)
		h.Invalidate()
	})
}

// Name is the workspace's name of the file.
func (o *Opening) Name() string { return o.name }

// Context is the context of o's own I/O (a caller's check that the file
// exists, say): it is cancelled when o ends however it ends (cancelled by
// the person, ended, the window closing); Err then says why.
func (o *Opening) Context() context.Context { return o.p.ctx }

// Err is why o ended before it was shown (ErrCancelled, or the window
// closing), or nil while it is pending.
func (o *Opening) Err() error {
	if o.p.ctx.Err() == nil {
		return nil
	}
	return context.Cause(o.p.ctx)
}

// Load reads the file off the UI goroutine (Workspace.Load). It returns
// when the tab is there, the read failed, ctx ended, or the request was
// cancelled (ErrCancelled) or the window closed. It never waits for any
// other request. On an error the request ends (the strip's "opening…"
// gone, the failure said).
func (o *Opening) Load(ctx context.Context) error {
	w := o.w
	err := w.load(ctx, o.name, o.p)
	if err == nil {
		w.mu.Lock()
		o.p.note = ""
		w.mu.Unlock()
		return nil
	}
	o.ended.Store(true)
	w.withdraw(o.p)
	w.post(func(h port.Host) {
		w.unsayOpening(o.p)
		if !errors.Is(err, ErrCancelled) && !errors.Is(err, errClosed) && ctx.Err() == nil {
			w.say("Failed to open %s: %v", display.Safe(o.name), err)
		}
		h.Invalidate()
	})
	return err
}

// Show shows the file Load read, with the keyboard, and selects lines,
// then calls OnChange (as Open does); UI goroutine. Or, late, it completes
// the request as a tab only (nil, and Background reports true):
// something asked later is on screen, or the person used the screen
// since it was asked ("the order of opens"). A late file already in front
// is left as it is, caret and lines untouched (Kept). The error is the
// request's end (ErrCancelled, the window closed) or the file not loaded.
func (o *Opening) Show(h port.Host, lines *wire.LineRange) error {
	w := o.w
	w.hostCall("Opening.Show")
	if w.ended(o.p) {
		o.ended.Store(true)
		w.unsayOpening(o.p)
		return context.Cause(o.p.ctx)
	}
	t, err := w.loadedTab(o.name)
	if err != nil {
		o.End()
		return err
	}
	o.ended.Store(true)
	if late, front := w.toBackground(h, o.p, o.name, func(h port.Host) { w.showAt(h, t, lines) }); late {
		w.changed()
		if w.tabs[o.name] == nil {
			return fmt.Errorf("%s is not on disk", o.name)
		}
		o.kept.Store(front) // before bg: a reader that sees bg sees kept
		o.bg.Store(true)
		return nil
	}
	w.shown(o.p)
	w.asRequest(o.p, func() { w.showAt(h, t, lines) })
	w.changed()
	return nil
}

// Settle ends a request that shows no file of its own (a tour asked with
// a file open, control.go) by the rule Show ends one by: it reports
// whether it lands late (late: shown behind, the request ends in the
// background) or takes the screen (it is what is on screen now). A request
// that ended first (cancelled, the window closing) is late. UI goroutine.
func (o *Opening) Settle() (late bool) {
	w := o.w
	if w.ended(o.p) {
		o.ended.Store(true)
		w.unsayOpening(o.p)
		return true
	}
	o.ended.Store(true)
	if w.late(o.p) {
		w.withdrawWhy(o.p, errBackground)
		w.unsayOpening(o.p)
		o.bg.Store(true)
		return true
	}
	w.shown(o.p)
	return false
}

// Background reports whether Show completed the request late, as a tab
// only: the file is open in its tab but not shown ("the order of opens");
// the strip says how to show it (ctrl-alt-shift-O). Unless Kept: then the
// file was in front already and nothing is in the background.
func (o *Opening) Background() bool { return o.bg.Load() }

// Kept reports whether Show, late, found the file already in front (the
// tab its side shows, on screen): not moved to the lines asked (R96),
// nothing in the background, nothing said. Any goroutine.
func (o *Opening) Kept() bool { return o.kept.Load() }

// loadedTab is the tab of path, which Load opened (control requests: Load
// on their goroutine, then this on the UI goroutine). It never reads.
func (w *Workspace) loadedTab(path string) (*tab, error) {
	name, err := w.rel(path)
	if err != nil {
		return nil, err
	}
	if t, ok := w.tabs[name]; ok {
		return t, nil
	}
	return nil, fmt.Errorf("%s is not loaded", name)
}

// Loading reports whether a file is being read (or looked up for a follow).
func (w *Workspace) Loading() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.flights) > 0 || w.checks > 0
}

// Reading names the files being read (workspace names, sorted) and counts
// the other reads in flight (read-only copies, look-ups for a follow): what
// a test waits on to see a multibuffer whose files have landed, not time.
func (w *Workspace) Reading() (files []string, other int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for name := range w.flights {
		files = append(files, name)
	}
	sort.Strings(files)
	return files, w.checks + w.copying
}

// install makes the tab of a document just read. UI goroutine.
func (w *Workspace) install(name string, doc *view.Document) *tab {
	t := &tab{path: name, doc: doc, ed: w.newEditor(doc)}
	w.blame.openSeq++ // a new tab is a view opened, also one a list holds (blame.go): never a stamp a past entry has
	t.blameOpen = w.blame.openSeq
	w.dressEditor(t, t.ed)
	t.seen, _ = doc.SeenHash()
	t.saved = doc.Buf.Saved()
	if _, err := w.cfg.Book.Attach(name, doc.Buf); err != nil && !errors.Is(err, comments.ErrAttached) {
		w.say("comments of %s could not be placed: %v", name, err)
	}
	w.bookChanged()
	w.tabs[name] = t
	w.mu.Lock()
	w.names[name] = doc
	w.mu.Unlock()
	return t
}

// dressEditor makes ed a file view of t: the keys, the comments, find's
// tints, syntax, its wake. A second view of t (cmd-\) is dressed the same;
// the comment box shows only in the active one (t.ed).
func (w *Workspace) dressEditor(t *tab, ed *view.Editor) {
	ed.Input = w.fileKeys()
	ed.NoStatus = true // its notes are in the pane's header (note 14 §4)
	fd := w.fileDecor(t)
	ed.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
		// the changes first: a comment's bar and range paint over them
		out := w.withFind(append(w.changeMarksFor(t, ed, snap, from, to), fd(snap, from, to)...), w.findSpans(paneLeft, t, 0, snap, from, to))
		if sp, ok := w.blameDecor(t, ed, snap, from, to); ok {
			out = append(out, sp)
		}
		if sp, ok := w.defHoverSpan(ed, nil, nil, snap, from, to); ok {
			out = append(out, sp)
		}
		return out
	}
	ed.Blocks = w.th.ListStyle().Blocks
	ed.RowBlocks = func(snap *buffer.Snapshot) []view.RowBlock {
		return w.removedBlocks(t, ed, snap)
	}
	ed.LaneKey = func() any { return w.laneKey(t) }
	var lane []decor.Span // each view its own: a slice is the view's only until its next call
	ed.LaneSpans = func(snap *buffer.Snapshot) []decor.Span {
		lane = w.findTicks(append(lane[:0], w.changeMarks(t, snap, 0, snap.Text().Len())...), t, snap)
		return lane
	}
	ed.Marks = w.fileMarks(t)
	boxes := w.fileBoxes(t, paneLeft)
	ed.Boxes = func(snap *buffer.Snapshot, width float32) []view.Box {
		if t.ed != ed {
			return nil // the boxes are in the active view; this one has the marks and the tints (sides.go)
		}
		return boxes(snap, width)
	}
	ed.OnComment, ed.CommentReady = w.commentButton(t)
	ed.Syntax = w.syntax
	ed.TabMarks = &w.cfg.TabMarks
	ed.Sticky = true // the sticky function header of a Go file (view/sticky.go)
	if ed.Markdown = true; view.IsMarkdown(t.path) {
		ed.Wrap = true // markdown wraps by default (R83)
		ed.Prose = !t.rawMarkdown
	}
	if fn := w.wake.Load(); fn != nil {
		ed.SetWake(*fn)
	}
}

// toggleMarkdownRaw switches the active Markdown file view between Prose Mode
// (ed.Prose == true) and Raw Source Mode (ed.Prose == false, R83 monospace with
// line numbers), preserving the shared Document, caret, and scroll anchor.
func (w *Workspace) toggleMarkdownRaw(h port.Host) bool {
	s := w.sideOf(w.kside)
	if s == nil || s.cur == nil || s.cur.kind != kindFile {
		return false
	}
	v := s.cur
	if !view.IsMarkdown(v.file.path) {
		w.say("Toggle Markdown raw source: not a Markdown tab")
		return true
	}
	v.rawMarkdown = !v.rawMarkdown
	v.ed.Prose = !v.rawMarkdown
	if v.file.ed == v.ed {
		v.file.rawMarkdown = v.rawMarkdown
	}
	w.forgetPainted(true)
	if v.rawMarkdown {
		w.say("markdown: raw source")
	} else {
		w.say("markdown: prose")
	}
	h.Invalidate()
	return true
}

// show makes t the file role's file: where the keys' side has a view of
// it, else where one is, else a new tab where files open (sideFor).
func (w *Workspace) show(t *tab) { w.showIn(t, w.sideFor(t)) }

// showIn shows t in side p (a view of it there, else a new tab there if t
// is none). The keys, if on a file, go with it: the file role is one view.
func (w *Workspace) showIn(t *tab, p paneID) {
	if v := w.viewIn(t, p); w.cur == t && v != nil && w.cur.ed == v.ed && w.sides[p].cur == v { // not behind the Keys tab
		return // the shown file stays (cmd-K, a jump in it): no request is superseded
	}
	if v := w.viewIn(t, p); w.inRequest == 0 && (v == nil || w.sides[p].cur != v) {
		// another file shown by no request: everything asked so far is
		// older ("the order of opens"); the keys going to a tab its side
		// shows already (a press on it, on its tab) show nothing newer; the
		// tab a pending lookup was asked in, shown again, keeps it (lookAway)
		w.otherShown(v)
	}
	w.clearBg(t.path) // shown: no longer waiting in the background
	if w.cur != t || w.viewIn(t, p) != w.sides[p].cur {
		w.leave() // another file or view: the place left, for back
	}
	if w.cur != nil {
		if w.capture == p { // another pane's drag goes on
			w.endPress()
		}
		w.cur.ed.Event(nopHost{}, port.FocusEvent{Focused: false})
	}
	v := w.viewIn(t, p)
	if v == nil {
		if w.fileTab(t) == nil {
			w.openTabIn(t, w.reqAt, p) // a file shown is a tab: at the place of the request showing it, else now
		}
		if v = w.viewIn(t, p); v == nil {
			p = w.whereIs(w.fileTab(t))
			v = w.viewIn(t, p)
		}
	}
	w.noteRecent(t.path)
	if w.shows(w.kside, true) {
		w.kside = p // the keys were on a file: on this one now
	}
	w.setCur(p, v)
	w.sides[p].crumbBack = 0 // another file: the default crumbs (R71)
	w.closeDrop(nopHost{})
	w.syncFocus(nopHost{})
}

// endPress ends the press held in a pane: what it was on is leaving from
// under it (another file, a jump, a tab close/switch), and what follows up to
// the release, the release too, is nobody's.
func (w *Workspace) endPress() {
	if v := w.captureTab; v != nil {
		if v.kind == kindFile && v.ed != nil {
			v.ed.CancelPress()
		} else if l := w.listOfTab(v); l != nil {
			l.CancelPress()
		}
	} else if ed, l := w.captureView(w.capture); l != nil {
		l.CancelPress()
	} else if ed != nil {
		ed.CancelPress()
	}
	w.capture, w.captureTab = paneNone, nil
}

// jumpLands is the start of a definition's landing: the click that asked
// is over, and nothing lies over what it shows.
func (w *Workspace) jumpLands(h port.Host) {
	w.endPress()
	w.jumped = true
	w.closeDrop(h)
}

// ---------------------------------------------------------------- waking and safety

// SetWake implements port.Wakeable.
func (w *Workspace) SetWake(fn func()) {
	w.wake.Store(&fn)
	for _, t := range w.tabs {
		for _, ed := range w.fileEditors(t) {
			ed.SetWake(fn)
		}
	}
	w.syntax.SetWake(fn)
	if l := w.rv.code.list; l != nil {
		l.SetWake(fn)
	}
	for _, p := range w.results() {
		p.list.SetWake(fn)
	}
}

func (w *Workspace) wakeUp() {
	if fn := w.wake.Load(); fn != nil && *fn != nil {
		(*fn)()
	}
}

// SetFrameLive records whether host frames are reaching the workspace.
func (w *Workspace) SetFrameLive(live bool) {
	if live {
		w.frameLive.Store(2)
		return
	}
	w.frameLive.Store(1)
}

func (w *Workspace) canFrame() bool {
	if v := w.frameLive.Load(); v != 0 {
		return v == 2
	}
	if w.uiG.Load() != 0 {
		return true
	}
	fn := w.wake.Load()
	return fn != nil && *fn != nil
}

// guard runs fn; a panic in it is the workspace's bug, not a reason to take
// the user's unsaved text down with the process.
func (w *Workspace) guard(what string, fn func()) {
	if w.cfg.Strict {
		fn()
		return
	}
	defer safego.Catch(what, func(what string, r any, stack []byte) {
		w.mu.Lock()
		w.panics++
		w.lastPanic = fmt.Sprint(r)
		w.mu.Unlock()
		if on := w.cfg.OnPanic; on != nil { // the host reports it, once, and stops (R100)
			on("ui: "+what, r, stack)
			return
		}
		display.Logf("ui: internal error in %s: %v\n%s", what, r, display.Lines(stack))
		w.sayNote("Internal error (see terminal) — edits kept, save them")
	})
	fn()
}

// Panics is how many internal errors were caught (always 0 with Strict).
func (w *Workspace) Panics() (int, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.panics, w.lastPanic
}

func (w *Workspace) say(format string, args ...any) {
	w.sayNote(fmt.Sprintf(format, args...))
}

// sayNote puts line in the hint strip for msgFor from the first frame that
// looks at it: it is timed by the frame clock alone (noteUp stamps it; a
// frame that ends with it unstamped asks for the next), as the caret's
// blink is (view restartBlink, h6).
// sendNotes marks the note said between it and the call of what it returns
// as the send's (msgSend): defer w.sendNotes()() in send, finishSend, seal.
func (w *Workspace) sendNotes() func() {
	n := w.msgN
	return func() {
		if w.msgN != n {
			w.msgSend = w.msgN
		}
	}
}

func (w *Workspace) sayNote(line string) {
	w.msg, w.msgAt = line, time.Time{}
	w.msgN++
}

// sayForms says forms[0]; the header and the key line paint the longest
// of forms their room holds, else the last (definition.go, lines: what
// must stay is in every form).
func (w *Workspace) sayForms(forms []string) {
	w.say("%s", forms[0])
	w.msgForms = nil
	if len(forms) > 1 {
		w.msgForms = forms
	}
}

// forms is the strip note's forms, nil if it was said without (say).
func (w *Workspace) forms() []string {
	if len(w.msgForms) > 0 && w.msgForms[0] == w.msg {
		return w.msgForms
	}
	return nil
}

// fitForm is the longest of the note's forms within room, else its last.
func (w *Workspace) fitForm(room float32) string {
	fs := w.forms()
	for _, f := range fs {
		if w.width(f) <= room {
			return f
		}
	}
	return fs[len(fs)-1]
}

// Message is the transient note in the hint strip.
func (w *Workspace) Message() string { return w.msg }

// ---------------------------------------------------------------- focus

// target is the pane the keyboard goes to.
func (w *Workspace) target() paneID {
	if w.comp != nil {
		return paneComposer
	}
	if w.inp != nil {
		return paneInput
	}
	return w.keysRole()
}

// overlayEditor returns the editor of an open overlay box (composer or input slot).
func (w *Workspace) overlayEditor(p paneID) *view.Editor {
	switch p {
	case paneComposer:
		if w.comp != nil {
			return w.comp.ed
		}
	case paneInput:
		if w.inp != nil {
			return w.inp.ed
		}
	}
	return nil
}

// syncFocus tells every editor whether it has the keyboard.
func (w *Workspace) syncFocus(h port.Host) {
	w.hostComposer(h) // a box out of the views gives the keys back first
	w.hostInput(h)
	tgt := w.target()
	active := w.winFocused && w.modal == nil && !w.dropdown.isMenu()
	if tgt != paneRight || !w.focusIs(kindReview) {
		w.dropAim() // the keys are on something else
	} else {
		w.landPicked(h) // the review has the keys: the file picked in git's list gets the caret on its head
	}
	for _, p := range []paneID{paneComposer, paneInput} {
		if ed := w.overlayEditor(p); ed != nil {
			if want := active && p == tgt; ed.Focused() != want {
				ed.Event(paneHost{h}, port.FocusEvent{Focused: want})
			}
		}
	}
	// the focused side's shown tab has the keys; no other view of any side
	for p := range w.sides {
		s := &w.sides[p]
		for _, v := range s.tabs {
			want := active && (tgt == paneLeft || tgt == paneRight) && paneID(p) == w.kside && v == s.cur && v != w.emptyTab
			switch l := w.listOfTab(v); {
			case v.kind == kindKeys && !want:
				v.keys.mark = [2]int{} // a composition ends with the keys leaving, as an editor's does
			case v.kind == kindFile:
				if v.ed.Focused() != want {
					v.ed.Event(paneHost{h}, port.FocusEvent{Focused: want})
				}
			case v.kind == kindReview && w.gitUp(): // git's list has the keys while it shows (listOfTab), never the code list
				if cl := w.rv.code.list; cl != nil && cl.HasFocus() {
					cl.Event(paneHost{h}, port.FocusEvent{Focused: false})
				}
				if l.HasFocus() != want {
					l.Event(paneHost{h}, port.FocusEvent{Focused: want})
				}
			case v.kind == kindReview && w.rv.code.list != nil:
				l = w.rv.code.list
				want = want && w.listOfTab(v) != nil // a review with no document has no caret
				fallthrough
			case l != nil:
				if l.HasFocus() != want {
					l.Event(paneHost{h}, port.FocusEvent{Focused: want})
				}
			}
		}
	}
	h.Invalidate()
}

// setFocus gives the keys to role p: the file (paneLeft) or the list
// (paneRight). A role no side shows is shown first where its tab is: the
// file, or the review (else the results shown last).
func (w *Workspace) setFocus(h port.Host, p paneID) {
	switch {
	case p == paneLeft && w.fileSide() == noSide:
		if v := w.fileTab(w.cur); v != nil {
			w.setCur(w.whereIs(v), v)
		}
	case p == paneRight && w.listSide() == noSide:
		for _, v := range []*vtab{w.reviewTab(), w.lastResults()} {
			if v != nil {
				w.setCur(w.whereIs(v), v)
				break
			}
		}
	}
	s := noSide
	switch p {
	case paneLeft:
		s = w.fileSide()
	case paneRight:
		s = w.listSide()
	}
	if w.sideOf(s) == nil {
		return
	}
	w.focusSide(h, s)
}

// paneHost is the host an editor inside a pane sees: the window's, except
// that focus is the workspace's to give.
type paneHost struct{ port.Host }

// keysHost is the host of whatever has the keys: a paste it asks for is
// owed to that (Workspace.pasteAsk, keysOwner), so an answer that comes
// after the keys moved (the code's paste, then cmd-F; a box's, then esc)
// is dropped with a line, never put in another text. One owed, not a
// count: Gio answers once a frame however many were asked.
type keysHost struct {
	paneHost
	w *Workspace
}

// pasteDone is pasteAsk once its answer came: another answer is stale.
var pasteDone = new(int)

func (k keysHost) RequestPaste() { k.w.pasteAsk = k.w.keysOwner(); k.paneHost.RequestPaste() }

// keysOwner is what has the keys: the review pane's list, or the editor
// of the box, the comment box or the file.
func (w *Workspace) keysOwner() any {
	if k := w.keysFocused(); k != nil {
		return k
	}
	if w.target() == paneRight {
		if l := w.focusedList(); l != nil {
			return l
		}
	}
	return w.targetEditor()
}

func (paneHost) RequestFocus() {}

type nopHost struct{}

func (nopHost) Invalidate()            {}
func (nopHost) InvalidateAt(time.Time) {}
func (nopHost) WriteClipboard(string)  {}
func (nopHost) RequestPaste()          {}
func (nopHost) SetCursor(port.Cursor)  {}
func (nopHost) RequestFocus()          {}

// ---------------------------------------------------------------- what tests and scripts read

// Summary is the state of the loop in numbers.
type Summary struct {
	File                    string // the file in the file pane
	Drafts, Sent, Comments  int
	Batches                 int
	Reviewed, Total, Lapsed int
	Complete                bool // the coverage check passed (R81)
}

// Summary returns the state of the loop.
func (w *Workspace) Summary() Summary {
	s := Summary{File: w.cur.path, Batches: len(w.cfg.Book.Batches())}
	for _, v := range w.trayList() { // the ones on removed lines too
		s.Comments++
		switch v.State {
		case comments.Open:
			s.Drafts++
		case comments.Sent:
			s.Sent++
		}
	}
	if w.rv.shown != nil {
		p := w.progressNow()
		s.Reviewed, s.Total, s.Lapsed, s.Complete = p.Reviewed, p.Total, p.Lapsed, p.Complete
	}
	return s
}

// Text is the text of the file in the file pane.
func (w *Workspace) Text() string { return w.cur.ed.Text() }

// FileEditor is the editor of the file pane.
func (w *Workspace) FileEditor() *view.Editor { return w.cur.ed }

// Document is the open document of the file in the file pane.
func (w *Workspace) Document() *view.Document { return w.cur.doc }

// Composing reports whether the comment box is open.
func (w *Workspace) Composing() bool { return w.comp != nil }

// Focus names the view that has the keyboard: the focused side's shown
// tab ("file", "review", "results"), "comment", or the input slot's kind
// ("find", "search").
func (w *Workspace) Focus() string {
	switch t := w.target(); t {
	case paneLeft, paneRight:
		if v := w.focusedTab(); v != nil {
			return v.kind.String()
		}
	case paneComposer:
		return "comment"
	case paneInput:
		return w.inp.kind.String()
	}
	return "file"
}

// CaretIn names the text view that holds the caret and the keyboard as the
// views themselves report it (Focused): "file", "review", "results",
// "comment", or "none". Focus says which view the workspace means to have
// the keys; this says which view was told, so a test sees a caret left
// blinking elsewhere.
func (w *Workspace) CaretIn() string {
	var in []string
	told := func(k tabKind) {
		for p := range w.sides {
			for _, v := range w.sides[p].tabs {
				if v.kind != k {
					continue
				}
				l := w.rv.code.list // the review's, its document or not
				if v.kind == kindResults {
					l = v.res.list
				}
				if v.kind == kindFile && v.ed.Focused() || v.kind != kindFile && l != nil && l.HasFocus() {
					in = append(in, k.String())
				}
			}
		}
	}
	told(kindFile)
	for _, p := range []paneID{paneComposer, paneInput} {
		if ed := w.overlayEditor(p); ed != nil && ed.Focused() {
			name := "comment"
			if p == paneInput {
				name = w.inp.kind.String()
			}
			in = append(in, name)
		}
	}
	told(kindResults)
	told(kindReview)
	if w.keysFocused() != nil && w.winFocused { // the Keys tab's filter: no view to tell
		in = append(in, kindKeys.String())
	}
	if len(in) == 0 {
		return "none"
	}
	return strings.Join(in, "+")
}

// LanesSettling reports whether a list the last frame painted (the
// review's code view, a multibuffer) left scrollbar ticks to place in the
// frames after (view.List.LaneSettling): the frames until it is false
// move ticks only. For tests that compare whole frames (testrig frame-is).
func (w *Workspace) LanesSettling() bool {
	lists := []*view.List{w.rv.code.list}
	for _, p := range w.results() {
		lists = append(lists, p.list)
	}
	for _, l := range lists {
		if l != nil && l.LaneSettling() {
			return true
		}
	}
	return false
}

// LanesLeft is the work the lists LanesSettling asks about have still to
// do before their heights stop moving (view.List.SettleLeft), summed.
func (w *Workspace) LanesLeft() int {
	lists := []*view.List{w.rv.code.list}
	for _, p := range w.results() {
		lists = append(lists, p.list)
	}
	n := 0
	for _, l := range lists {
		if l != nil {
			n += l.SettleLeft()
		}
	}
	return n
}

// Busy reports whether background work is under way (while the workspace is
// open): finding the repository's root (topKnown), a save or merge of an open file, a review being loaded or due
// while shown (a save or merge whose result the UI goroutine has not taken in yet
// counts: the review will reload for it; a load due for a review off the screen
// does not: none runs till it is shown, ReviewDue says it),
// a send waiting for a save, a file being read, or the outbox with a batch or an agent's event
// it has not handled yet or a call to the agent in flight (idle.go).
func (w *Workspace) Busy() bool {
	w.mu.Lock()
	closed := w.closed
	w.mu.Unlock()
	if closed {
		return false
	}
	if w.topKnown != nil {
		select {
		case <-w.topKnown:
		default:
			return true // gitTop is still finding the repository's root
		}
	}
	if w.modal != nil && w.modal.busy {
		return true // the close modal's Save all or Discard all runs
	}
	if w.entries.Load() > 0 || w.rechecks.Load() > 0 {
		return true // a document's entry, or an open name, being resolved (R108)
	}
	if w.codeBuilding() || w.rv.code.foldJob != nil || w.bulkFolding() || w.rv.code.src != nil && w.reviewTab() != nil && w.rv.code.src.TintsBusy() {
		// the review's composite is being built, or a fold-all or a bulk
		// tick's folds applied, a slice a frame (R102), or a file's diff
		// made off the UI goroutine (R117): with the review tab open, whose
		// frames land it (patchTinted); a closed review's lands nowhere
		return true
	}
	if w.rv.code.dirty && w.rv.code.src != nil && w.reviewTab() != nil {
		return true // files landed, or diffs settled (R117), during a build: the next frame patches or builds them in
	}
	if w.dropdown.open() && (w.dropdown.rows == nil || w.dropdown.reading) {
		return true // the dropdown's directory, or the outline's declarations, being read
	}
	if w.inp != nil && (w.inp.symWS != nil && w.inp.symWS.asking || w.inp.symFile != nil && w.inp.symFile.reading) {
		return true // a symbol query or outline parse is in flight
	}
	if w.MarksSettling() || w.blameBusy() {
		return true // a file tab's change marks or git blame being made
	}
	if w.rv.loading || w.rv.relaying || w.rv.git.running || w.rv.looking || w.files.asking || ((w.reviewDirty.Load() || w.rv.again || w.rv.againNext) && w.rv.off == "" && w.reviewShown()) || w.sendPending || w.sealing || w.outboxBusy() {
		return true
	}
	w.mu.Lock()
	res := w.rvRes != nil || w.treeRes != nil || len(w.flights) > 0 || w.checks > 0 || w.copying > 0
	w.mu.Unlock()
	if res {
		return true
	}
	for _, t := range w.tabs {
		if t.doc.Busy() || t.doc.CanMergeDisk() {
			return true
		}
		if hash, _ := t.doc.SeenHash(); hash != t.seen {
			return true // a save or merge ended; the next poll reloads the review for it
		}
	}
	return false
}

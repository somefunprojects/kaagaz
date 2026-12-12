package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/demoagent"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// LoopOptions say where one run of the loop lives.
type LoopOptions struct {
	// Root is the working tree. Base, if set, is a commit read from the
	// repository (source B: complete only as far as the repository is
	// honest): by ruling R25 the commit the session's worktree was created
	// from, as the harness supplies it (cmd/kgz -base). When Base is ""
	// (including MergeBase: true), the base is the merge base of HEAD and
	// the default branch, recomputed at each load (R25a).
	Root, Base string
	MergeBase  bool
	// StateDir holds the comments' sidecar and the review marks: per user,
	// outside the working tree.
	StateDir string
	// Open is the file shown first (under Root).
	Open string
	Font port.FontSpec
	// AgentDelay is how long the stand-in agent works before it writes.
	// ManualAgent leaves it to the caller (Agent.RunPending): scripts.
	AgentDelay  time.Duration
	ManualAgent bool
	// DropFirst makes the stand-in agent lose the connection during the
	// first send, so that the batch becomes UNCERTAIN.
	DropFirst bool
	Strict    bool
	TabMarks  bool // Config.TabMarks
	// QuestionWait is Config.QuestionWait: how long an agent's question
	// waits before dt declines it.
	QuestionWait time.Duration
	Quit         func() // Config.Quit
	// Port, if set, is the way to the agent in place of the stand-in agent
	// (which is then never started): for example the text-sink route over
	// the control channel's hub (wire.TextRoute), when a host types batches
	// into its terminal.
	Port agentport.Port
	// Store, if set, is the files' store in place of the local disk: a test
	// that decides the order files are read in (testrig's hold-read).
	Store filestore.Store
	// Marks, if set, is the review marks' store in place of marks.json
	// under StateDir: a test that counts the store's reads and writes
	// (testrig Options.Marks).
	Marks reviewdoc.Store
	// Keys is the window's keys (Config.Window: dt -keys); nil, dt's own.
	Keys *Keymap
	// SolidCaret is Config.SolidCaret.
	SolidCaret bool
}

// Loop is the whole end-to-end loop wired up: a workspace, its comments and
// marks on disk, and the stand-in agent behind agentport.Port.
type Loop struct {
	W     *Workspace
	Agent *demoagent.Agent
	Book  *comments.Book
	opts  LoopOptions
	stop  func()
}

// OpenLoop opens the loop on a working tree.
func OpenLoop(o LoopOptions) (*Loop, error) {
	root, err := comments.Canonical(o.Root)
	if err != nil {
		return nil, err
	}
	o.Root = root
	// The state directory holds the marks and the comments: refused inside
	// the tree the agent writes (R23).
	state, err := changeset.StateOutside(root, o.StateDir)
	if err != nil {
		return nil, err
	}
	o.StateDir = state
	if err := diskguard.MkdirAll(o.StateDir, 0o755); err != nil {
		return nil, err
	}
	autoBase := o.Base == ""
	book, err := comments.OpenWorkspace(root, comments.PerUser{Dir: filepath.Join(o.StateDir, "comments")}, comments.Options{})
	if err != nil {
		if errors.Is(err, comments.ErrLocked) {
			return nil, fmt.Errorf("another kgz has this workspace open (%w)", err)
		}
		return nil, err
	}
	agent := demoagent.New(root)
	agent.Batch = book.Batch
	if o.AgentDelay > 0 {
		agent.Delay = o.AgentDelay
	}
	if o.DropFirst {
		agent.Fake.Script(demoagent.Session, fake.Drop(true))
	}
	var p agentport.Port = agent.Port()
	poke := func(paths []string) error { return agent.Revise(paths...) }
	if o.Port != nil {
		p, poke, o.ManualAgent = o.Port, nil, true
	}
	var store filestore.Store = filestore.Local{Poll: 250 * time.Millisecond}
	if o.Store != nil {
		store = o.Store
	}
	var marks reviewdoc.Store = o.Marks
	var marksNote string
	if marks == nil {
		if fs, err := reviewdoc.OpenFileStore(filepath.Join(o.StateDir, "marks.json")); err != nil {
			marks, marksNote = reviewdoc.NewMemStore(), fmt.Sprintf("review marks kept in memory only (%v)", err)
		} else {
			marks = fs
		}
	}
	w, err := New(Config{
		Root: root, Base: o.Base, AutoBase: autoBase, Font: o.Font, Book: book, Strict: o.Strict, TabMarks: o.TabMarks,
		MadeOnHost:   true, // OpenLoop runs on the host's UI goroutine (onUI)
		Store:        store,
		Marks:        marks,
		Port:         p,
		Poke:         poke,
		QuestionWait: o.QuestionWait,
		Quit:         o.Quit,
		Window:       o.Keys,
		SolidCaret:   o.SolidCaret,
	}, o.Open)
	if err != nil {
		book.Close()
		return nil, err
	}
	if marksNote != "" {
		w.say("%s", display.SafeLine(marksNote))
	}
	l := &Loop{W: w, Agent: agent, Book: book, opts: o}
	if !o.ManualAgent {
		l.stop = agent.Start()
	}
	return l, nil
}

// Busy reports whether the loop has work under way: the workspace's (see
// Workspace.Busy) or, when the stand-in agent acts on its own, a prompt it
// has received and not yet handled. A stand-in agent driven by hand
// (ManualAgent) has no work of its own: its prompts wait for RunAgent.
func (l *Loop) Busy() bool {
	if l.W.Busy() {
		return true
	}
	return l.stop != nil && l.Agent.Pending()
}

// RunAgent has the stand-in agent handle its pending prompts now, on the
// caller's goroutine, and returns how many there were. The open files are
// then looked at at once, as a watch event would make them (the agent
// writes the disk), so that what it wrote is the workspace's work and Busy
// counts it, not a poll's some time later.
func (l *Loop) RunAgent() int {
	n := l.Agent.RunPending()
	if n > 0 {
		l.W.checkDisk()
	}
	return n
}

// StartAgent lets the stand-in agent act on its own from now on (after a
// script that drove it by hand).
func (l *Loop) StartAgent() {
	if l.stop == nil && l.opts.Port == nil {
		l.stop = l.Agent.Start()
	}
}

// Close ends the run. Everything that must outlive it is on disk already,
// but for a save the person asked for that failed: the error names it.
func (l *Loop) Close() error {
	if l.stop != nil {
		l.stop()
		l.stop = nil
	}
	l.W.Close()
	var failed []string
	var marksErr error // kept whole so errors.Is(err, reviewdoc.ErrMarksNotWritten) holds
	if err := l.W.NotKept(); err != nil {
		failed = append(failed, err.Error())
	}
	if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
		// the marks written behind: on disk before Close returns, or said
		if err := b.Flush(reviewdoc.FlushWait); err != nil {
			failed = append(failed, err.Error())
			marksErr = err
		}
	}
	for _, t := range l.W.tabs {
		if why := t.doc.SaveFailure(); why != "" {
			failed = append(failed, fmt.Sprintf("%s not saved: %s", t.path, why))
		}
	}
	err := l.Book.Close()
	if len(failed) > 0 {
		slices.Sort(failed)
		return errors.Join(&joinedSentence{msg: strings.Join(failed, "; "), wrapped: marksErr}, err)
	}
	return err
}

// Sample is the file the demo script works on.
const Sample = "geometry.go"

// SampleText is its content.
const SampleText = `// Package geometry is a small sample for the kaagaz demo loop: edit it,
// comment on it, send the comments to the stand-in agent, review what it did.
package geometry

import "math"

// Point is a position in logical pixels.
type Point struct{ X, Y float64 }

// Rect is an axis-aligned rectangle.
type Rect struct{ Min, Max Point }

// Dx returns the width of r.
func (r Rect) Dx() float64 { return r.Max.X - r.Min.X }

// Dy returns the height of r.
func (r Rect) Dy() float64 { return r.Max.Y - r.Min.Y }

// Area returns the area of r.
func (r Rect) Area() float64 {
	w := r.Dx()
	h := r.Dy()
	return w * h
}

// Contains reports whether p is inside r.
func (r Rect) Contains(p Point) bool {
	return p.X >= r.Min.X && p.X < r.Max.X && p.Y >= r.Min.Y && p.Y < r.Max.Y
}

// Dist returns the distance between p and q.
func Dist(p, q Point) float64 {
	return math.Hypot(q.X-p.X, q.Y-p.Y)
}

// Scale returns r scaled by s around the origin.
func (r Rect) Scale(s float64) Rect {
	return Rect{Point{r.Min.X * s, r.Min.Y * s}, Point{r.Max.X * s, r.Max.Y * s}}
}

// Union returns the smallest rectangle that holds r and o.
func (r Rect) Union(o Rect) Rect {
	return Rect{
		Point{math.Min(r.Min.X, o.Min.X), math.Min(r.Min.Y, o.Min.Y)},
		Point{math.Max(r.Max.X, o.Max.X), math.Max(r.Max.Y, o.Max.Y)},
	}
}

// Empty reports whether r holds no point.
func (r Rect) Empty() bool { return r.Dx() <= 0 || r.Dy() <= 0 }

// Center returns the middle of r.
func (r Rect) Center() Point {
	return Point{(r.Min.X + r.Max.X) / 2, (r.Min.Y + r.Max.Y) / 2}
}
`

// ScratchFiles are the files of a demo workspace: the sample, the agent's
// notes file, and copies of a few files of the repository at repo (its
// port/port.go and README.md), if they can be read.
func ScratchFiles(repo string) map[string]string {
	files := map[string]string{Sample: SampleText, demoagent.Notes: "# Notes from the agent\n"}
	if repo != "" {
		for _, p := range []string{"port/port.go", "README.md"} {
			if data, err := diskguard.ReadFile(filepath.Join(repo, filepath.FromSlash(p))); err == nil && len(data) < 1<<20 {
				files[p] = string(data)
			}
		}
	}
	return files
}

// joinedSentence is Close's one sentence for everything not kept; it still
// unwraps to the marks error so a caller can recognise ErrMarksNotWritten.
type joinedSentence struct {
	msg     string
	wrapped error
}

func (j *joinedSentence) Error() string { return j.msg }
func (j *joinedSentence) Unwrap() error { return j.wrapped }

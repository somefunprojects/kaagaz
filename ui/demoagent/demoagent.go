// Package demoagent is the stand-in for an agent session in the demo loop:
// a scriptable agentport/fake.Agent with a small brain that, for every batch
// of comments it receives, changes the files ON DISK the way a real agent
// does (it never touches the editor's buffers), answers each comment and
// ends its turn.
//
// What it does is deterministic. For each comment:
//
//   - "rename A to B": every A on the commented lines becomes B (edited);
//   - a body ending in "?": no edit of the file, a reply, and the question
//     with a stock answer appended to NOTES.md (replied);
//   - anything else: a comment line holding the request is inserted above
//     the commented lines (edited).
//
// The first comment of every batch also adds a line to NOTES.md, so that a
// turn changes more than one file. Revise changes every line the agent
// wrote once more, as an agent going over its work again would.
//
// It is faked in one more way: it reads the batch from a function the
// editor hands it (comments.Book.Batch) instead of parsing the prompt text.
package demoagent

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// Session is the id of the agent's one session.
const Session agentport.SessionID = "demo"

// Notes is the second file every turn touches.
const Notes = "NOTES.md"

// Agent is the stand-in agent.
type Agent struct {
	Fake *fake.Agent
	Root string
	// Batch returns a sealed batch by id.
	Batch func(comments.BatchID) (comments.Batch, bool)
	// Delay is how long the agent "works" before it writes (Start only).
	Delay time.Duration

	mu      sync.Mutex
	handled int
	revised int
	turns   int
}

// New returns an agent working in root, with one idle, active session that
// can queue prompts.
func New(root string) *Agent {
	f := fake.New(agentport.SessionInfo{
		ID: Session, Title: "stand-in agent", Agent: "fake", Root: root,
		Caps: agentport.Caps{Queue: true}, State: agentport.StateIdle, Active: true,
	})
	return &Agent{Fake: f, Root: root, Delay: 1500 * time.Millisecond}
}

// Port is the agent as the editor sees it.
func (a *Agent) Port() agentport.Port { return a.Fake }

// Start makes the agent act on its own: it looks for new prompts, works for
// Delay, then writes. stop ends that and waits for it.
func (a *Agent) Start() (stop func()) {
	quit, done := make(chan struct{}), make(chan struct{})
	// guarded: a bug in the stand-in agent must not end the editor's
	// process (it is logged, and the agent stops acting on its own)
	safego.Go("stand-in agent", safego.Unowned, func() {
		defer close(done)
		for {
			select {
			case <-quit:
				return
			case <-time.After(40 * time.Millisecond):
			}
			if !a.Pending() {
				continue
			}
			select {
			case <-quit:
				return
			case <-time.After(a.Delay):
			}
			a.RunPending()
		}
	})
	return func() { close(quit); <-done }
}

// Pending reports whether a prompt waits for the agent.
func (a *Agent) Pending() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.Fake.Received(Session)) > a.handled
}

// Turns is the number of turns the agent has ended.
func (a *Agent) Turns() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.turns
}

// RunPending handles every prompt received and not yet handled, now, on the
// caller's goroutine, and returns how many that were.
func (a *Agent) RunPending() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	rec := a.Fake.Received(Session)
	n := 0
	for a.handled < len(rec) {
		p := rec[a.handled]
		a.handled++
		a.turn(p)
		a.turns++
		n++
	}
	return n
}

var renameRE = regexp.MustCompile(`(?i)\brename\s+([A-Za-z_][A-Za-z0-9_]*)\s+to\s+([A-Za-z_][A-Za-z0-9_]*)`)

func (a *Agent) turn(p agentport.Prompt) {
	if a.Batch == nil {
		a.Fake.EndTurn(Session, p.Key, agentport.StopError)
		return
	}
	b, ok := a.Batch(comments.BatchID(p.Key))
	if !ok {
		a.Fake.EndTurn(Session, p.Key, agentport.StopError)
		return
	}
	type answer struct {
		id      comments.ID
		outcome comments.Outcome
		note    string
	}
	var answers []answer
	var notes []string
	for i, it := range b.Items {
		body := oneLine(it.Body)
		outcome, note := a.edit(it, body)
		answers = append(answers, answer{it.Comment, outcome, note})
		if i == 0 {
			notes = append(notes, fmt.Sprintf("- %s (%s:%d): %s", it.Comment, it.Path, it.Anchor.Lines.First, body))
		}
		if strings.HasSuffix(body, "?") {
			notes = append(notes, fmt.Sprintf("- Q %s: %s\n  A: it is like that on purpose; say if it should change.", it.Comment, body))
		}
	}
	if len(notes) > 0 {
		a.appendNotes(notes)
	}
	for _, an := range answers {
		a.Fake.Reply(Session, p.Key, an.id, an.outcome, an.note)
	}
	a.Fake.EndTurn(Session, p.Key, agentport.StopEndTurn)
}

// edit makes the change one comment asks for and returns the answer.
func (a *Agent) edit(it comments.Item, body string) (comments.Outcome, string) {
	if strings.HasSuffix(body, "?") {
		return comments.Replied, "answered in " + Notes
	}
	full := filepath.Join(a.Root, filepath.FromSlash(it.Path))
	data, err := os.ReadFile(full)
	if err != nil {
		return comments.Declined, "cannot read " + it.Path
	}
	text := string(data)
	quote := it.Anchor.Quote
	at := nearest(text, quote, it.Anchor.Lines.First)
	if at < 0 || quote == "" {
		// a point comment, or text that is not on disk (not saved): go by line
		at = lineStart(text, max(1, it.Anchor.Lines.First))
		quote = ""
	}
	ls := strings.LastIndexByte(text[:at], '\n') + 1
	le := at + len(quote)
	if i := strings.IndexByte(text[le:], '\n'); i >= 0 {
		le += i + 1
	} else {
		le = len(text)
	}
	if m := renameRE.FindStringSubmatch(body); m != nil {
		old := text[ls:le]
		neu := regexp.MustCompile(`\b`+regexp.QuoteMeta(m[1])+`\b`).ReplaceAllString(old, m[2])
		if neu == old {
			return comments.Declined, m[1] + " does not occur on those lines"
		}
		if err := writeFile(full, text[:ls]+neu+text[le:]); err != nil {
			return comments.Declined, err.Error()
		}
		return comments.Edited, "renamed " + m[1] + " to " + m[2]
	}
	indent := text[ls : ls+len(text[ls:le])-len(strings.TrimLeft(text[ls:le], " \t"))]
	line := indent + commentLine(it.Path, "NOTE(agent): "+body) + "\n"
	if err := writeFile(full, text[:ls]+line+text[ls:]); err != nil {
		return comments.Declined, err.Error()
	}
	return comments.Edited, "added a note above line " + fmt.Sprint(it.Anchor.Lines.First)
}

// Revise changes every line the agent wrote in root's files once more.
// It is the agent editing again without being asked: no turn, no answer.
func (a *Agent) Revise(paths ...string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.revised++
	tag := fmt.Sprintf(" [revised %d]", a.revised)
	strip := regexp.MustCompile(` \[revised \d+\]`)
	changed := false
	for _, p := range append(paths, Notes) {
		full := filepath.Join(a.Root, filepath.FromSlash(p))
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		lines := strings.SplitAfter(string(data), "\n")
		touched := false
		for i, l := range lines {
			if !strings.Contains(l, "NOTE(agent): ") && !(p == Notes && strings.HasPrefix(l, "- ")) {
				continue
			}
			body, nl := strings.TrimSuffix(l, "\n"), strings.HasSuffix(l, "\n")
			body = strip.ReplaceAllString(body, "")
			if strings.HasSuffix(body, " -->") {
				body = strings.TrimSuffix(body, " -->") + tag + " -->"
			} else {
				body += tag
			}
			if nl {
				body += "\n"
			}
			lines[i], touched = body, true
		}
		if touched {
			if err := writeFile(full, strings.Join(lines, "")); err != nil {
				return err
			}
			changed = true
		}
	}
	if !changed {
		return fmt.Errorf("the agent has written nothing yet")
	}
	return nil
}

func (a *Agent) appendNotes(lines []string) {
	full := filepath.Join(a.Root, Notes)
	data, _ := os.ReadFile(full)
	text := string(data)
	if text == "" {
		text = "# Notes from the agent\n"
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	writeFile(full, text+strings.Join(lines, "\n")+"\n")
}

// writeFile replaces a file in one step, so that a reader sees the old text
// or the new, never half of one.
func writeFile(name, text string) error {
	tmp := name + ".agent-tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, name)
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 160 {
		s = s[:160]
		for len(s) > 0 && s[len(s)-1]&0xC0 == 0x80 {
			s = s[:len(s)-1]
		}
		if len(s) > 0 && s[len(s)-1] >= 0xC0 {
			s = s[:len(s)-1]
		}
		s += "…"
	}
	return strings.ReplaceAll(s, "*/", "* /")
}

func commentLine(path, s string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".html", ".xml":
		return "<!-- " + strings.ReplaceAll(s, "--", "- -") + " -->"
	case ".py", ".sh", ".yaml", ".yml", ".toml", ".mod", "":
		return "# " + s
	}
	return "// " + s
}

// nearest returns the offset of the occurrence of quote in text whose line
// is closest to line (1-based), or -1.
func nearest(text, quote string, line int) int {
	if quote == "" {
		return -1
	}
	best, bestD := -1, 0
	for from := 0; ; {
		i := strings.Index(text[from:], quote)
		if i < 0 {
			break
		}
		i += from
		d := strings.Count(text[:i], "\n") + 1 - line
		if d < 0 {
			d = -d
		}
		if best < 0 || d < bestD {
			best, bestD = i, d
		}
		from = i + 1
		for from < len(text) && text[from]&0xC0 == 0x80 {
			from++
		}
	}
	return best
}

func lineStart(text string, line int) int {
	off := 0
	for l := 1; l < line; l++ {
		i := strings.IndexByte(text[off:], '\n')
		if i < 0 {
			return off
		}
		off += i + 1
	}
	return off
}

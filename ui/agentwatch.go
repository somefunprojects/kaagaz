package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// AgentProcess is implemented by a Port that runs the agent itself as a
// process of the editor (ui/agentproc, cmd/dt -acp). The strip shows its
// phase ("starting", "ready", "working", "asking", "ended") and detail (the
// reason it ended, its pid). Any goroutine.
type AgentProcess interface {
	AgentStatus() (phase, detail string)
}

// DefaultQuestionWait is Config.QuestionWait when it is zero: how long an
// agent's question waits for the person before dt declines it and says so.
const DefaultQuestionWait = 10 * time.Minute

// agentWatch follows the active session of a Port that can carry answers
// (agentport.Answerer) or runs the agent itself (AgentProcess): its state,
// its questions, when it was last heard. Questions are never answered by
// themselves: the person answers (cmd-alt-Y allow once, cmd-alt-N deny),
// or, after Config.QuestionWait, dt declines and the strip says so.
type agentWatch struct {
	on     bool
	sid    agentport.SessionID
	cancel func()

	mu        sync.Mutex
	state     agentport.State
	known     bool
	questions []*pendingQ
	heard     time.Time // wall clock of the last event (any goroutine)
	answers   []answerResult
	lastEnd   string // how the last turn ended, when not normally
	// shown is the question the latest frame painted (sawQuestion).
	// The keys answer it and only it, by identity: a question that
	// arrived since was never seen, so it is not what the person meant.
	shown *pendingQ
}

// pendingQ is an agent's question waiting for the person.
type pendingQ struct {
	q     agentport.Question
	key   string
	files string    // the files the request names (Question.Files), for the strip
	at    time.Time // frame clock when first shown (UI goroutine)
	busy  bool      // an answer is on its way
}

type answerResult struct {
	q    *pendingQ
	said string // what the strip says of it
	err  error
}

// watchAgent subscribes to the active session, if the Port is one the
// workspace can show the state of. New calls it once the outbox exists.
func (w *Workspace) watchAgent() {
	_, ans := w.cfg.Port.(agentport.Answerer)
	_, proc := w.cfg.Port.(AgentProcess)
	if !ans && !proc {
		return
	}
	s, err := agentport.Active(context.Background(), w.cfg.Port)
	if err != nil {
		return
	}
	w.ag.on, w.ag.sid = true, s.ID
	cancel, err := w.guardPort(w.cfg.Port).Subscribe(s.ID, w.agentEvent)
	if err != nil {
		w.say("Agent session not followed: %s", display.SafeLine(err.Error()))
		return
	}
	w.ag.cancel = cancel
}

// unwatchAgent ends the subscription (Close).
func (w *Workspace) unwatchAgent() {
	if w.ag.cancel != nil {
		w.ag.cancel()
		w.ag.cancel = nil
	}
}

// agentEvent is called by the Port, one event at a time, off the UI
// goroutine. It must not call the Port.
func (w *Workspace) agentEvent(ev agentport.Event) {
	a := &w.ag
	a.mu.Lock()
	a.heard = time.Now()
	switch ev.Kind {
	case agentport.EvSession:
		a.state, a.known = ev.Session.State, true
		if a.state != agentport.StateRequiresAction {
			// the agent no longer waits on any question (answered, or
			// its turn ended and the port withdrew them)
			a.questions = nil
		}
	case agentport.EvQuestion:
		if ev.Question != nil {
			a.questions = append(a.questions, &pendingQ{q: *ev.Question, key: ev.Key, files: w.filesName(ev.Question.Files)})
		}
	case agentport.EvTurnStart:
		a.lastEnd = ""
	case agentport.EvTurnEnd:
		kept := a.questions[:0]
		for _, q := range a.questions {
			if ev.Key != "" && q.key != "" && q.key != ev.Key {
				kept = append(kept, q)
			}
		}
		a.questions = kept
		a.lastEnd = ""
		if ev.Stop != agentport.StopEndTurn {
			a.lastEnd = string(ev.Stop)
			if ev.Detail != "" {
				a.lastEnd += ": " + display.SafeLine(ev.Detail)
			}
		}
	}
	a.mu.Unlock()
	w.wakeUp()
}

// questionFiles is how many of a request's files the strip names; the
// rest are counted.
const questionFiles = 2

// filesName names the files a request is about (Question.Files), for the
// strip: the first questionFiles of them, then how many more; "" for none.
func (w *Workspace) filesName(fs []agentport.Location) string {
	var names []string
	for i, f := range fs {
		if i == questionFiles {
			names = append(names, fmt.Sprintf("+%d more", len(fs)-i))
			break
		}
		names = append(names, w.placeName(f.Path, f.Line))
	}
	return strings.Join(names, ", ")
}

// placeName is a path the agent reported, for the strip: relative to the
// workspace when inside it, escaped (the path is the agent's data).
func (w *Workspace) placeName(p string, line int) string {
	if filepath.IsAbs(p) {
		// the agent may spell the root another way (/var vs /private/var)
		cands := []string{p}
		if c, err := diskguard.EvalSymlinks(p); err == nil {
			cands = append(cands, c)
		}
		for _, c := range cands {
			if r, err := filepath.Rel(w.cfg.Root, c); err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
				p = filepath.ToSlash(r)
				break
			}
		}
	}
	p = display.SafeLine(p)
	if line > 0 {
		p += fmt.Sprintf(":%d", line)
	}
	return p
}

// pollAgent runs every frame on the UI goroutine: it stamps new questions
// with the frame clock, applies answers that came back, declines a
// question that waited too long, and asks for the frames the strip's clock
// needs.
func (w *Workspace) pollAgent(h port.Host) {
	a := &w.ag
	if !a.on {
		return
	}
	a.mu.Lock()
	res := a.answers
	a.answers = nil
	var due *pendingQ
	var oldest time.Time
	for _, q := range a.questions {
		if q.at.IsZero() {
			q.at = w.now
		}
		if oldest.IsZero() || q.at.Before(oldest) {
			oldest = q.at
		}
		if !q.busy && due == nil && w.questionWait() > 0 && w.now.Sub(q.at) >= w.questionWait() {
			due = q
		}
	}
	pending := len(a.questions) > 0
	a.mu.Unlock()
	for _, r := range res {
		if r.err != nil {
			w.say("Failed to send answer for %q: %s", r.q.q.Title, display.SafeLine(r.err.Error()))
			continue
		}
		w.say("%s", r.said)
	}
	if due != nil {
		w.answer(due, false, fmt.Sprintf("no answer in %v", w.questionWait()))
	}
	if pending && h != nil {
		// the strip counts the wait in minutes
		h.InvalidateAt(w.now.Add(30 * time.Second))
		if wait := w.questionWait(); wait > 0 {
			h.InvalidateAt(oldest.Add(wait))
		}
	}
}

func (w *Workspace) questionWait() time.Duration {
	if w.cfg.QuestionWait == 0 {
		return DefaultQuestionWait
	}
	return max(w.cfg.QuestionWait, 0)
}

// pendingQuestion is the oldest question with no answer on its way.
func (w *Workspace) pendingQuestion() (*pendingQ, int) {
	a := &w.ag
	a.mu.Lock()
	defer a.mu.Unlock()
	var first *pendingQ
	n := 0
	for _, q := range a.questions {
		if q.busy {
			continue
		}
		n++
		if first == nil {
			first = q
		}
	}
	return first, n
}

// answersOnTheWay is how many of the person's answers are still being
// carried to the agent.
func (w *Workspace) answersOnTheWay() int {
	a := &w.ag
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, q := range a.questions {
		if q.busy {
			n++
		}
	}
	return n
}

// answerKey handles cmd-alt-Y (allow) and cmd-alt-N (deny). It answers
// the question the strip showed last, by identity, never whichever is
// oldest when the key lands: if that question is gone (withdrawn,
// declined for waiting too long, already answered), nothing is answered
// and the strip says so. It reports whether the key was taken.
func (w *Workspace) answerKey(allow bool) bool {
	a := &w.ag
	a.mu.Lock()
	shown, live, waiting := a.shown, false, false
	for _, q := range a.questions {
		waiting = waiting || !q.busy
		live = live || (q == shown && !q.busy)
	}
	a.mu.Unlock()
	switch {
	case live:
		w.answer(shown, allow, "")
	case shown != nil:
		w.say("Request %q is no longer pending", shown.title())
	case waiting:
		w.say("Agent request is not visible yet")
	default:
		return false
	}
	return true
}

// title is the question's title for the strip's messages.
func (q *pendingQ) title() string {
	if q.q.Title == "" {
		return "its request"
	}
	return q.q.Title
}

// answer sends the person's answer (or, with timeout set, dt's decline)
// to the agent, off the UI goroutine. Allow picks the option the agent
// marked "allow once"; deny the one it marked "reject once" (or another
// reject), and with none the request is declined as cancelled, which is
// what the strip then says.
func (w *Workspace) answer(q *pendingQ, allow bool, timeout string) {
	ans, ok := w.cfg.Port.(agentport.Answerer)
	if !ok {
		w.say("Answering agent requests not supported here")
		return
	}
	opt, said := pickOption(q.q.Options, allow)
	title := q.title()
	switch {
	case timeout != "":
		said = fmt.Sprintf("Declined %q: %s (%s)", title, timeout, said)
	default:
		said = fmt.Sprintf("%s: %s", said, title)
	}
	w.ag.mu.Lock()
	q.busy = true
	w.ag.mu.Unlock()
	sid, qid := w.ag.sid, q.q.ID
	w.spawn("agent answer", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := w.shield("agent port: Answer", func() error { return ans.Answer(ctx, sid, qid, opt) })
		w.ag.mu.Lock()
		if err != nil {
			q.busy = false
		} else {
			for i, p := range w.ag.questions {
				if p == q {
					w.ag.questions = append(w.ag.questions[:i:i], w.ag.questions[i+1:]...)
					break
				}
			}
		}
		w.ag.answers = append(w.ag.answers, answerResult{q: q, said: said, err: err})
		w.ag.mu.Unlock()
		w.wakeUp()
	})
}

// pickOption chooses the option for allow or deny, and says what was done
// in the agent's terms.
func pickOption(opts []agentport.Option, allow bool) (id, said string) {
	want, also := "reject_once", "reject"
	if allow {
		want, also = "allow_once", ""
	}
	for _, o := range opts {
		if o.Kind == want {
			if allow {
				return o.ID, "allowed once"
			}
			return o.ID, "denied"
		}
	}
	if also != "" {
		for _, o := range opts {
			if strings.HasPrefix(o.Kind, also) {
				return o.ID, "denied (" + o.Name + ")"
			}
		}
	}
	if allow {
		// never "always allow" for a key that says once: decline instead
		return "", "Declined: no allow-once option"
	}
	return "", "Cancelled: no reject option"
}

// agentQuestionLine is the strip's line for a pending question, or "".
// Every caller shows it to the person (strip, tray note, host probe), so
// the keys answer it once a frame painted it (sawQuestion).
func (w *Workspace) agentQuestionLine() string {
	q, n := w.pendingQuestion()
	if q == nil {
		return ""
	}
	title := q.q.Title
	if title == "" {
		title = "permission"
	}
	s := asksHead + title
	if q.files != "" {
		s += " · on " + q.files
	}
	if !q.at.IsZero() {
		if d := w.now.Sub(q.at); d >= time.Minute {
			s += fmt.Sprintf(" · waiting %dm", int(d/time.Minute))
		}
	}
	if n > 1 {
		s += fmt.Sprintf(" · +%d more", n-1)
	}
	return s
}

const asksHead = "agent asks: "

// sawQuestion is told of what a strip painted, text cut to room, h high:
// where that shows the frame's question into its title, the keys answer it.
func (w *Workspace) sawQuestion(text string, room, h float32) {
	if w.lay.asking == nil || !strings.HasPrefix(text, asksHead) {
		return
	}
	said, m := strings.TrimSuffix(view.Fit(text, room, w.width), "…"), w.shaper.FontMetrics(w.uiFont)
	if len(said) > len(asksHead) && h >= m.Ascent+m.Descent && (strings.HasPrefix(w.lay.asks, said) || strings.HasPrefix(said, w.lay.asks)) {
		w.setShown(w.lay.asking)
	}
}

func (w *Workspace) setShown(q *pendingQ) {
	w.ag.mu.Lock()
	w.ag.shown = q
	w.ag.mu.Unlock()
}

// AgentQuestion is what the strip says of the agent's oldest pending
// question, or "" when there is none.
func (w *Workspace) AgentQuestion() string { return w.agentQuestionLine() }

// TrayNote is the note in the tray's header ("" for none).
func (w *Workspace) TrayNote() string {
	s, _ := w.trayNote()
	return s
}

// agentQuestionHints are the keys of a pending question.
func (w *Workspace) agentQuestionHints() []hint {
	if q, _ := w.pendingQuestion(); q == nil || q != w.ag.shown { // shown: the UI goroutine's own writes
		return nil // none the keys would answer (sawQuestion)
	}
	return []hint{{w.keyHint(CmdAllow), "allow once"}, {w.keyHint(CmdDeny), "deny"}}
}

// agentProcLine is the strip's line for the agent process (AgentProcess),
// when its phase says more than the batches do; ok is false otherwise.
func (w *Workspace) agentProcLine() (s string, ended bool, phase string) {
	p, ok := w.cfg.Port.(AgentProcess)
	if !ok {
		return "", false, ""
	}
	phase, detail := p.AgentStatus()
	name := ""
	if ss, err := w.cfg.Port.Sessions(context.Background()); err == nil && len(ss) == 1 {
		name = display.SafeLine(ss[0].Agent)
	}
	head := "agent"
	if name != "" {
		head += " (" + name + ")"
	}
	switch phase {
	case "ended":
		s = head + " ended"
		if detail != "" {
			s += ": " + detail
		}
		return s, true, phase
	case "starting":
		return head + ": starting…", false, phase
	}
	return head, false, phase
}

// quietFor is how long the agent has said nothing, by the wall clock.
func (w *Workspace) quietFor() time.Duration {
	w.ag.mu.Lock()
	defer w.ag.mu.Unlock()
	if w.ag.heard.IsZero() {
		return 0
	}
	return time.Since(w.ag.heard)
}

// lastTurnEnd is how the agent's last turn ended when it did not end
// normally ("lost: ..."), or "".
func (w *Workspace) lastTurnEnd() string {
	w.ag.mu.Lock()
	defer w.ag.mu.Unlock()
	return w.ag.lastEnd
}

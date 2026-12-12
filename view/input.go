package view

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// ---------------------------------------------------------------- context and when

// Context is what bindings may be conditioned on: a flat set of keys with
// string values, built for each dispatch by the focused view and the input
// layer. A boolean key holds "true" or "false".
type Context map[string]string

func (c Context) SetBool(key string, v bool) {
	if v {
		c[key] = "true"
	} else {
		c[key] = "false"
	}
}

// contextKeys are the keys a when clause may name. A clause naming another
// is a load error: a misspelt condition would otherwise never hold, silently.
var contextKeys = map[string]bool{
	"focus": true, "hasSelection": true, "multiCursor": true, "readOnly": true, "composing": true, "view": true,
}

// RegisterContextKey declares a key that an input layer or a pane will set.
func RegisterContextKey(name string) { contextKeys[name] = true }

// A when clause is a boolean expression over context keys:
//
//	expr  = or
//	or    = and { "||" and }
//	and   = unary { "&&" unary }
//	unary = "!" unary | "(" expr ")" | key | key "==" value | key "!=" value
//
// A bare key holds when its value is "true". There is nothing else: no
// regular expressions, no ordering, no nesting of contexts. Because it is
// this small, whether two clauses can hold together is decided exactly, by
// trying every assignment of the values they mention (overlaps).
type whenExpr struct {
	op   byte // 'k' key truthy, '=' key == val, '#' key != val, '!' not, '&', '|', 't' always
	key  string
	val  string
	l, r *whenExpr
}

func (w *whenExpr) eval(c Context) bool {
	switch w.op {
	case 't':
		return true
	case 'k':
		return c[w.key] == "true"
	case '=':
		return c[w.key] == w.val
	case '#':
		return c[w.key] != w.val
	case '!':
		return !w.l.eval(c)
	case '&':
		return w.l.eval(c) && w.r.eval(c)
	}
	return w.l.eval(c) || w.r.eval(c)
}

// mentions adds, per key, the values w compares it with.
func (w *whenExpr) mentions(m map[string]map[string]bool) {
	if w == nil {
		return
	}
	if w.key != "" {
		if m[w.key] == nil {
			m[w.key] = map[string]bool{"true": true, "false": true}
		}
		if w.val != "" {
			m[w.key][w.val] = true
		}
	}
	w.l.mentions(m)
	w.r.mentions(m)
}

type whenParser struct {
	toks []string
	pos  int
}

func parseWhen(s string) (*whenExpr, error) {
	if strings.TrimSpace(s) == "" {
		return &whenExpr{op: 't'}, nil
	}
	p := &whenParser{}
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == ' ' || c == '\t':
			i++
		case strings.HasPrefix(s[i:], "&&"), strings.HasPrefix(s[i:], "||"), strings.HasPrefix(s[i:], "=="), strings.HasPrefix(s[i:], "!="):
			p.toks = append(p.toks, s[i:i+2])
			i += 2
		case c == '!' || c == '(' || c == ')':
			p.toks = append(p.toks, s[i:i+1])
			i++
		default:
			j := i
			for j < len(s) && (s[j] == '.' || s[j] == '_' || s[j] == '-' || unicode.IsLetter(rune(s[j])) || unicode.IsDigit(rune(s[j]))) {
				j++
			}
			if j == i {
				return nil, fmt.Errorf("unexpected %q in condition %q", s[i:i+1], s)
			}
			p.toks = append(p.toks, s[i:j])
			i = j
		}
	}
	w, err := p.or()
	if err == nil && p.pos < len(p.toks) {
		err = fmt.Errorf("unexpected %q", p.toks[p.pos])
	}
	if err != nil {
		return nil, fmt.Errorf("condition %q: %w", s, err)
	}
	return w, nil
}

func (p *whenParser) peek() string {
	if p.pos < len(p.toks) {
		return p.toks[p.pos]
	}
	return ""
}

func (p *whenParser) or() (*whenExpr, error) {
	l, err := p.and()
	for err == nil && p.peek() == "||" {
		p.pos++
		var r *whenExpr
		if r, err = p.and(); err == nil {
			l = &whenExpr{op: '|', l: l, r: r}
		}
	}
	return l, err
}

func (p *whenParser) and() (*whenExpr, error) {
	l, err := p.unary()
	for err == nil && p.peek() == "&&" {
		p.pos++
		var r *whenExpr
		if r, err = p.unary(); err == nil {
			l = &whenExpr{op: '&', l: l, r: r}
		}
	}
	return l, err
}

func isWord(t string) bool {
	return t != "" && !strings.ContainsAny(t[:1], "!()&|=")
}

func (p *whenParser) unary() (*whenExpr, error) {
	t := p.peek()
	switch {
	case t == "!":
		p.pos++
		x, err := p.unary()
		return &whenExpr{op: '!', l: x}, err
	case t == "(":
		p.pos++
		x, err := p.or()
		if err == nil && p.peek() != ")" {
			err = errors.New("missing )")
		}
		p.pos++
		return x, err
	case !isWord(t):
		return nil, fmt.Errorf("expected a key, found %q", t)
	}
	p.pos++
	if !contextKeys[t] {
		return nil, fmt.Errorf("unknown key %q", t)
	}
	if op := p.peek(); op == "==" || op == "!=" {
		p.pos++
		v := p.peek()
		if !isWord(v) {
			return nil, fmt.Errorf("expected a value after %s", op)
		}
		p.pos++
		if op == "==" {
			return &whenExpr{op: '=', key: t, val: v}, nil
		}
		return &whenExpr{op: '#', key: t, val: v}, nil
	}
	return &whenExpr{op: 'k', key: t}, nil
}

// assignments calls f with every assignment of the keys a and b mention,
// each over the values mentioned plus one that is none of them, until f
// returns false.
func assignments(a, b *whenExpr, f func(Context) bool) {
	m := map[string]map[string]bool{}
	a.mentions(m)
	b.mentions(m)
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	vals := make([][]string, len(keys))
	for i, k := range keys {
		for v := range m[k] {
			vals[i] = append(vals[i], v)
		}
		sort.Strings(vals[i])
		vals[i] = append(vals[i], "\x00other")
	}
	c := Context{}
	var rec func(i int) bool
	rec = func(i int) bool {
		if i == len(keys) {
			return f(c)
		}
		for _, v := range vals[i] {
			c[keys[i]] = v
			if !rec(i + 1) {
				return false
			}
		}
		return true
	}
	rec(0)
}

// overlaps reports whether some context satisfies both clauses.
func overlaps(a, b *whenExpr) bool {
	found := false
	assignments(a, b, func(c Context) bool {
		found = a.eval(c) && b.eval(c)
		return !found
	})
	return found
}

// covers reports whether every context satisfying b satisfies a.
func covers(a, b *whenExpr) bool {
	all := true
	assignments(a, b, func(c Context) bool {
		all = !b.eval(c) || a.eval(c)
		return all
	})
	return all
}

// ---------------------------------------------------------------- strokes and bindings

// Stroke is a key press as the port delivers it.
type Stroke = port.Stroke

// Invocation is a command to run.
type Invocation struct {
	Command string
	Args    Args
}

// Binding binds a key sequence to a command: plain data.
//
// Keys is one or more strokes separated by spaces (a sequence of any
// length); a stroke is modifiers and a key joined by "-": "cmd-shift-z",
// "alt-left", "f2", "cmd-k cmd-s". Modifiers: cmd (the platform's shortcut
// key), shift, alt, ctrl. Keys: a letter or other character (the logical
// key: what the key types), or left right up down home end pageup pagedown
// backspace delete enter tab escape f1..f12.
//
// When is a condition on the Context (see whenExpr). An empty Command
// unbinds the keys for every lower source.
type Binding struct {
	Keys    string
	Command string
	Args    Args
	When    string
}

// Source is one layer of bindings: the platform base, the product's own, a
// preset, the user's file.
type Source struct {
	Name     string
	Bindings []Binding
}

// stroke is the part of a Stroke bindings match on.
type stroke struct {
	key  port.Key
	r    rune
	mods port.Mods
}

func strokeOf(s Stroke) stroke {
	if s.Key == port.KeyRune {
		s = port.BaseKey(s) // a shifted symbol is its key with Shift: the one form
	}
	st := stroke{key: s.Key, mods: s.Mods}
	if s.Key == port.KeyRune {
		st.r = unicode.ToUpper(s.Rune)
	}
	return st
}

var keyNames = map[string]port.Key{
	"left": port.KeyLeft, "right": port.KeyRight, "up": port.KeyUp, "down": port.KeyDown,
	"home": port.KeyHome, "end": port.KeyEnd, "pageup": port.KeyPageUp, "pagedown": port.KeyPageDown,
	"backspace": port.KeyBackspace, "delete": port.KeyDelete, "enter": port.KeyEnter, "tab": port.KeyTab,
	"escape": port.KeyEscape, "f1": port.KeyF1, "f2": port.KeyF2, "f3": port.KeyF3, "f4": port.KeyF4,
	"f5": port.KeyF5, "f6": port.KeyF6, "f7": port.KeyF7, "f8": port.KeyF8, "f9": port.KeyF9,
	"f10": port.KeyF10, "f11": port.KeyF11, "f12": port.KeyF12,
}

var modNames = map[string]port.Mods{"cmd": port.ModCmd, "shift": port.ModShift, "alt": port.ModAlt, "ctrl": port.ModCtrl}

func parseStroke(s string) (stroke, error) {
	parts := strings.Split(strings.ToLower(s), "-")
	if s == "-" || strings.HasSuffix(s, "--") { // the minus key itself
		parts = append(parts[:len(parts)-2], "-")
	}
	var st stroke
	for _, m := range parts[:len(parts)-1] {
		v, ok := modNames[m]
		if !ok {
			return st, fmt.Errorf("unknown modifier %q in %q", m, s)
		}
		st.mods |= v
	}
	k := parts[len(parts)-1]
	if v, ok := keyNames[k]; ok {
		st.key = v
		return st, nil
	}
	if r, n := utf8.DecodeRuneInString(k); n == len(k) && n > 0 {
		b := port.BaseKey(port.Stroke{Key: port.KeyRune, Rune: r, Mods: st.mods})
		st.key, st.r, st.mods = port.KeyRune, b.Rune, b.Mods
		return st, nil
	}
	return st, fmt.Errorf("unknown key %q in %q", k, s)
}

func (s stroke) String() string {
	var sb strings.Builder
	for _, m := range []struct {
		m port.Mods
		n string
	}{{port.ModCtrl, "ctrl-"}, {port.ModAlt, "alt-"}, {port.ModShift, "shift-"}, {port.ModCmd, "cmd-"}} {
		if s.mods&m.m != 0 {
			sb.WriteString(m.n)
		}
	}
	if s.key == port.KeyRune {
		sb.WriteRune(s.r)
		return sb.String()
	}
	for n, k := range keyNames {
		if k == s.key {
			sb.WriteString(n)
		}
	}
	return sb.String()
}

func seqString(seq []stroke) string {
	parts := make([]string, len(seq))
	for i, s := range seq {
		parts[i] = s.String()
	}
	return strings.Join(parts, " ")
}

func hasPrefix(seq, pre []stroke) bool {
	if len(pre) > len(seq) {
		return false
	}
	for i := range pre {
		if seq[i] != pre[i] {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------- the input layer interface

// Claim is a layer's answer to "is this stroke yours?".
type Claim uint8

const (
	ClaimNo     Claim = iota // not bound: the stroke goes on to the text system
	ClaimYes                 // bound here
	ClaimPrefix              // the start of a sequence: hold it
)

// PendingInfo describes a key sequence in progress.
type PendingInfo struct {
	Keys string         // the strokes so far, "" when nothing is pending
	Next []Continuation // what could follow
}

// Continuation is one way a pending sequence can go on.
type Continuation struct{ Keys, Command string }

// InputLayer turns input into commands. The editor has no opinion of its
// own about keys: it asks the layer about every stroke and every piece of
// plainly typed text. KeymapLayer is the default; a modal layer (operators,
// counts, repeat) is another implementation, built from the same commands
// and Motions, with its state its own.
type InputLayer interface {
	// Claims reports whether the layer wants the stroke, without acting on
	// it. It is the question a backend asks before the input method sees a
	// key. (Gio cannot ask it there yet: the view asks it itself, after the
	// fact, for the keys Gio does deliver.)
	Claims(s Stroke, cx Context) Claim
	// Key acts on a stroke Claims said Yes or Prefix to.
	Key(s Stroke, h LayerHost)
	// Text acts on plain typing, outside a composition.
	Text(text string, h LayerHost)
	// Pending describes a key sequence in progress.
	Pending() PendingInfo
	// Context adds the layer's own keys (its mode, a pending operator) to
	// the context bindings are conditioned on.
	Context(set func(key, value string))
	// Reset drops pending state: focus loss, a pointer press.
	Reset()
}

// TextView is the text and selections a layer may read.
type TextView struct {
	Rev        buffer.Rev
	Text       rope.Rope
	Selections selection.Set
}

// EditSession makes every human edit until End one undo group.
type EditSession interface{ End() }

// LayerHost is what a layer may do. It never reaches the buffer: every
// change goes through Exec, so read-only checks, conflict rules and (later)
// a recorder apply to every layer alike.
type LayerHost interface {
	Exec(name string, a Args) Result
	Context() Context
	Snapshot() TextView
	SetSelections(sel selection.Set)
	Motion(name string) (Motion, bool)
	MotionCtx(count int) *MotionCtx
	BeginEdit(label string) EditSession
	Message(text string)
}

type layerHost struct {
	e *Editor
	h port.Host
}

func (l layerHost) Exec(name string, a Args) Result {
	res, err := l.e.Exec(l.h, name, a)
	if err != nil {
		l.e.msg = err.Error()
	}
	return res
}

func (l layerHost) Context() Context { l.e.sync(); return l.e.context() }

func (l layerHost) Snapshot() TextView {
	l.e.sync()
	return TextView{Rev: l.e.rev, Text: l.e.text, Selections: l.e.sel}
}

// SetSelections installs sel, clipped to the text and to caret stops.
func (l layerHost) SetSelections(sel selection.Set) {
	l.e.sync()
	l.e.sel = sel
	l.e.setUp()
	l.e.snapSelection(false)
	l.e.goalsOK = false
	l.e.touched(l.h, l.e.keyMargin())
}

func (l layerHost) Motion(name string) (Motion, bool) { m, ok := Motions[name]; return m, ok }

func (l layerHost) MotionCtx(count int) *MotionCtx { l.e.sync(); return l.e.motionCtx(count) }

func (l layerHost) Message(text string) { l.e.msg = text }

func (l layerHost) BeginEdit(string) EditSession {
	l.e.session++
	if l.e.session == 1 {
		l.e.sessionEdits = 0
	}
	return &editSession{e: l.e}
}

type editSession struct {
	e    *Editor
	done bool
}

func (s *editSession) End() {
	if !s.done {
		s.done = true
		s.e.session--
	}
}

// ---------------------------------------------------------------- the keymap layer

// ProblemKind classifies what the loader found wrong with a set of sources.
type ProblemKind uint8

const (
	// Ambiguous: two bindings of one source have the same keys and
	// conditions that can hold together.
	Ambiguous ProblemKind = iota
	// PrefixConflict: one binding's keys start another's, and both can be
	// reachable at once, so the short one could never wait for the long.
	PrefixConflict
	// Shadowed: a binding can never fire, because a higher source covers
	// every context its condition allows.
	Shadowed
)

// Problem is one finding, naming the binding by source and index.
type Problem struct {
	Kind   ProblemKind
	Source string
	Index  int
	Keys   string
	Detail string
}

func (p Problem) Error() string {
	kind := [...]string{"ambiguous", "prefix conflict", "shadowed"}[p.Kind]
	return fmt.Sprintf("keymap %s[%d] %q: %s: %s", p.Source, p.Index, p.Keys, kind, p.Detail)
}

type compiled struct {
	seq    []stroke
	when   *whenExpr
	inv    Invocation
	source int
	index  int
}

// KeymapLayer is the default input layer: it resolves key sequences of any
// length against layered sources of bindings, and typed text is inserted.
type KeymapLayer struct {
	binds    []compiled // by priority: source order, then position
	pending  []stroke
	shadowed []Problem
}

// NewKeymapLayer compiles sources, highest priority first. Across sources
// the higher one wins, and a binding with an empty command unbinds its keys
// below it. Within one source nothing is decided by order: two bindings
// that could both fire are an error (Ambiguous), as is a binding whose keys
// begin another reachable binding's (PrefixConflict). The error joins every
// such Problem and every binding that does not parse, names an unknown
// command or condition key, or passes an argument its command does not
// declare. Bindings that can never fire are not errors; Shadowed lists
// them.
func NewKeymapLayer(sources ...Source) (*KeymapLayer, error) {
	l := &KeymapLayer{}
	var errs []error
	for si, src := range sources {
		for bi, b := range src.Bindings {
			bad := func(err error) {
				errs = append(errs, fmt.Errorf("keymap %s[%d] %q: %w", src.Name, bi, b.Keys, err))
			}
			c := compiled{inv: Invocation{b.Command, b.Args}, source: si, index: bi}
			if b.Command != "" {
				cmd, ok := commandTable[b.Command]
				if !ok {
					bad(fmt.Errorf("unknown command %q", b.Command))
					continue
				}
				if err := cmd.checkArgs(b.Args); err != nil {
					bad(err)
					continue
				}
			}
			var err error
			for _, ks := range strings.Fields(b.Keys) {
				var st stroke
				if st, err = parseStroke(ks); err != nil {
					break
				}
				c.seq = append(c.seq, st)
			}
			if err == nil && len(c.seq) == 0 {
				err = errors.New("no keys")
			}
			if err == nil {
				c.when, err = parseWhen(b.When)
			}
			if err != nil {
				bad(err)
				continue
			}
			l.binds = append(l.binds, c)
		}
	}
	name := func(c *compiled) string { return fmt.Sprintf("%s[%d]", sources[c.source].Name, c.index) }
	for i := range l.binds {
		a := &l.binds[i]
		for j := i + 1; j < len(l.binds); j++ {
			b := &l.binds[j] // lower priority than a, or later in the same source
			same := len(a.seq) == len(b.seq) && hasPrefix(a.seq, b.seq)
			switch {
			case same && a.source == b.source && overlaps(a.when, b.when):
				errs = append(errs, Problem{Ambiguous, sources[a.source].Name, a.index, seqString(a.seq), "also bound by " + name(b)})
			case same && a.source != b.source && b.inv.Command != "" && covers(a.when, b.when):
				l.shadowed = append(l.shadowed, Problem{Shadowed, sources[b.source].Name, b.index, seqString(b.seq), "always overridden by " + name(a)})
			case !same && a.inv.Command != "" && b.inv.Command != "" && (hasPrefix(a.seq, b.seq) || hasPrefix(b.seq, a.seq)) &&
				overlaps(a.when, b.when) && !l.unbound(a, b):
				errs = append(errs, Problem{PrefixConflict, sources[a.source].Name, a.index, seqString(a.seq), "one starts the other: " + name(b) + " " + seqString(b.seq)})
			}
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return l, nil
}

// unbound reports whether the lower of a and b is unbound, or overridden,
// by a higher source wherever the two could meet.
func (l *KeymapLayer) unbound(a, b *compiled) bool {
	low := b
	if a.source > b.source {
		low = a
	}
	for i := range l.binds {
		c := &l.binds[i]
		if c.source < low.source && len(c.seq) == len(low.seq) && hasPrefix(c.seq, low.seq) && covers(c.when, low.when) {
			return true
		}
	}
	return false
}

// Shadowed lists the bindings that can never fire.
func (l *KeymapLayer) Shadowed() []Problem { return l.shadowed }

// resolve finds what seq means in cx: the bindings it completes, in
// priority order down to the first unbinding, and whether it begins a
// longer one.
func (l *KeymapLayer) resolve(seq []stroke, cx Context) (full []*compiled, prefix bool) {
	stopped := false
	var gone map[string]bool // longer sequences unbound by a higher source
	for i := range l.binds {
		b := &l.binds[i]
		if !hasPrefix(b.seq, seq) || !b.when.eval(cx) {
			continue
		}
		switch {
		case len(b.seq) > len(seq):
			key := seqString(b.seq)
			if b.inv.Command == "" {
				if gone == nil {
					gone = map[string]bool{}
				}
				gone[key] = true
			} else if !gone[key] {
				prefix = true
			}
		case stopped:
		case b.inv.Command == "":
			stopped = true
		default:
			full = append(full, b)
		}
	}
	return full, prefix
}

func (l *KeymapLayer) Claims(s Stroke, cx Context) Claim {
	seq := append(l.pending[:len(l.pending):len(l.pending)], strokeOf(s))
	full, prefix := l.resolve(seq, cx)
	switch {
	case len(full) > 0:
		return ClaimYes
	case prefix:
		return ClaimPrefix
	case len(l.pending) > 0: // a sequence broken by this key swallows it
		return ClaimYes
	}
	return ClaimNo
}

func (l *KeymapLayer) Key(s Stroke, h LayerHost) {
	seq := append(l.pending[:len(l.pending):len(l.pending)], strokeOf(s))
	full, prefix := l.resolve(seq, h.Context())
	if len(full) == 0 && prefix {
		l.pending = seq
		return
	}
	broken := len(l.pending) > 0 && len(full) == 0
	l.pending = nil
	if broken {
		h.Message(seqString(seq) + " is not bound")
		return
	}
	for _, b := range full { // a command with nothing to act on lets the next binding try
		if h.Exec(b.inv.Command, b.inv.Args) != NotApplicable {
			return
		}
	}
}

func (l *KeymapLayer) Text(text string, h LayerHost) {
	if len(l.pending) > 0 { // typed text is a wrong continuation like any other key: swallowed, with a message
		h.Message(seqString(l.pending) + " " + text + " is not bound")
		l.pending = nil
		return
	}
	h.Exec("edit.insert", Args{Text: text})
}

func (l *KeymapLayer) Pending() PendingInfo {
	if len(l.pending) == 0 {
		return PendingInfo{}
	}
	p := PendingInfo{Keys: seqString(l.pending)}
	gone := map[string]bool{}
	for i := range l.binds {
		b := &l.binds[i]
		if len(b.seq) <= len(l.pending) || !hasPrefix(b.seq, l.pending) {
			continue
		}
		key := seqString(b.seq)
		if b.inv.Command == "" {
			gone[key] = true
		} else if !gone[key] {
			p.Next = append(p.Next, Continuation{seqString(b.seq[len(l.pending):]), b.inv.Command})
		}
	}
	return p
}

func (l *KeymapLayer) Context(func(key, value string)) {}

func (l *KeymapLayer) Reset() { l.pending = nil }

// MacKeymap is the platform base: macOS conventions. The stand-in agent's
// keys are a source of their own (DemoKeymap), as the product's bindings
// will be.
var MacKeymap = Source{Name: "mac", Bindings: []Binding{
	{Keys: "left", Command: "cursor.charLeft"},
	{Keys: "right", Command: "cursor.charRight"},
	{Keys: "up", Command: "cursor.lineUp"},
	{Keys: "down", Command: "cursor.lineDown"},
	{Keys: "shift-left", Command: "select.charLeft"},
	{Keys: "shift-right", Command: "select.charRight"},
	{Keys: "shift-up", Command: "select.lineUp"},
	{Keys: "shift-down", Command: "select.lineDown"},
	{Keys: "alt-left", Command: "cursor.wordLeft"},
	{Keys: "alt-right", Command: "cursor.wordRight"},
	{Keys: "alt-shift-left", Command: "select.wordLeft"},
	{Keys: "alt-shift-right", Command: "select.wordRight"},
	{Keys: "cmd-left", Command: "cursor.lineStart"},
	{Keys: "cmd-right", Command: "cursor.lineEnd"},
	{Keys: "cmd-shift-left", Command: "select.lineStart"},
	{Keys: "cmd-shift-right", Command: "select.lineEnd"},
	{Keys: "home", Command: "cursor.lineStart"},
	{Keys: "end", Command: "cursor.lineEnd"},
	{Keys: "shift-home", Command: "select.lineStart"},
	{Keys: "shift-end", Command: "select.lineEnd"},
	{Keys: "cmd-up", Command: "cursor.docStart"},
	{Keys: "cmd-down", Command: "cursor.docEnd"},
	{Keys: "cmd-shift-up", Command: "select.docStart"},
	{Keys: "cmd-shift-down", Command: "select.docEnd"},
	{Keys: "cmd-home", Command: "cursor.docStart"},
	{Keys: "cmd-end", Command: "cursor.docEnd"},
	{Keys: "cmd-shift-home", Command: "select.docStart"},
	{Keys: "cmd-shift-end", Command: "select.docEnd"},
	{Keys: "pageup", Command: "cursor.pageUp"},
	{Keys: "pagedown", Command: "cursor.pageDown"},
	{Keys: "shift-pageup", Command: "select.pageUp"},
	{Keys: "shift-pagedown", Command: "select.pageDown"},
	{Keys: "cmd-alt-up", Command: "select.addCursorAbove"},
	{Keys: "cmd-alt-down", Command: "select.addCursorBelow"},

	{Keys: "backspace", Command: "delete.charLeft"},
	{Keys: "shift-backspace", Command: "delete.charLeft"},
	{Keys: "delete", Command: "delete.charRight"},
	{Keys: "alt-backspace", Command: "delete.wordLeft"},
	{Keys: "alt-delete", Command: "delete.wordRight"},
	{Keys: "cmd-backspace", Command: "delete.lineStartHard"},
	{Keys: "cmd-delete", Command: "delete.lineEnd"},
	{Keys: "enter", Command: "edit.newline"},
	{Keys: "shift-enter", Command: "edit.newline", Args: Args{Extra: map[string]string{"plain": "true"}}},
	{Keys: "tab", Command: "edit.tab"},
	{Keys: "shift-tab", Command: "edit.outdent"},
	{Keys: "cmd-]", Command: "edit.indent"},
	{Keys: "cmd-[", Command: "edit.outdent"},
	{Keys: "cmd-/", Command: "edit.toggleComment"},
	{Keys: "cmd-z", Command: "edit.undo"},
	{Keys: "cmd-shift-z", Command: "edit.redo"},

	{Keys: "cmd-c", Command: "clipboard.copy"},
	{Keys: "cmd-x", Command: "clipboard.cut", When: "!readOnly"},
	{Keys: "cmd-x", Command: "clipboard.copy", When: "readOnly"},
	{Keys: "cmd-v", Command: "clipboard.paste"},
	{Keys: "cmd-a", Command: "select.all"},
	{Keys: "cmd-d", Command: "select.addNextOccurrence"},
	{Keys: "cmd-shift-l", Command: "select.allOccurrences"},
	{Keys: "ctrl-cmd-shift-right", Command: "select.expand"},
	{Keys: "ctrl-cmd-shift-left", Command: "select.shrink"},
	{Keys: "cmd-shift-\\", Command: "cursor.matchingBracket"},
	{Keys: "escape", Command: "select.collapse", When: "multiCursor || hasSelection"},

	{Keys: "cmd-s", Command: "file.save"},
	{Keys: "cmd-shift-s", Command: "file.saveOverwrite"},
	{Keys: "cmd-k cmd-s", Command: "file.saveOverwrite"},
	{Keys: "cmd-alt-r", Command: "file.reload"},
	{Keys: "cmd-alt-s", Command: "file.overwriteInPlace"},
}}

// DemoKeymap binds the stand-in agent and the anchoring toggle.
var DemoKeymap = Source{Name: "demo", Bindings: []Binding{
	{Keys: "f2", Command: "agent.simulateEdit"},
	{Keys: "f3", Command: "view.toggleScrollAnchoring"},
	{Keys: "f4", Command: "agent.undoTurn"},
	{Keys: "cmd-alt-z", Command: "view.toggleWrap"},
}}

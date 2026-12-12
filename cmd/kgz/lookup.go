package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// dt search|refs|def: the lookup ops (note 17 §11), for agents. Text output
// is a header per group with its count, `path:line:col: text` lines, the
// notes, then one line saying which layer
// answered; --json prints the answer as the editor sent it. Every string
// in it came from the editor and is escaped before it reaches the
// terminal.

// lookupFlags is a lookup command's arguments.
type lookupFlags struct {
	arg                   string
	regexp, icase, asJSON bool
	show                  bool // R65: also open the hits as a multibuffer
	limit, budgetMS       int
}

// parseLookup reads args of cmd: one positional argument and the flags the
// command takes, in any order; "--" ends the flags.
func parseLookup(cmd string, args []string) (lookupFlags, error) {
	var f lookupFlags
	fs := flag.NewFlagSet("kgz "+cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.IntVar(&f.limit, "limit", 0, "")
	fs.BoolVar(&f.asJSON, "json", false, "")
	fs.BoolVar(&f.show, "show", false, "")
	if cmd == "search" {
		fs.BoolVar(&f.regexp, "e", false, "")
		fs.BoolVar(&f.icase, "i", false, "")
	} else {
		fs.IntVar(&f.budgetMS, "budget-ms", 0, "")
	}
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return f, err
		}
		rest := fs.Args()
		if n := len(args) - len(rest); n > 0 && args[n-1] == "--" {
			pos = append(pos, rest...)
			break
		}
		if len(rest) > 0 {
			pos = append(pos, rest[0])
			rest = rest[1:]
		}
		args = rest
	}
	switch {
	case f.limit < 0 || f.budgetMS < 0:
		return f, fmt.Errorf("--limit and --budget-ms take a number of 0 or more")
	case len(pos) == 1 && pos[0] != "":
		f.arg = pos[0]
		return f, nil
	case cmd == "search":
		return f, fmt.Errorf("expects one PATTERN")
	}
	return f, fmt.Errorf("expects one NAME")
}

// waitSaid is how long dt refs|def wait before saying on stderr that they
// wait for gopls.
var waitSaid = time.Second

// errPosition is the one-line answer to a position argument (R68): dt
// looks up by name; positions are looked up in the editor (cmd-click),
// at the buffer's text.
type errPosition string

func (e errPosition) Error() string {
	return fmt.Sprintf("kgz %s takes a name (kgz %s Foo or pkg.Foo); positions are looked up in the editor with cmd-click", string(e), string(e))
}

// lookupCall builds a lookup command's call and how long dt waits for it.
func lookupCall(cmd string, args []string, env clientEnv) (func(context.Context, *wire.Client) error, time.Duration, error) {
	f, err := parseLookup(cmd, args)
	if err != nil {
		return nil, 0, err
	}
	var ask func(context.Context, *wire.Client) (wire.LookupResult, error)
	wait := 30 * time.Second
	if cmd == "search" {
		r := wire.SearchRequest{Pattern: f.arg, Regexp: f.regexp, IgnoreCase: f.icase, Limit: f.limit}
		ask = func(ctx context.Context, c *wire.Client) (wire.LookupResult, error) { return c.Search(ctx, r) }
	} else {
		if strings.Contains(f.arg, ":") { // FILE:LINE:COL; a Go name has no colon
			return nil, 0, errPosition(cmd)
		}
		r := wire.SymbolRequest{Name: f.arg, Limit: f.limit, BudgetMS: f.budgetMS}
		budget := wire.DefaultBudget // the longest gopls is waited for: then "not ready"
		if f.budgetMS > 0 {
			budget = time.Duration(f.budgetMS) * time.Millisecond
		}
		wait = budget + 20*time.Second
		ask = func(ctx context.Context, c *wire.Client) (wire.LookupResult, error) {
			said := make(chan struct{})
			t := time.AfterFunc(waitSaid, func() { fmt.Fprintln(env.stderr, "waiting for gopls…"); close(said) })
			defer func() {
				if !t.Stop() {
					<-said // its line is written before the answer's
				}
			}()
			if cmd == "refs" {
				return c.Refs(ctx, r)
			}
			return c.Def(ctx, r)
		}
	}
	return func(ctx context.Context, c *wire.Client) error {
		v, err := ask(ctx, c)
		if err != nil {
			return err
		}
		if v.TimedOut { // never an answer in gopls's place: a failure, in one line
			return errors.New(display.SafeLine(v.Fallback))
		}
		w := env.stdout
		if f.asJSON {
			if err := printJSON(w, v); err != nil || !f.show {
				return err
			}
			w = env.stderr // stdout stays one JSON value
		} else {
			printLookup(w, v)
		}
		if !f.show {
			return nil
		}
		refs, said := wire.HitRefs(v)
		for _, s := range said {
			fmt.Fprintln(w, s)
		}
		if len(refs) == 0 {
			fmt.Fprintln(w, "no hits to show")
			return nil
		}
		from := wire.Origin{Session: env.getenv(sock.EnvSession), Program: "kgz " + cmd}
		width := 0 // refs, def, a regexp: the name at each hit's column
		if cmd == "search" && !f.regexp {
			width = len(f.arg)
		}
		return showRefs(ctx, c, w, env.cwd, wire.ShowRequest{Kind: wire.ShowRefs, Refs: refs, Hits: true, Cols: wire.HitCols(v, refs), Width: width, From: from})
	}, wait, nil
}

// printLookup writes the text form of an answer.
func printLookup(w io.Writer, v wire.LookupResult) {
	if v.Layer == "" { // no layer answered: why, in one line
		fmt.Fprintln(w, display.SafeLine(v.Fallback))
		return
	}
	some := false
	for _, g := range v.Groups {
		if g.Count == 0 && len(g.Hits) == 0 {
			continue
		}
		some = true
		fmt.Fprintln(w, groupHeader(g.Group, g.Count, len(g.Hits)))
		printHits(w, g.Hits)
	}
	if !some {
		fmt.Fprintln(w, "no hits")
	}
	for _, n := range v.Notes {
		if n != v.Fallback {
			fmt.Fprintln(w, "note: "+display.SafeLine(n))
		}
	}
	fmt.Fprintln(w, footer(v))
}

func groupHeader(name string, count, shown int) string {
	s := fmt.Sprintf("%s (%d", display.SafeLine(name), count)
	if shown < count {
		s += fmt.Sprintf(", first %d shown", shown)
	}
	return s + ")"
}

func printHits(w io.Writer, hits []wire.LookupHit) {
	for _, h := range hits {
		line := fmt.Sprintf("%s:%d:%d: %s", display.SafeLine(h.Path), h.Line, h.Col, display.SafeLine(h.Text))
		if h.Stale {
			line += "  [stale]"
		}
		if h.ColsUnconverted {
			line += "  [col in UTF-16, unchecked]"
		}
		if h.External {
			line += "  [external, read-only]"
		}
		fmt.Fprintln(w, line)
	}
}

// footer is the one line saying which layer answered and what the answer
// covers.
func footer(v wire.LookupResult) string {
	s := "answered by " + display.SafeLine(v.Layer)
	if v.Fallback != "" {
		s += ": " + display.SafeLine(v.Fallback)
	}
	parts := wire.Coverage(v)
	if len(parts) > 0 {
		s += " (" + strings.Join(parts, "; ") + ")"
	}
	return s
}

// printJSON writes v as indented JSON with every rune display.Unsafe would
// escape written as a \u escape: the same JSON value, nothing that moves
// or hides text on a terminal.
func printJSON(w io.Writer, v any) error {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // a script reads "&", not "\u0026"
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := io.WriteString(w, jsonSafe(b.String()))
	return err
}

func jsonSafe(s string) string {
	var b strings.Builder
	prev := rune(0)
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteRune(r) // the encoder's own; inside strings it is \n
		case r == utf8.RuneError || display.Unsafe(r) || display.UnsafeAfter(prev, r):
			if r1, r2 := utf16.EncodeRune(r); r1 != utf8.RuneError {
				fmt.Fprintf(&b, `\u%04x\u%04x`, r1, r2)
			} else {
				fmt.Fprintf(&b, `\u%04x`, r)
			}
		default:
			b.WriteRune(r)
		}
		prev = r
	}
	return b.String()
}

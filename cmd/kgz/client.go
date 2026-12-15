package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/tourcheck"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// The client commands: kgz as a program in a terminal that asks the running
// editor to show something. They find the editor from KGZ_SOCKET (or the one
// running editor of this user) and say which terminal asked from
// KGZ_SESSION. Nothing here needs a window, so these build everywhere.

const clientUsage = `usage:
  kgz open PATH[:LINE[-LINE]]          show the file at the lines in the running editor
  kgz show --refs REF REF...           show several PATH:LINE[-LINE] references in one
                                       multibuffer, in the order given (PATH alone: the
                                       whole file); a reference that is missing, outside
                                       the workspace, out of range, or that repeats or
                                       overlaps lines of another fails the whole request
  kgz show --refs FILE                 the same over the PATH:LINE references found in
                                       FILE (- = stdin; more than 500 is refused); one
                                       reference (typed with its lines, or found) opens
                                       its file
  kgz tour FILE                        show the tour in FILE (- = stdin) as one tab: the
                                       title ("# TITLE", the first line), its paragraphs,
                                       and each stop, a line that is only
                                       PATH:FIRST-LAST (relative to the worktree root,
                                       whatever directory kgz is run from) under
                                       the sentence that says what that code does and
                                       why, naming its functions and values, as a
                                       live excerpt; a tour with a bad stop or over a
                                       limit (12 stops, 24 paragraphs of 60 words, 80
                                       words a sentence, 60 lines a stop, 200 rows)
                                       shows nothing and every reason is printed;
                                       a tour is plain text, not Markdown: no fences,
                                       no mermaid; show structure with a stop at the
                                       code, or one short line like A -> B -> C
  kgz review                           show the review of the change
  kgz review text [--page N [--version V]] [--all]
                                       print the review of the change as text, a page
                                       at a time (each page is what fits one answer of
                                       the socket, about 1 MiB); a text of more than one
                                       page ends with a line on stderr naming the next
                                       page and the version; --version refuses a text
                                       that changed since; --all prints every page of
                                       one version as each comes, the whole text (a text
                                       of more than 64 pages is refused at once with its
                                       page count; it stops if the review changes
                                       between pages); a binary file is one line with
                                       its size
  kgz review places                    print the review's changes as places to cite in an
                                       order, one per line, in the built-in call order:
                                       PLACE<tab>DECLARATIONS<tab>+ADDED -REMOVED (and the
                                       section when not code). A hunk's removed lines are
                                       base:PATH:FIRST-LAST (lines of the base file), its
                                       new lines PATH:FIRST-LAST (the file as it is now);
                                       a replacement is both, removed first (a stop on its
                                       new lines that holds the first also shows, and
                                       covers, its removed lines). An item with no lines
                                       to cite (binary, a deleted file's mode) says "not a
                                       stop"
  kgz review order FILE [--all]        set the order the review's call-order walk
                                       (alt-F6, alt-shift-F6) follows: the stops in FILE
                                       (- = stdin), in the order written, then every
                                       changed line no stop covers, in the call order
                                       ("not ordered"). A stop is a line that is only
                                       PATH:FIRST-LAST or base:PATH:FIRST-LAST (paths
                                       relative to the worktree root, whatever directory
                                       kgz is run from); any range of changed
                                       lines: a whole hunk, part of one, or several; stops
                                       may overlap or repeat. A stop on no changed line
                                       is a context stop: unchanged code worth seeing on
                                       the way, opened in its file in its place. Every
                                       stop's file and lines must exist (none past the
                                       end); base: stops must name removed lines. The lines just above a stop, up to
                                       a blank line, are its note (optional, 40 words),
                                       shown with it; a first line "# TITLE" is optional;
                                       at most 500 stops. Setting again replaces the
                                       order; an empty FILE clears it (a title alone is
                                       refused). A bad stop refuses
                                       the whole order, every reason printed; otherwise
                                       it prints "order set: N stops, M context" (check M:
                                       a mistyped range of a change is a context stop) and
                                       how many places no stop covers, the first 20 of
                                       them (--all: every one; with an empty FILE, every
                                       place). The whole answer pastes back into FILE as
                                       it is: its places are stops, its other lines
                                       (counts, "PATH (rename)" and other changes with
                                       no lines) are read as nothing. Lives with the
                                       open review, never saved. Example:
                                         # Request path, parse to reply
                                         The handler reads the request first.
                                         srv/handler.go:12-30

                                         Context: the config it reads, unchanged.
                                         srv/config.go:5-20

                                         Parsing; the old fallback is removed.
                                         srv/parse.go:40-52
                                         base:srv/parse.go:60-71

                                         Both hunks of Validate, one stop: its range
                                         holds the unchanged lines between them.
                                         srv/parse.go:80-120

                                         srv/reply.go:8-15
  kgz comment PATH:LINE[-LINE] TEXT... add a draft comment (the editor sends drafts)
  kgz save-all                         save every file not on disk; one result per file (the editor stays open)
  kgz discard-all                      drop the unsaved text of every file; one result per file (the editor stays open)
  kgz resolve REF...                   say what each PATH[:LINE[-LINE]] points at, show nothing
  kgz search PATTERN [-e] [-i] [--limit N] [--json] [--show]
                                       search the worktree's text (-e: PATTERN is a Go
                                       regular expression; -i: ignore case); hits grouped
                                       (code, tests, strings and comments), N per group
  kgz refs NAME [--limit N] [--budget-ms N] [--json] [--show]
                                       references of the identifier named NAME ("ItemID",
                                       "view.ItemID", "T.M"; positions: cmd-click in the
                                       editor); gopls answers Go within the budget (default
                                       10000 ms), else the index, and the last line says
                                       which; hits in gitignored files are counted;
                                       gitignored or oversized Go files are not fed to
                                       gopls, and the answer says so when they exist
  kgz def NAME [...]                   its definition; the same flags
  --show (search, refs, def)           also show the hits in the editor, as kgz show --refs
                                       (one per line, the first 500); hits outside the
                                       workspace or stale are left out, and counted
  kgz version                          print which kaagaz build this kgz is, one line:
                                       kgz VERSION[ (DETAIL)] (needs no editor)
The editor is found from $KGZ_SOCKET, else the one running for this user;
with $KGZ_WORKSPACE set, an editor of another workspace is refused.
Standalone window: kgz [flags] [FILE] (existing regular file in cwd, ., .., or
a path containing '/'; to open a new file: kgz ./NEWFILE).
Exit codes: 0 ok, 1 editor error (also another protocol version), 2 usage,
3 no editor, 4 handshake timed out.
`

var clientCmds = map[string]bool{"open": true, "show": true, "tour": true, "review": true, "comment": true, "resolve": true, "save-all": true, "discard-all": true,
	"search": true, "refs": true, "def": true, "version": true}

// handshakeWait bounds dt's wait for the editor's HELLO.
var handshakeWait = 3 * time.Second

// Exit codes of the client commands.
const (
	exitOK         = 0
	exitEditor     = 1 // the editor answered with an error
	exitUsage      = 2
	exitNoInstance = 3 // no editor found or reachable
	exitTimeout    = 4 // editor found, timed out during handshake (not ready or unresponsive)
)

// clientEnv is what a client command reads from its process.
type clientEnv struct {
	getenv func(string) string
	cwd    string
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	dir    string // where to look for sockets ("" = sock.Dir())
}

func runClient(args []string, env clientEnv) int {
	cmd, rest := args[0], args[1:]
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(env.stderr, "kgz %s: %s\n", cmd, fmt.Sprintf(format, a...))
		return code
	}
	if len(rest) > 0 && (rest[0] == "-h" || rest[0] == "--help") {
		fmt.Fprint(env.stdout, clientUsage)
		return exitOK
	}
	if cmd == "version" { // local: no socket, no editor
		if len(rest) > 0 {
			return fail(exitUsage, "takes no arguments\n%s", clientUsage)
		}
		fmt.Fprintln(env.stdout, versionLine(debug.ReadBuildInfo()))
		return exitOK
	}
	from := wire.Origin{Session: env.getenv(sock.EnvSession), Program: "kgz " + cmd}
	abs := func(r wire.Ref) wire.Ref {
		if r.Path != "" && !filepath.IsAbs(r.Path) {
			r.Path = filepath.Join(env.cwd, r.Path)
		}
		return r
	}
	parse := func(s string) (wire.Ref, error) {
		r, err := wire.ParseRef(s)
		return abs(r), err
	}

	// Build the request before looking for the editor: a usage error is
	// said as such even when no editor runs.
	var call func(ctx context.Context, c *wire.Client) error
	var tourLocalPs wire.TourProblems
	timeout := 17 * time.Second // 15 s, and the 2 s save-all and discard-all may wait for input under way (ui.InputEnded)
	switch cmd {
	case "search", "refs", "def":
		var err error
		if call, timeout, err = lookupCall(cmd, rest, env); errors.As(err, new(errPosition)) {
			return fail(exitUsage, "%s", err) // one line (R68)
		} else if err != nil {
			return fail(exitUsage, "%s\n%s", display.Safe(err.Error()), clientUsage)
		}
	case "open":
		if len(rest) != 1 {
			return fail(exitUsage, "expects one PATH[:LINE[-LINE]]\n%s", clientUsage)
		}
		r, err := parse(rest[0])
		if err != nil {
			return fail(exitUsage, "%v", err)
		}
		call = func(ctx context.Context, c *wire.Client) error {
			v, err := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: r, From: from})
			if err == nil {
				ref := display.Safe(wire.Ref{Path: v.Path, Lines: v.Lines}.String())
				if v.Background {
					// open in its tab, not shown: the person was using the
					// file shown meanwhile (wire.ViewInfo.Background)
					fmt.Fprintf(env.stdout, "opened in background: %s (ctrl-alt-shift-O shows it)%s\n", ref, note(v.Note))
				} else {
					fmt.Fprintf(env.stdout, "shown: %s%s\n", ref, note(v.Note))
				}
			}
			return err
		}
	case "show":
		if len(rest) < 2 || rest[0] != "--refs" {
			return fail(exitUsage, "expects --refs REF REF... or --refs FILE\n%s", clientUsage)
		}
		var refs []wire.Ref
		// references typed (several, or one with its lines: a script's
		// dt show --refs "$@" works for one as for two), else a file of
		// text to find them in
		typed := len(rest) > 2
		if !typed {
			r, err := wire.ParseRef(rest[1])
			typed = err == nil && r.Lines != nil
		}
		if typed {
			// the references themselves, as dt open reads one
			for _, s := range rest[1:] {
				r, err := parse(s)
				if err != nil {
					return fail(exitUsage, "%s", display.Safe(err.Error()))
				}
				refs = append(refs, r)
			}
			if len(refs) > wire.MaxRefs {
				return fail(exitUsage, "more than %d references", wire.MaxRefs)
			}
		} else if r, err := readRefs(rest[1], env, abs); err != nil {
			return fail(err.code, "%s", err.msg)
		} else if r.more {
			// refused, not cut: a multibuffer with silent holes reads as
			// everything (ui/DECISIONS.md, "dt show --refs")
			return fail(exitUsage, "Too many references in %s (limit %d)", display.Safe(rest[1]), wire.MaxRefs)
		} else {
			refs = r.refs
		}
		call = func(ctx context.Context, c *wire.Client) error {
			return showRefs(ctx, c, env.stdout, env.cwd, wire.ShowRequest{Kind: wire.ShowRefs, Refs: refs, From: from})
		}
	case "tour":
		if len(rest) != 1 {
			return fail(exitUsage, "expects one FILE (- = stdin)\n%s", clientUsage)
		}
		title, parts, ps, err := readTour(rest[0], env)
		if err != nil {
			return fail(err.code, "%s", err.msg)
		}
		if len(ps) == 0 {
			call = func(ctx context.Context, c *wire.Client) error {
				return showRefs(ctx, c, env.stdout, env.cwd, wire.ShowRequest{Kind: wire.ShowTour, Title: title, Tour: parts, From: from})
			}
			break
		}
		stops := wire.TourStops(parts)
		if len(stops) == 0 {
			return fail(exitUsage, "%s", display.Safe(ps.Error()))
		}
		tourLocalPs = ps
		call = func(ctx context.Context, c *wire.Client) error {
			return resolveTourStops(ctx, c, from, tourLocalPs, stops)
		}
	case "review":
		if len(rest) >= 1 && rest[0] == "text" {
			o, err := reviewTextFlags(rest[1:])
			if err != nil {
				return fail(exitUsage, "%s\n%s", err, clientUsage)
			}
			// each page has its own wait (reviewTextPageWait); this bounds the whole
			timeout = time.Duration(wire.MaxAllPages+1) * reviewTextPageWait
			call = func(ctx context.Context, c *wire.Client) error {
				return reviewText(ctx, c, env, from, o)
			}
			break
		}
		if len(rest) >= 1 && rest[0] == "places" {
			if len(rest) != 1 {
				return fail(exitUsage, "review places takes no arguments")
			}
			timeout = time.Duration(wire.MaxAllPages+1) * reviewPlacesPageWait
			call = func(ctx context.Context, c *wire.Client) error {
				return reviewPlaces(ctx, c, env, from)
			}
			break
		}
		if len(rest) >= 1 && rest[0] == "order" {
			args := slices.DeleteFunc(slices.Clone(rest[1:]), func(a string) bool { return a == "--all" })
			all := len(args) < len(rest)-1 // given once or more, as review text takes it
			if len(args) != 1 {
				return fail(exitUsage, "review order expects one FILE (- = stdin), and --all if wanted\n%s", clientUsage)
			}
			title, parts, err := readOrder(args[0], env)
			if err != nil {
				return fail(err.code, "%s", err.msg)
			}
			call = func(ctx context.Context, c *wire.Client) error {
				v, err := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReviewOrder, Title: title, Tour: parts, All: all, From: from})
				if err == nil {
					fmt.Fprint(env.stdout, display.Safe(v.Text))
				}
				return err
			}
			break
		}
		if len(rest) != 0 {
			return fail(exitUsage, "takes no arguments, or text, places or order")
		}
		call = func(ctx context.Context, c *wire.Client) error {
			_, err := c.Show(ctx, wire.ShowRequest{ID: "review", Kind: wire.ShowReview, From: from})
			if err == nil {
				fmt.Fprintln(env.stdout, "review shown")
			}
			return err
		}
	case "save-all", "discard-all":
		// R95: saves (or drops) every file not on disk; the editor stays
		// open: whether it closes is the host's call.
		do := cmd
		call = func(ctx context.Context, c *wire.Client) error {
			res, err := c.Files(ctx, wire.FilesRequest{Do: do, From: from})
			for _, r := range res {
				if r.Why != "" {
					fmt.Fprintf(env.stdout, "%s: %s (%s)\n", display.SafeLine(r.Path), display.SafeLine(r.Outcome), display.SafeLine(r.Why))
				} else {
					fmt.Fprintf(env.stdout, "%s: %s\n", display.SafeLine(r.Path), display.SafeLine(r.Outcome))
				}
			}
			if err == nil && len(res) == 0 {
				fmt.Fprintln(env.stdout, "All files are already saved")
			}
			return err
		}
	case "comment":
		if len(rest) < 2 {
			return fail(exitUsage, "expects PATH:LINE[-LINE] TEXT...\n%s", clientUsage)
		}
		r, err := parse(rest[0])
		if err != nil {
			return fail(exitUsage, "%v", err)
		}
		if r.Lines == nil {
			return fail(exitUsage, "%s: name the lines (PATH:LINE or PATH:LINE-LINE)", rest[0])
		}
		body := strings.Join(rest[1:], " ")
		// One id per invocation: a retry of this request adds nothing.
		var idb [12]byte
		_, _ = rand.Read(idb[:])
		id := "kgz-" + hex.EncodeToString(idb[:])
		call = func(ctx context.Context, c *wire.Client) error {
			ci, err := c.Comment(ctx, wire.CommentRequest{ID: id, Ref: r, Body: body, From: from})
			if err == nil {
				fmt.Fprintf(env.stdout, "Draft comment added (%d draft(s) ready to send)\n", ci.Drafts)
			}
			return err
		}
	case "resolve":
		if len(rest) == 0 {
			return fail(exitUsage, "expects REF...")
		}
		var refs []wire.Ref
		for _, s := range rest {
			r, err := parse(s)
			if err != nil {
				return fail(exitUsage, "%v", err)
			}
			refs = append(refs, r)
		}
		call = func(ctx context.Context, c *wire.Client) error {
			res, err := c.Resolve(ctx, wire.ResolveRequest{Refs: refs, From: from})
			if err == nil {
				printResolved(env.stdout, env.cwd, res.Items)
			}
			return err
		}
	default:
		return fail(exitUsage, "unknown command\n%s", clientUsage)
	}

	localRefusal := func() int {
		return fail(exitUsage, "%s", display.Safe(tourLocalPs.Error()))
	}
	path, err := sock.Discover(env.getenv, env.dir)
	if err != nil {
		if len(tourLocalPs) > 0 {
			return localRefusal()
		}
		return fail(exitNoInstance, "%s", display.Safe(err.Error()))
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	rw, err := sock.Dial(ctx, path)
	if err != nil {
		if len(tourLocalPs) > 0 {
			return localRefusal()
		}
		return fail(exitNoInstance, "Cannot reach editor at %s: %v", display.Safe(path), err)
	}
	// The terminal's workspace (the host set KGZ_WORKSPACE): an editor of
	// another workspace refuses the connection rather than serve it.
	ws := wire.Workspace{ID: env.getenv(sock.EnvWorkspace)}
	// A live editor answers HELLO at once; one that accepted nothing yet
	// (an embedded editor still loading, or a stuck one) is said in seconds.
	hctx, hcancel := context.WithTimeout(ctx, handshakeWait)
	c, err := wire.NewClient(hctx, rw, wire.Options{Peer: "kgz " + cmd, Workspace: ws})
	hcancel()
	if errors.Is(err, context.DeadlineExceeded) {
		rw.Close()
		if len(tourLocalPs) > 0 {
			return localRefusal()
		}
		return fail(exitTimeout, "Editor at %s timed out after %s (not ready or unresponsive)", display.Safe(path), handshakeWait)
	}
	if errors.Is(err, wire.ErrVersion) { // an editor answered: it speaks another protocol version
		rw.Close()
		return fail(exitEditor, "Could not connect to editor at %s: %s", display.Safe(path), display.Safe(err.Error()))
	}
	if errors.Is(err, wire.ErrWorkspace) { // an editor answered: it belongs to another workspace
		rw.Close()
		return fail(exitNoInstance, "Could not connect to editor at %s: %s", display.Safe(path), display.Safe(err.Error()))
	}
	if err != nil {
		rw.Close()
		if len(tourLocalPs) > 0 {
			return localRefusal()
		}
		return fail(exitNoInstance, "Could not connect to editor at %s: %s", display.Safe(path), display.Safe(err.Error()))
	}
	defer c.Close()
	if err := call(ctx, c); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fail(exitEditor, "Editor timed out after %s", timeout)
		}
		if len(tourLocalPs) > 0 && errors.Is(err, wire.ErrBadRequest) {
			return fail(exitUsage, "%s", display.Safe(err.Error()))
		}
		return fail(exitEditor, "%s", display.Safe(err.Error()))
	}
	return exitOK
}

// versionLine is what kgz version prints: "kgz VERSION[ (DETAIL)]", VERSION that of the
// module holding kgz's main package (the main module in a checkout, a dependency in a host's
// build), DETAIL what makes it less than a release: a replace, or the checkout's revision.
func versionLine(bi *debug.BuildInfo, ok bool) string {
	if !ok {
		return "kgz unknown (no build info)"
	}
	m, best := &bi.Main, -1 // Go's rule: the longest module path that is bi.Path or holds it
	for _, d := range append([]*debug.Module{&bi.Main}, bi.Deps...) {
		if len(d.Path) > best && (bi.Path == d.Path || strings.HasPrefix(bi.Path, d.Path+"/")) {
			m, best = d, len(d.Path)
		}
	}
	v, set := cmp.Or(strings.TrimPrefix(m.Version, "(devel)"), "devel"), map[string]string{}
	for _, s := range bi.Settings {
		set[s.Key] = s.Value
	}
	switch rev := set["vcs.revision"]; {
	case m.Replace != nil:
		return fmt.Sprintf("kgz %s (replaced: %s)", v, strings.TrimSpace(m.Replace.Path+" "+strings.TrimPrefix(m.Replace.Version, "(devel)")))
	case m != &bi.Main || rev == "": // a dependency's version, or a build without vcs stamping
		return "kgz " + v
	case set["vcs.modified"] == "true":
		return fmt.Sprintf("kgz %s (rev %.12s, modified)", v, rev)
	default:
		return fmt.Sprintf("kgz %s (rev %.12s)", v, rev)
	}
}

func note(s string) string {
	if s == "" {
		return ""
	}
	return " (" + display.Safe(s) + ")"
}

// printResolved writes one line per reference: state and what it named.
// showRefs asks for r (a ShowRefs) and prints what was shown: each ref
// as found, then the view (dt show --refs, and the lookups' --show).
func showRefs(ctx context.Context, c *wire.Client, w io.Writer, cwd string, r wire.ShowRequest) error {
	v, err := c.Show(ctx, r)
	if err != nil {
		return err
	}
	printResolved(w, cwd, v.Refs)
	switch {
	case v.Background && v.Kind == wire.ShowTour:
		// made in its tab, not shown: the person was using the screen
		fmt.Fprintf(w, "tour ready in its tab, not shown (the screen was in use)%s\n", note(v.Note))
	case v.Background:
		// open in its tab, not shown: the person was using the
		// file shown meanwhile (wire.ViewInfo.Background)
		fmt.Fprintf(w, "opened in background: %s (ctrl-alt-shift-O shows it)%s\n", display.Safe(wire.Ref{Path: v.Path, Lines: v.Lines}.String()), note(v.Note))
	case v.Path != "":
		fmt.Fprintf(w, "shown: %s%s\n", display.Safe(wire.Ref{Path: v.Path, Lines: v.Lines}.String()), note(v.Note))
	default:
		fmt.Fprintln(w, display.Safe(v.Note))
	}
	return nil
}

func printResolved(w io.Writer, cwd string, items []wire.Resolved) {
	for _, it := range items {
		name := it.Ref.String()
		if filepath.IsAbs(it.Ref.Path) {
			if rel, err := filepath.Rel(cwd, it.Ref.Path); err == nil && !strings.HasPrefix(rel, "..") {
				name = wire.Ref{Path: rel, Lines: it.Ref.Lines}.String()
			}
		}
		line := fmt.Sprintf("%-12s %s", it.State, name)
		if it.Detail != "" {
			line += ": " + it.Detail
		}
		fmt.Fprintln(w, display.Safe(line))
	}
}

// refsRead is the references found in a file of text (or stdin).
type refsRead struct {
	refs []wire.Ref
	more bool // more were found than wire.MaxRefs
}

type usageErr struct {
	code int
	msg  string
}

// readRefs finds the PATH:LINE references in the text of file (- is
// stdin), here where the text is, with their paths made absolute against
// this terminal's directory (abs).
func readRefs(file string, env clientEnv, abs func(wire.Ref) wire.Ref) (refsRead, *usageErr) {
	var data []byte
	var err error
	if file == "-" {
		data, err = io.ReadAll(io.LimitReader(env.stdin, 4<<20))
	} else {
		p := file
		if !filepath.IsAbs(p) {
			p = filepath.Join(env.cwd, p)
		}
		data, err = os.ReadFile(p)
	}
	if err != nil {
		return refsRead{}, &usageErr{exitUsage, display.Safe(err.Error())}
	}
	refs, more := wire.ExtractRefs(string(data))
	for i := range refs {
		refs[i] = abs(refs[i])
	}
	if len(refs) == 0 {
		return refsRead{}, &usageErr{exitEditor, "no PATH:LINE references found in " + display.Safe(file)}
	}
	return refsRead{refs: refs, more: more}, nil
}

// readTour reads the tour in file (- is stdin), here where the text is
// (wire.ParseTour), leaving stop paths relative to the editor's worktree
// root. Parse and limit problems are returned so the caller refuses locally
// without asking the editor to open the tour.
func readTour(file string, env clientEnv) (string, []wire.TourPart, wire.TourProblems, *usageErr) {
	var ps wire.TourProblems
	title, parts, err := readStops(file, env, "the tour was not shown", func(text string) (string, []wire.TourPart, error) {
		var probs wire.TourProblems
		t, p, probs := wire.ParseTour(text)
		ps = probs
		return t, p, nil
	})
	if err != nil {
		return "", nil, nil, err
	}
	return title, parts, ps, nil
}

// resolveTourStops asks the editor to Resolve the well-shaped stops of a
// locally refused tour (off the UI goroutine) and merges any per-stop failures
// (missing, outside, past EOF, overlap) into localPs via tourcheck.CheckStops
// so one answer names every reason. If Resolve fails, localPs alone is returned.
func resolveTourStops(ctx context.Context, c *wire.Client, from wire.Origin, localPs wire.TourProblems, stops []wire.Ref) error {
	checked, cutAt := tourcheck.CutStops(stops)
	res, err := c.Resolve(ctx, wire.ResolveRequest{Refs: checked, From: from})
	if err != nil {
		return wire.Errorf(wire.CodeBadRequest, "%s", localPs.Error())
	}
	_, stopPs, _ := tourcheck.CheckStops(checked, res.Items, nil)
	all := make(wire.TourProblems, 0, len(localPs)+len(stopPs))
	all = append(all, localPs...)
	all = append(all, stopPs...)
	return wire.Errorf(wire.CodeBadRequest, "%s", tourcheck.FormatRefusal(all, cutAt))
}

// readOrder reads the review order in file (- is stdin) as readTour reads
// a tour (wire.ParseOrder), leaving stop paths relative to the editor's
// worktree root. Blank text is the empty order.
func readOrder(file string, env clientEnv) (string, []wire.TourPart, *usageErr) {
	return readStops(file, env, "the order was not set", func(text string) (string, []wire.TourPart, error) {
		title, parts, ps := wire.ParseOrder(text)
		if len(ps) > 0 {
			return "", nil, ps
		}
		return title, parts, nil
	})
}

// readStops reads file (- is stdin; relative file paths follow env.cwd) and
// parses it, keeping stop paths as written (relative to the worktree root);
// none is what the refusal of a file too large says.
func readStops(file string, env clientEnv, none string, parse func(string) (string, []wire.TourPart, error)) (string, []wire.TourPart, *usageErr) {
	var data []byte
	var err error
	if file == "-" {
		data, err = io.ReadAll(io.LimitReader(env.stdin, wire.TourMaxFile+1))
	} else {
		p := file
		if !filepath.IsAbs(p) {
			p = filepath.Join(env.cwd, p)
		}
		var f *os.File
		if f, err = os.Open(p); err == nil {
			data, err = io.ReadAll(io.LimitReader(f, wire.TourMaxFile+1))
			f.Close()
		}
	}
	if err != nil {
		return "", nil, &usageErr{exitUsage, display.Safe(err.Error())}
	}
	if len(data) > wire.TourMaxFile {
		return "", nil, &usageErr{exitUsage, fmt.Sprintf("%s is larger than %d bytes; %s", display.Safe(file), wire.TourMaxFile, none)}
	}
	title, parts, err := parse(string(data))
	if err != nil {
		return "", nil, &usageErr{exitUsage, display.Safe(file) + ": " + display.Safe(err.Error())}
	}
	return title, parts, nil
}

// reviewTextOpts are kgz review text's flags.
type reviewTextOpts struct {
	page    int
	version string
	all     bool
}

func reviewTextFlags(args []string) (reviewTextOpts, error) {
	var o reviewTextOpts
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--all":
			o.all = true
		case "--page", "--version":
			if i+1 >= len(args) {
				return o, fmt.Errorf("%s needs a value", a)
			}
			i++
			if a == "--version" {
				o.version = args[i]
				continue
			}
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 {
				return o, fmt.Errorf("--page %s: a page number from 1", display.SafeLine(args[i]))
			}
			o.page = n
		default:
			return o, fmt.Errorf("review text: unknown argument %s", display.SafeLine(a))
		}
	}
	if o.all && (o.page != 0 || o.version != "") {
		return o, errors.New("--all prints every page: it takes no --page or --version")
	}
	return o, nil
}

// reviewPlaces prints kgz review places: every page of one version, as
// kgz review text --all prints the review.
func reviewPlaces(ctx context.Context, c *wire.Client, env clientEnv, from wire.Origin) error {
	version := ""
	for page := 1; ; page++ {
		pctx, cancel := context.WithTimeout(ctx, reviewPlacesPageWait)
		v, err := c.Show(pctx, wire.ShowRequest{Kind: wire.ShowReviewPlaces, Page: page, Version: version, From: from})
		cancel()
		if err != nil {
			if page > 1 {
				return fmt.Errorf("the review changed after page %d was printed: ask again (%w)", page-1, err)
			}
			return err
		}
		if page == 1 && v.Pages > wire.MaxAllPages {
			return fmt.Errorf("the review's places are %d pages, more than are printed (%d)", v.Pages, wire.MaxAllPages)
		}
		version = v.Version
		fmt.Fprint(env.stdout, display.Safe(v.Text))
		if v.Page >= v.Pages {
			return nil
		}
	}
}

// reviewTextPageWait is how long kgz review text waits for one page: the
// first is the longest (the editor cuts the whole text into pages before it
// answers it); --all waits this long for each page, not for the whole text.
var reviewTextPageWait = 75 * time.Second // longer than ui's reviewTextOnceLimit (TestKgzPageWaitOutlivesOneshotLimit)

const reviewPlacesPageWait = 60 * time.Second // kgz review places' own wait: it has no one-shot behind it

// reviewText prints the review as text: one page, or with --all every page
// of one version as each comes (the text whole, byte for byte). --all
// refuses a text of more than wire.MaxAllPages pages at once, printing
// nothing, and stops when the review changes between two pages, never
// printing pages of two versions.
func reviewText(ctx context.Context, c *wire.Client, env clientEnv, from wire.Origin, o reviewTextOpts) error {
	ask := func(page int, version string) (wire.ViewInfo, error) {
		pctx, cancel := context.WithTimeout(ctx, reviewTextPageWait)
		defer cancel()
		v, err := c.Show(pctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true, Page: page, Version: version, From: from})
		if err != nil && pctx.Err() != nil && ctx.Err() == nil {
			return v, fmt.Errorf("page %d of the review text was not answered in %s", max(page, 1), reviewTextPageWait)
		}
		return v, err
	}
	if !o.all {
		v, err := ask(o.page, o.version)
		if err != nil {
			return err
		}
		fmt.Fprint(env.stdout, display.Safe(v.Text))
		if v.Page < v.Pages {
			fmt.Fprintln(env.stderr, wire.PageFooter(v))
		}
		return nil
	}
	version := ""
	for page := 1; ; page++ {
		v, err := ask(page, version)
		if err != nil {
			var we *wire.Error
			if page > 1 && errors.As(err, &we) && we.Code == wire.CodeBadRequest {
				return fmt.Errorf("the review changed after page %d was printed (%s); ask again: kgz review text --all", page-1, display.SafeLine(we.Msg))
			}
			if page > 1 {
				return fmt.Errorf("after page %d was printed: %w", page-1, err)
			}
			return err
		}
		if page == 1 && v.Pages > wire.MaxAllPages {
			return fmt.Errorf("the review text is %d pages, more than --all prints (%d); read it a page at a time: kgz review text --page N --version %s, N from 1 to %d", v.Pages, wire.MaxAllPages, v.Version, v.Pages)
		}
		version = v.Version
		fmt.Fprint(env.stdout, display.Safe(v.Text))
		if v.Page >= v.Pages {
			return nil
		}
	}
}

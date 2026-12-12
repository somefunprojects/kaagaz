// Command kgz is the editor: on the text engine (text/buffer and friends),
// the view (view/) and the window above it (ui/), drawn through the surface
// port by the Gio backend. Usage: kgz [flags] [FILE]
//
// The window is the end-to-end loop: a file pane and the review document of
// the change, comments on ranges collected into a batch, the batch sent to
// the active agent session (by default the stand-in agent, which edits
// files on disk; with -agent host, the terminal of the host that subscribed
// on the control socket; with -acp "CMD", an ACP agent kgz runs as its child
// process and ends with it), and marks on the review's items. With -acp
// the strip shows the agent starting, ready, working or ended (and why),
// and an agent's permission request: cmd-alt-Y allows once, cmd-alt-N
// denies. With FILE (an existing regular file in cwd, ".", "..", or a path
// containing '/'; to open a new file: kgz ./NEWFILE) it
// opens on the git working tree that holds FILE (the stand-in agent then
// writes there); without, on a demo workspace of its own (copies of a few
// files, kept between runs under the user's cache directory; -fresh starts
// it over). The strip at the bottom of the window says which keys do
// something.
//
// The window listens on a control socket (package wire; -listen PATH, by
// default a new one in the user's socket directory) and prints its path.
// From any terminal, with KGZ_SOCKET set to that path (or with only one
// editor running), the client commands ask it to show things:
//
//	kgz open PATH[:LINE[-LINE]]
//	kgz show --refs REF REF...   (several: one multibuffer, in the order given)
//	kgz show --refs FILE         (the PATH:LINE references found in FILE; - = stdin)
//	kgz review
//	kgz comment PATH:LINE[-LINE] TEXT...
//	kgz resolve REF...
//
// KGZ_SESSION, when set (a host sets it in each terminal it makes), says
// which terminal asked. The client commands need no window and build on
// every platform; the window needs cgo on Linux (Gio).
//
// -demo plays the whole loop as a script, offscreen, and exits non-zero if
// any expectation fails; -demo -live plays it in the window. -shots DIR
// writes a picture of every step of that script into DIR (with FILE: the
// text view's own scenes instead). -bare FILE opens the text view alone.
// With -bench it measures input-to-paint-list times offscreen.
// cmd-= and cmd-- change the size of all text (10 to 32), cmd-0 gives -size back.
//
// Keys of the text view
// (macOS conventions; the table is view.MacKeymap): arrows with alt
// (word), cmd (line, document) and shift (select); cmd-Z / cmd-shift-Z;
// cmd-C/X/V; cmd-A; cmd-D adds the next occurrence; alt-click adds a
// cursor; cmd-alt-up/down adds a cursor above/below; tab / shift-tab;
// cmd-S saves, cmd-shift-S (or cmd-K cmd-S) overwrites a file that changed
// on disk (only if it is still what was shown), cmd-alt-R loads it instead
// (-bare only: in the window cmd-alt-R is the review, R86);
// cmd-alt-S writes into a file that cannot be replaced (not crash-safe);
// cmd-alt-T loads, cmd-alt-X deletes what a save left behind; cmd-alt-Z
// toggles soft wrap. With -bare: F2 has a stand-in agent edit above you, F4
// undoes its turn, F3 toggles scroll anchoring.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/display"
)

type mainRoute int

const (
	routeWindow mainRoute = iota
	routeClient
	routeUnknown
)

// routeMain decides how kgz handles args (os.Args[1:]) in cwd:
//   - empty: standalone window (windowMain)
//   - leading flags: parsed with the window's own flag set (defineWindowFlags); a flag it
//     does not define or a bad value is unknown; what follows the flags must be nothing
//     or the one FILE below (a file named -x is opened as ./-x)
//   - known client subcommand (clientCmds): client command (runClient)
//   - exactly one argument that is an existing regular file in cwd, contains
//     '/', or is "." or "..": standalone window (windowMain)
//   - everything else: unknown subcommand (prints usage to stderr and exits 2,
//     never opening a window).
func routeMain(args []string, cwd string) mainRoute {
	if len(args) == 0 {
		return routeWindow
	}
	rest := args
	if a := args[0]; strings.HasPrefix(a, "-") {
		fs := windowFlagSet()
		switch err := fs.Parse(args); {
		case errors.Is(err, flag.ErrHelp):
			return routeWindow // windowMain prints the window's flags
		case err != nil:
			return routeUnknown // a flag the window does not define, or a bad value
		}
		if len(fs.Args()) == 0 {
			if endsInTerminator(args) {
				return routeUnknown // "--" promises a FILE after it
			}
			return routeWindow
		}
		rest = fs.Args()
	} else if clientCmds[a] {
		return routeClient
	}
	// A name that starts with - is never FILE here, even if such a file exists: say ./-x.
	if len(rest) == 1 && !strings.HasPrefix(rest[0], "-") && isStandaloneTarget(rest[0], cwd) {
		return routeWindow
	}
	return routeUnknown
}

// windowFlagSet is a throwaway set of the window's own flags (defineWindowFlags), silent.
func windowFlagSet() *flag.FlagSet {
	fs := flag.NewFlagSet("kgz", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	defineWindowFlags(fs)
	return fs
}

// endsInTerminator says whether args' last "--" ended the flags, rather than being the
// value of a flag before it (-shots --): only then do the flags without it parse alone.
func endsInTerminator(args []string) bool {
	n := len(args)
	if n == 0 || args[n-1] != "--" {
		return false
	}
	fs := windowFlagSet()
	return fs.Parse(args[:n-1]) == nil && len(fs.Args()) == 0
}

func isStandaloneTarget(arg, cwd string) bool {
	if arg == "" {
		return false
	}
	if arg == "." || arg == ".." || strings.ContainsRune(arg, '/') ||
		(filepath.Separator != '/' && strings.ContainsRune(arg, filepath.Separator)) {
		return true
	}
	p := arg
	if cwd != "" && !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

func dispatch(args []string, env clientEnv, runWindow func()) int {
	switch routeMain(args, env.cwd) {
	case routeClient:
		return runClient(args, env)
	case routeUnknown:
		arg := display.SafeLine(args[0])
		fmt.Fprintf(env.stderr, "kgz: unknown command %q", display.SafeLine(strings.Join(args, " ")))
		if len(args) == 1 && args[0] != "" && !strings.HasPrefix(args[0], "-") && !strings.ContainsAny(args[0], ":/\\") {
			fmt.Fprintf(env.stderr, " (to open a new file: kgz ./%s)", arg)
		}
		fmt.Fprintf(env.stderr, "\n%s", clientUsage)
		return exitUsage
	default:
		runWindow()
		return exitOK
	}
}

func main() {
	cwd, _ := os.Getwd()
	env := clientEnv{getenv: os.Getenv, cwd: cwd, stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr}
	if code := dispatch(os.Args[1:], env, windowMain); code != exitOK {
		os.Exit(code)
	}
}

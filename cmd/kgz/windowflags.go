package main

import (
	"flag"
	"os"
	"time"
)

type windowFlagVals struct {
	family     *string
	size       *float64
	nosys      *bool
	wrap       *bool
	wrapIndent *int
	spin       *bool
	shots      *string
	bench      *bool
	bare       *bool
	demo       *bool
	text       *string
	live       *bool
	fresh      *bool
	drop       *bool
	delay      *time.Duration
	base       *string
	listen     *string
	agent      *string
	acpCmd     *string
	keysFlag   *string
}

// defineWindowFlags defines the window mode's flags on fs: windowMain parses them on
// the command line, and routeMain on a throwaway set to decide, before any window, whether
// the arguments are a window's at all (one definition, so the two cannot drift).
func defineWindowFlags(fs *flag.FlagSet) windowFlagVals {
	return windowFlagVals{
		family:     fs.String("font", "Go Mono", `font family (e.g. "Menlo", "SF Mono"; needs system fonts)`),
		size:       fs.Float64("size", 14, "the size of text in logical px: the code's, all other text in proportion; cmd-= and cmd-- change it, cmd-0 gives it back (under -keys jetbrains ctrl-alt-= / ctrl-alt-minus / ctrl-alt-0)"),
		nosys:      fs.Bool("nosysfonts", false, "use only the embedded Go fonts: no CJK, emoji or other fallback glyphs"),
		wrap:       fs.Bool("wrap", false, "-bare: soft wrap (cmd-alt-Z toggles it, without -keys)"),
		wrapIndent: fs.Int("wrapindent", 0, "with -wrap, continuation rows start this many columns right of the line's own indentation; negative: at column 0"),
		spin:       fs.Bool("spin", false, "-bare: redraw continuously to measure frame throughput"),
		shots:      fs.String("shots", "", "render scenes offscreen into `DIR` as numbered PNGs, then exit: the loop's steps, or with FILE the text view's scenes"),
		bench:      fs.Bool("bench", false, "measure per-frame CPU time offscreen on FILE and on a synthetic 200,000-line file, then exit"),
		bare:       fs.Bool("bare", false, "open FILE in the text view alone: no panes, comments or review"),
		demo:       fs.Bool("demo", false, "play the whole loop as a script on a scratch workspace, offscreen; exit non-zero if a step fails"),
		text:       fs.String("text", "", "with -demo: write a text frame of every step into `DIR` (backend/textsurface: characters and a legend of what colour shows); without -shots no GPU is used"),
		live:       fs.Bool("live", false, "with -demo: play the script in the window, at a pace one can follow, and leave the window open"),
		fresh:      fs.Bool("fresh", false, "start the demo workspace over (its files, comments and marks)"),
		drop:       fs.Bool("drop", false, "the stand-in agent loses the connection during the first send: the batch shows as UNCERTAIN"),
		delay:      fs.Duration("agentdelay", 1500*time.Millisecond, "how long the stand-in agent works before it writes"),
		base:       fs.String("base", os.Getenv("KAAGAZ_SESSION_BASE"), "the full id of the `commit` this session's worktree was created from, as the harness supplies it (also $KAAGAZ_SESSION_BASE): the review's base (source B). Default: the merge base of HEAD and the default branch (or HEAD when on the default branch)"),
		listen:     fs.String("listen", "", "the control socket `PATH` the window listens on (default: a new one in the user's socket directory; \"off\": none). `kgz open` and the other client commands reach the window there"),
		agent:      fs.String("agent", "demo", "where batches go: \"demo\" (the stand-in agent) or \"host\" (typed into the terminal of the host subscribed on the control socket, e.g. cmd/miniharness); -acp replaces both"),
		acpCmd:     fs.String("acp", "", "run this ACP agent as kgz's child process and send batches to it, e.g. -acp \"opencode acp\" (`COMMAND`, split on blanks; it runs in the working tree, ends when kgz ends, its stderr goes to a log in the user's cache directory, named when it starts). The strip shows it starting, ready, working or ended (and why); its permission requests show in the strip and the tray: ctrl-alt-Y allows once, ctrl-alt-shift-N denies, unanswered for 10 minutes they are declined"),
		keysFlag:   fs.String("keys", "", "the keys: \"vscode\" or \"jetbrains\" (that editor's keys for the commands and the text, plus cmd-K comment and the size keys: cmd-= / cmd-- / cmd-0, under jetbrains ctrl-alt-= / minus / 0). Default kgz's own: VS Code's, plus cmd-K comment, the size keys and the demo keys (F2 and cmd-shift-R the stand-in agent's next edit, F3 scroll anchoring and F4 undo the agent's turn in -bare, cmd-alt-Z wrap), which are real keys of both editors and so act only without -keys"),
	}
}

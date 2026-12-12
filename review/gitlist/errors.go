package gitlist

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// Kind is what went wrong with a git call.
type Kind uint8

const (
	// NoGit: no git program was found (or it could not be started).
	NoGit Kind = iota + 1
	// OldGit: git is older than MinVersion, or its version could not be read.
	OldGit
	// Timeout: a call did not finish within its time and was stopped.
	Timeout
	// Failed: git exited with an error.
	Failed
	// NotRepo: the folder is not inside a git working tree.
	NotRepo
	// BadBase: the base names no commit.
	BadBase
	// Closed: the Lister was closed.
	Closed
	// BadOutput: git's output was not in the form asked for.
	BadOutput
	// Missing: Blob was asked for an id the repository does not hold as
	// a blob.
	Missing
	// TooBig: a blob is larger than the caller's limit.
	TooBig
)

// Error is every error this package returns. Sentence is the one plain
// sentence that says which of the kinds happened; Error is the same.
type Error struct {
	Kind Kind
	// Call names the git call ("git diff"), empty when none ran.
	Call string
	// Exit is git's exit status for Failed, else 0.
	Exit int
	// Stderr is the first line git wrote to its error output, raw: the
	// caller escapes it (internal/display) before showing it.
	Stderr string
	// Output is git's whole error output for Failed, raw, as captured (at
	// most 64 KiB): for callers that look for a line, never for showing.
	Output string
	// After is the time limit that ran out, for Timeout.
	After time.Duration
	// Detail completes the sentence for kinds that need it.
	Detail string
	err    error
}

func (e *Error) Error() string { return e.Sentence() }
func (e *Error) Unwrap() error { return e.err }

// Sentence says what happened in one sentence. Its words from outside
// (git's error line, a base name) are raw; escape before display.
func (e *Error) Sentence() string {
	call := e.Call
	if call == "" {
		call = "git"
	}
	switch e.Kind {
	case NoGit:
		return "git was not found" + detail(e.Detail) + "; the review needs git " + MinVersion.String() + " or later."
	case OldGit:
		return "git " + e.Detail + " is too old: the review needs git " + MinVersion.String() + " or later (" + minWhy + ")."
	case Timeout:
		if e.Detail == "cancelled" {
			return call + " was stopped: its caller cancelled it."
		}
		return call + " did not finish within " + e.After.String() + " and was stopped."
	case Failed:
		s := call + " failed (exit " + strconv.Itoa(e.Exit) + ")"
		if e.Stderr != "" {
			s += ": " + e.Stderr
		}
		return strings.TrimSuffix(s, ".") + "."
	case NotRepo:
		return "not in a git working tree" + detail(e.Detail) + "."
	case BadBase:
		return "the base " + strconv.Quote(e.Detail) + " is not a commit in this repository."
	case Closed:
		return "the git reader was closed."
	case BadOutput:
		return call + " answered in an unexpected form" + detail(e.Detail) + "."
	case Missing:
		return "the repository has no blob " + e.Detail + "."
	case TooBig:
		return "the blob " + e.Detail + "."
	}
	return call + " went wrong."
}

func detail(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

// KindOf is err's Kind, or 0 if err is not from this package.
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return 0
}

// firstLine is the first non-empty line of b, at most 300 bytes.
func firstLine(b []byte) string {
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) > 300 {
			line = line[:300] + "…"
		}
		return line
	}
	return ""
}

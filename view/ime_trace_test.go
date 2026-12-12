package view

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Ruling R17: the input-method tests replay what the backend really calls.
//
// testdata/imetrace holds traces of port.TextInputClient calls recorded by
// backend/giosurface (TestIMETraces there; the format is in its
// imetrace.go): the calls the window's frame code makes when Gio's own
// input-method state machine is driven through typing, composing,
// committing, cancelling and the accent popup, with one and with several
// cursors, and the answers the editor gave. Replaying one makes every call
// in order, requires every answer to be the recorded one (an editor that
// answers otherwise would have been sent other calls by the platform: the
// trace is stale and is recorded again), and then checks the outcome.
//
// A hand-written sequence (ime_multi_test.go, the reviews' tests) says what
// we believe the platform does; these say what it did.

type imeTraceFile struct {
	name    string
	doc     string
	cursors []int
	main    int
	lines   []string
	want    string
	wantN   int
	undo    string
	hasUndo bool
}

func readIMETrace(t *testing.T, file string) imeTraceFile {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	tr := imeTraceFile{name: filepath.Base(file), wantN: -1}
	unq := func(s string) string {
		out, err := strconv.Unquote(strings.TrimSpace(s))
		if err != nil {
			t.Fatalf("%s: %q: %v", file, s, err)
		}
		return out
	}
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		word, rest, _ := strings.Cut(l, " ")
		switch word {
		case "doc":
			tr.doc = unq(rest)
		case "cursors":
			for _, f := range strings.Fields(rest) {
				n, _ := strconv.Atoi(f)
				tr.cursors = append(tr.cursors, n)
			}
		case "main":
			tr.main, _ = strconv.Atoi(rest)
		case "want":
			tr.want = unq(rest)
		case "wantcursors":
			tr.wantN, _ = strconv.Atoi(rest)
		case "undo":
			tr.undo, tr.hasUndo = unq(rest), true
		default:
			tr.lines = append(tr.lines, l)
		}
	}
	if len(tr.cursors) == 0 || tr.wantN < 0 {
		t.Fatalf("%s: not a trace (no cursors or no outcome)", file)
	}
	return tr
}

// replayIMETrace makes the trace's calls on x's editor. It returns the
// first answer that differs from the recorded one, or "".
func replayIMETrace(x *harness, tr imeTraceFile) string {
	ints := func(s string, n int) []int {
		f := strings.Fields(s)
		if len(f) < n {
			x.t.Fatalf("%s: short line %q", tr.name, s)
		}
		out := make([]int, n)
		for i := range out {
			v, err := strconv.Atoi(f[i])
			if err != nil {
				x.t.Fatalf("%s: %q: %v", tr.name, s, err)
			}
			out[i] = v
		}
		return out
	}
	for i, l := range tr.lines {
		at := fmt.Sprintf("%s line %d (%s)", tr.name, i+1, l)
		word, args, _ := strings.Cut(l, " ")
		answer, asked := "", false
		if word != "ReplaceText" && word != "#" { // their text may hold anything
			var call string
			call, answer, asked = strings.Cut(l, " = ")
			word, args, _ = strings.Cut(call, " ")
			if word == "=" { // "Len = 9": no arguments
				word, args = call, ""
			}
		}
		got := ""
		switch word {
		case "#":
			if args == "report" {
				x.frame() // the client's frame comes between the input and the report
			}
			continue
		case "ReplaceText":
			f := strings.SplitN(args, " ", 3)
			if len(f) != 3 {
				x.t.Fatalf("%s: malformed", at)
			}
			text, err := strconv.Unquote(f[2])
			if err != nil {
				x.t.Fatalf("%s: %v", at, err)
			}
			a := ints(args, 2)
			x.ed.ReplaceText(a[0], a[1], text)
			continue
		case "SetMarkedRange":
			a := ints(args, 2)
			x.ed.SetMarkedRange(a[0], a[1])
			continue
		case "SetSelection":
			a := ints(args, 2)
			x.ed.SetSelection(a[0], a[1])
			continue
		case "CaretGeom":
			x.ed.CaretGeom()
			continue
		case "Len":
			got = strconv.Itoa(x.ed.Len())
		case "Selection":
			a, b := x.ed.Selection()
			got = fmt.Sprintf("%d %d", a, b)
		case "MarkedRange":
			a, b, ok := x.ed.MarkedRange()
			got = fmt.Sprintf("%d %d %t", a, b, ok)
		case "TextForRange":
			a := ints(args, 2)
			got = strconv.Quote(x.ed.TextForRange(a[0], a[1]))
		default:
			x.t.Fatalf("%s: unknown call", at)
		}
		if !asked {
			x.t.Fatalf("%s: a question without its recorded answer", at)
		}
		if got != answer {
			return fmt.Sprintf("%s: the editor answers %s, the recording has %s", at, got, answer)
		}
	}
	return ""
}

func imeTraceHarness(t *testing.T, tr imeTraceFile) *harness {
	x := newHarness(t, tr.doc)
	rs := make([]selection.Range, len(tr.cursors))
	for i, c := range tr.cursors {
		rs[i] = selection.Caret(c)
	}
	x.setSel(tr.main, rs...)
	x.pause(2e9) // the composition is its own undo group
	return x
}

func imeTraceFiles(t *testing.T) []string {
	files, err := filepath.Glob("testdata/imetrace/*.trace")
	if err != nil || len(files) < 10 {
		t.Fatalf("recorded traces: %d found (%v); they come from backend/giosurface TestIMETraces", len(files), err)
	}
	return files
}

func TestIMEReplaysRecordedTraces(t *testing.T) {
	for _, file := range imeTraceFiles(t) {
		tr := readIMETrace(t, file)
		t.Run(strings.TrimSuffix(tr.name, ".trace"), func(t *testing.T) {
			x := imeTraceHarness(t, tr)
			if diff := replayIMETrace(x, tr); diff != "" {
				t.Fatalf("%s\n(the platform would have gone on differently from here: record the traces again, DT_UPDATE_TRACES=1 go test ./backend/giosurface -run TestIMETraces, and read what changed)", diff)
			}
			x.wantText(tr.want)
			if n := len(x.ed.Selections().Ranges()); n != tr.wantN {
				t.Errorf("%d cursors afterwards, want %d: %s", n, tr.wantN, x.sel())
			}
			if _, _, ok := x.ed.MarkedRange(); ok {
				t.Errorf("a composition is still open after the trace")
			}
			if tr.hasUndo {
				x.do("edit.undo")
				x.wantText(tr.undo)
			}
		})
	}
}

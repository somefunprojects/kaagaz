package agentport_test

// The prompt corpus (R26): real batches over real files of this repository,
// rendered once, delivered by every route, and read back from the text
// alone. See testdata/corpus/cases.json and DECISIONS 13.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/acp"
	"github.com/somefunprojects/kaagaz/agentport/acp/acptest"
	"github.com/somefunprojects/kaagaz/agentport/harness/fakeharness"
	"github.com/somefunprojects/kaagaz/agentport/textsink"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

const corpusRoot = "/home/dev/doctalk"

type corpusComment struct {
	File  string `json:"file"`
	Lines []int  `json:"lines"`
	Match string `json:"match"`
	Point int    `json:"point"`
	Whole bool   `json:"whole"`
	Body  string `json:"body"`
}

type corpusStep struct {
	Attach  string         `json:"attach"`
	As      string         `json:"as"`
	CRLF    bool           `json:"crlf"`
	Comment *corpusComment `json:"comment"`
	Edit    *struct {
		File string `json:"file"`
		To   string `json:"to"`
	} `json:"edit"`
	Detach string `json:"detach"`
}

type corpusCase struct {
	Name     string       `json:"name"`
	Note     string       `json:"note"`
	EditDiff string       `json:"edit_diff"`
	Steps    []corpusStep `json:"steps"`
	Seal     struct {
		IncludeOrphaned bool `json:"include_orphaned"`
	} `json:"seal"`
	Thread *struct {
		Comment  int    `json:"comment"`
		Outcome  string `json:"outcome"`
		Reply    string `json:"reply"`
		Followup string `json:"followup"`
	} `json:"thread"`
}

// made is what the test knows of a comment independently of the prompt:
// the file it was made on and the bytes selected there.
type made struct {
	id         comments.ID
	path       string
	commented  string // the file's text when the comment was made
	start, end int
	body       string
}

type builtCase struct {
	batch comments.Batch
	made  []made
	now   map[string]string // each attached file's text at sending
	reply string            // the agent's earlier reply, for a thread
	follo string
}

func loadCorpus(t *testing.T) []corpusCase {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "corpus", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []corpusCase `json:"cases"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Cases
}

var (
	corpusArchiveMu sync.Mutex
	corpusArchives  = map[string]map[string]string{}
)

func loadCorpusArchive(t *testing.T, commit string) map[string]string {
	t.Helper()
	corpusArchiveMu.Lock()
	defer corpusArchiveMu.Unlock()
	if m, ok := corpusArchives[commit]; ok {
		return m
	}
	data, err := os.ReadFile(filepath.Join("testdata", "corpus", commit+".txtar"))
	if err != nil {
		t.Fatal(err)
	}
	m := parseTxtar(string(data))
	corpusArchives[commit] = m
	return m
}

// parseTxtar reads a txtar archive (lines of the form "-- name --" separate
// files) into a map of name to file contents.
func parseTxtar(src string) map[string]string {
	files := map[string]string{}
	var name string
	var body strings.Builder
	flush := func() {
		if name != "" {
			files[name] = body.String()
			body.Reset()
		}
	}
	for len(src) > 0 {
		var line string
		if i := strings.IndexByte(src, '\n'); i >= 0 {
			line, src = src[:i+1], src[i+1:]
		} else {
			line, src = src, ""
		}
		trimmed := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if strings.HasPrefix(trimmed, "-- ") && strings.HasSuffix(trimmed, " --") && len(trimmed) > 6 {
			flush()
			name = strings.TrimSpace(trimmed[3 : len(trimmed)-3])
			continue
		}
		if name != "" {
			body.WriteString(line)
		}
	}
	flush()
	return files
}

func corpusFile(t *testing.T, key string, crlf bool) string {
	t.Helper()
	commit, rel, ok := strings.Cut(key, "/")
	if !ok {
		t.Fatalf("corpus key %q has no commit prefix", key)
	}
	s, ok := loadCorpusArchive(t, commit)[rel]
	if !ok {
		t.Fatalf("corpus archive %s.txtar has no %q", commit, rel)
	}
	if crlf {
		s = strings.ReplaceAll(s, "\n", "\r\n")
	}
	return s
}

// lineStart returns the offset of the start of 1-based line n of s.
func lineStart(t *testing.T, s string, n int) int {
	t.Helper()
	off := 0
	for i := 1; i < n; i++ {
		j := strings.IndexByte(s[off:], '\n')
		if j < 0 {
			t.Fatalf("no line %d", n)
		}
		off += j + 1
	}
	return off
}

// linesAt is comments' rule for the lines of [start, end), counted here
// again: a range ending just after a line break does not include the next
// line.
func linesAt(s string, start, end int) string {
	first := strings.Count(s[:start], "\n") + 1
	last := first
	if end > start {
		last = strings.Count(s[:end], "\n") + 1
		if s[end-1] == '\n' {
			last--
		}
		last = max(last, first)
	}
	if first == last {
		return fmt.Sprint(first)
	}
	return fmt.Sprintf("%d-%d", first, last)
}

// occursAt reports whether sub occurs in s at a place whose lines are at.
func occursAt(s, sub, at string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if strings.HasPrefix(s[i:], sub) && linesAt(s, i, i+len(sub)) == at {
			return true
		}
	}
	return false
}

// lineDiff returns the hunks that turn a into b, as replacements of whole
// lines in a's byte offsets, last first.
func lineDiff(a, b string) []change.Replace {
	split := func(s string) []string { return strings.SplitAfter(s, "\n") }
	x, y := split(a), split(b)
	n, m := len(x), len(y)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []change.Replace
	off := make([]int, n+1)
	for i := range x {
		off[i+1] = off[i] + len(x[i])
	}
	i, j := 0, 0
	for i < n || j < m {
		if i < n && j < m && x[i] == y[j] {
			i++
			j++
			continue
		}
		i0, j0 := i, j
		for i < n || j < m {
			if i < n && j < m && x[i] == y[j] {
				break
			}
			if j >= m || i < n && lcs[i+1][j] >= lcs[i][j+1] {
				i++
			} else {
				j++
			}
		}
		out = append([]change.Replace{{Start: off[i0], End: off[i], Text: strings.Join(y[j0:j], "")}}, out...)
	}
	return out
}

func buildCase(t *testing.T, c corpusCase) builtCase {
	t.Helper()
	n := 0
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{
		NewID: func(p string) string { n++; return fmt.Sprintf("%s%08x", p, uint32(n)*2654435761) },
		Now:   func() time.Time { return time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	bufs := map[string]*buffer.Buffer{}
	var out builtCase
	text := func(p string) string { return bufs[p].Snapshot().Text().String() }
	for _, s := range c.Steps {
		switch {
		case s.Attach != "":
			p := s.As
			if p == "" {
				_, p, _ = strings.Cut(s.Attach, "/")
			}
			buf, err := buffer.Open(bytes.NewReader([]byte(corpusFile(t, s.Attach, s.CRLF))), buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			bufs[p] = buf
			if _, err := book.Attach(p, buf); err != nil {
				t.Fatal(err)
			}
		case s.Comment != nil:
			cm := s.Comment
			cur := text(cm.File)
			var start, end int
			switch {
			case cm.Whole:
				start, end = 0, len(cur)
			case cm.Match != "":
				if strings.Count(cur, cm.Match) != 1 {
					t.Fatalf("%s: match %q occurs %d times", c.Name, cm.Match, strings.Count(cur, cm.Match))
				}
				start = strings.Index(cur, cm.Match)
				end = start + len(cm.Match)
			case cm.Point > 0:
				start = lineStart(t, cur, cm.Point)
				end = start
			default:
				start = lineStart(t, cur, cm.Lines[0])
				end = lineStart(t, cur, cm.Lines[1]+1)
			}
			snap := bufs[cm.File].Snapshot()
			v, err := book.Add(cm.File, comments.Selection{Rev: uint64(snap.Rev()), Start: start, End: end}, cm.Body, comments.Human)
			if err != nil {
				t.Fatalf("%s: add: %v", c.Name, err)
			}
			out.made = append(out.made, made{id: v.ID, path: cm.File, commented: cur, start: start, end: end, body: cm.Body})
		case s.Edit != nil:
			buf := bufs[s.Edit.File]
			to := corpusFile(t, s.Edit.To, false)
			for _, h := range lineDiff(text(s.Edit.File), to) {
				snap := buf.Snapshot()
				cs, err := change.New(snap.Text().Len(), h)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := buf.Apply(buffer.Tx{Actor: 1, Base: snap.Rev(), Changes: cs}); err != nil {
					t.Fatal(err)
				}
			}
			if text(s.Edit.File) != to {
				t.Fatalf("%s: the edit did not reach %s", c.Name, s.Edit.To)
			}
		case s.Detach != "":
			if err := book.Detach(s.Detach); err != nil {
				t.Fatal(err)
			}
		}
	}
	if th := c.Thread; th != nil {
		first, err := book.Seal(comments.SealOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range []comments.DeliveryState{comments.Held, comments.Sending, comments.Delivered} {
			if err := book.SetDelivery(first.ID, comments.DeliveryUpdate{State: st}); err != nil {
				t.Fatal(err)
			}
		}
		id := out.made[th.Comment].id
		if err := book.ReportOutcome(first.ID, id, comments.Outcome(th.Outcome), th.Reply); err != nil {
			t.Fatal(err)
		}
		if err := book.Reopen(id); err != nil {
			t.Fatal(err)
		}
		if err := book.FollowUp(id, th.Followup); err != nil {
			t.Fatal(err)
		}
		out.reply, out.follo = th.Reply, th.Followup
	}
	b, err := book.Seal(comments.SealOptions{Note: c.Note, EditDiff: c.EditDiff, IncludeOrphaned: c.Seal.IncludeOrphaned})
	if err != nil {
		t.Fatalf("%s: seal: %v", c.Name, err)
	}
	out.batch = b
	out.now = map[string]string{}
	for p := range bufs {
		out.now[p] = text(p)
	}
	return out
}

// TestPromptCorpus renders every case, compares it with its golden file,
// and reads it back (fidelity): from the text alone, for every comment, the
// path, the lines, the exact quoted bytes (compared with the file as it was
// when the comment was made), the code now where it changed, the comment's
// text, and the ids that ParseReplies expects.
func TestPromptCorpus(t *testing.T) {
	cases := loadCorpus(t)
	if len(cases) < 15 {
		t.Fatalf("corpus has %d cases, want at least 15", len(cases))
	}
	statuses := map[string]bool{}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			bc := buildCase(t, c)
			p := agentport.Render(bc.batch, agentport.RenderOptions{Root: corpusRoot})
			golden(t, filepath.Join("corpus", "golden", c.Name), corpusGolden(c.Name, p))
			checkPasteable(t, p.Text)
			rv, err := readPrompt(p.Text)
			if err != nil {
				t.Fatalf("reading the prompt back: %v\n%s", err, p.Text)
			}
			checkFidelity(t, bc, p, rv, false)
			for _, rc := range rv.Comments {
				statuses[rc.Status] = true
			}
			// The compact form (DECISIONS 16), read back the same way.
			checkCompact(t, p.Compact)
			cv, err := readCompact(p.Compact)
			if err != nil {
				t.Fatalf("reading the compact form back: %v\n%s", err, p.Compact)
			}
			checkFidelity(t, bc, p, cv, true)
		})
	}
	for _, st := range []string{"current", "moved", "changed", "orphaned", "unchecked"} {
		if !statuses[st] {
			t.Errorf("no case has a comment that is %s", st)
		}
	}
}

// corpusGolden is the golden text of a case: what each route hands over,
// then the compact form the text route types (DECISIONS 16), then the rich
// form that the acp and harness routes carry byte for byte.
func corpusGolden(name string, p agentport.Prompt) string {
	var w strings.Builder
	fmt.Fprintf(&w, "# corpus case %s (pinned 4db7e8e), rendered with root %s\n", name, corpusRoot)
	var links, files []string
	for _, f := range p.Files {
		links = append(links, (&url.URL{Scheme: "file", Path: corpusRoot + "/" + f.Path}).String())
		files = append(files, fmt.Sprintf("%s:%d", f.Path, f.Line))
	}
	fmt.Fprintf(&w, "# route acp: session/prompt with one text block (the rich text), then resource_link %s\n", strings.Join(links, " "))
	fmt.Fprintf(&w, "# route harness: Prompt.Text (the rich text) and Prompt.Files %s\n", strings.Join(files, " "))
	w.WriteString("# route text: the compact text, typed into the terminal or put on the clipboard; ends handed over\n")
	fmt.Fprintf(&w, "# ---- compact text (route text), %d lines\n", strings.Count(p.Compact, "\n"))
	w.WriteString(p.Compact)
	fmt.Fprintf(&w, "# ---- rich text (routes acp and harness; route text when set to rich), %d lines\n", strings.Count(p.Text, "\n"))
	w.WriteString(p.Text)
	return w.String()
}

// checkCompact: the compact form goes to a terminal too (DECISIONS 13, 16).
// No rune unsafe to show but line break and tab, and its own lines (the
// answer line, the notes that hold no value) at most 100 bytes.
func checkCompact(t *testing.T, text string) {
	t.Helper()
	if !utf8.ValidString(text) {
		t.Fatal("compact form is not valid UTF-8")
	}
	for i, r := range text {
		if r != '\n' && r != '\t' && display.Unsafe(r) {
			t.Fatalf("compact form holds %U at byte %d", r, i)
		}
	}
	for _, l := range strings.Split(text, "\n") {
		own := l == cAnswerMany || strings.HasPrefix(l, "[") // notes, but not those that hold a value
		for _, v := range []string{"[note: ", "[earlier, ", "[on removed lines, as in base ", "[changed while waiting to send; ", "[at the point between "} {
			own = own && !strings.HasPrefix(l, v)
		}
		if own && len(l) > 100 {
			t.Errorf("own line of %d bytes: %q", len(l), l)
		}
	}
}

// checkPasteable: the text route hands the prompt to a terminal (DECISIONS
// 13). No rune that is unsafe to show other than line break and tab; lines
// of the renderer's own words at most 100 bytes.
func checkPasteable(t *testing.T, text string) {
	t.Helper()
	if !utf8.ValidString(text) {
		t.Fatal("prompt is not valid UTF-8")
	}
	for i, r := range text {
		if r != '\n' && r != '\t' && display.Unsafe(r) {
			t.Fatalf("prompt holds %U at byte %d", r, i)
		}
	}
	inValue := false
	fence := ""
	for n, l := range strings.Split(text, "\n") {
		switch {
		case fence != "":
			if l == fence {
				fence = ""
			}
			continue
		case fenceOpen.MatchString(l):
			fence = fenceOpen.FindStringSubmatch(l)[1]
			continue
		case strings.HasPrefix(l, "<ask>") || l == "<thread>":
			inValue = !strings.HasSuffix(l, "</ask>")
			continue
		case inValue:
			inValue = !strings.HasSuffix(l, "</ask>") && l != "</thread>"
			continue
		case strings.HasPrefix(l, "<comment ") || strings.HasPrefix(l, "<review "):
			continue // they hold paths and notes
		case strings.HasPrefix(l, "Paths are relative to "):
			continue // it holds the root
		}
		if len(l) > 100 {
			t.Errorf("line %d of the renderer's own words is %d bytes: %q", n+1, len(l), l)
		}
	}
}

// checkFidelity checks what was read back from the rich form, or (compact)
// from the compact form, which by design (DECISIONS 16) carries no batch
// id, no root, no edit diff (only a note that there are edits) and no text
// now of a changed comment (only that it changed, and where it is now).
func checkFidelity(t *testing.T, bc builtCase, p agentport.Prompt, rv readReview, compact bool) {
	t.Helper()
	b := bc.batch
	if (!compact && rv.ID != string(b.ID)) || rv.Count != len(b.Items) || len(rv.Comments) != len(b.Items) {
		t.Fatalf("review %q with %d (%d) comments, want %q with %d", rv.ID, rv.Count, len(rv.Comments), b.ID, len(b.Items))
	}
	if rv.Root != corpusRoot {
		t.Errorf("root %q", rv.Root)
	}
	if rv.Note != b.Note {
		t.Errorf("note %q, want %q", rv.Note, b.Note)
	}
	switch {
	case compact && rv.Edited != (b.EditDiff != ""):
		t.Errorf("edits noted %v, edit diff %q", rv.Edited, b.EditDiff)
	case !compact && b.EditDiff != "" && (rv.EditDiff == nil || rv.EditDiff.Text() != b.EditDiff):
		t.Errorf("edit diff not read back exactly")
	}
	byID := map[comments.ID]made{}
	for _, m := range bc.made {
		byID[m.id] = m
	}
	var ids []comments.ID
	for i, rc := range rv.Comments {
		it := b.Items[i]
		ids = append(ids, comments.ID(rc.ID))
		m, ok := byID[comments.ID(rc.ID)]
		if !ok || rc.ID != string(it.Comment) {
			t.Fatalf("comment %d: id %q is not the item's %q", i, rc.ID, it.Comment)
		}
		if rc.File != m.path {
			t.Errorf("%s: file %q, want %q", rc.ID, rc.File, m.path)
		}
		if rc.Body != m.body {
			t.Errorf("%s: body %q, want %q", rc.ID, rc.Body, m.body)
		}
		// The lines as commented, from the file as it was then.
		wantWas := linesAt(m.commented, m.start, m.end)
		switch rc.Status {
		case "current":
			if rc.Lines != wantWas || rc.WasLines != "" {
				t.Errorf("%s: lines %q was %q, want %q", rc.ID, rc.Lines, rc.WasLines, wantWas)
			}
		default:
			if rc.WasLines != wantWas {
				t.Errorf("%s: was_lines %q, want %q", rc.ID, rc.WasLines, wantWas)
			}
		}
		// The exact quoted bytes.
		quote := m.commented[m.start:m.end]
		switch {
		case rc.Point:
			if quote != "" {
				t.Errorf("%s: read as a point, but %d bytes were selected", rc.ID, len(quote))
			}
			// The compact form places a point in its line by the text around it.
			if compact && (!strings.HasSuffix(m.commented[:m.start], rc.Attrs["before"]) || !strings.HasPrefix(m.commented[m.start:], rc.Attrs["after"]) ||
				rc.Attrs["before"]+rc.Attrs["after"] == "") {
				t.Errorf("%s: point between %q and %q, not where it was made", rc.ID, rc.Attrs["before"], rc.Attrs["after"])
			}
		case rc.Quote.Cut && compact:
			// Cut in whole lines, the lines between named (DECISIONS 16).
			fs, ls, ok := strings.Cut(wantWas, "-")
			if !ok {
				ls = fs
			}
			f, err1 := strconv.Atoi(fs)
			l, err2 := strconv.Atoi(ls)
			if err1 != nil || err2 != nil {
				t.Fatalf("%s: lines %q", rc.ID, wantWas)
			}
			if !strings.HasPrefix(quote, rc.Quote.Head) || !strings.HasSuffix(quote, rc.Quote.Tail) ||
				rc.Attrs["gap"] != gapLines(f, l, rc.Quote) || rc.Attrs["gap_of"] != wantWas {
				t.Errorf("%s: cut quote does not match the selection, or names lines %q of %q", rc.ID, rc.Attrs["gap"], rc.Attrs["gap_of"])
			}
		case rc.Quote.Cut:
			if rc.Quote.Len != len(quote) || !strings.HasPrefix(quote, rc.Quote.Head) || !strings.HasSuffix(quote, rc.Quote.Tail) ||
				len(rc.Quote.Head) == 0 || len(rc.Quote.Tail) == 0 {
				t.Errorf("%s: cut quote of %d bytes does not match the %d selected", rc.ID, rc.Quote.Len, len(quote))
			}
		default:
			if rc.Quote.Text() != quote {
				t.Errorf("%s: quote\n%q\nwant\n%q", rc.ID, rc.Quote.Text(), quote)
			}
		}
		// Where it is now, checked against the file as it is now.
		now, attached := bc.now[m.path]
		switch rc.Status {
		case "current", "moved":
			if !attached {
				t.Fatalf("%s: %s but not attached", rc.ID, rc.Status)
			}
			at := rc.Lines
			if !occursAt(now, quote, at) {
				t.Errorf("%s: the quote is not at lines %s of the file now", rc.ID, at)
			}
			if rc.Status == "moved" && at == wantWas {
				t.Errorf("%s: moved but on the same lines", rc.ID)
			}
		case "changed":
			if compact {
				if rc.Lines != fmt.Sprintf("%d-%d", it.Now.First, it.Now.Last) && rc.Lines != fmt.Sprint(it.Now.First) || strings.Contains(now, quote) {
					t.Errorf("%s: changed, at %q (item: %+v), or the quote is still in the file", rc.ID, rc.Lines, it.Now)
				}
				break
			}
			if rc.Now == nil || rc.Now.Cut {
				t.Fatalf("%s: changed without the text now", rc.ID)
			}
			if !occursAt(now, rc.Now.Text(), rc.NowLines) || rc.NowLines != rc.Lines {
				t.Errorf("%s: the text now is not at lines %s of the file now", rc.ID, rc.Lines)
			}
			if strings.Contains(now, quote) {
				t.Errorf("%s: changed, but the quote is still in the file", rc.ID)
			}
		case "orphaned":
			if !rc.Lost || strings.Contains(now, quote) {
				t.Errorf("%s: orphaned, but lost=%v and the quote is in the file now: %v", rc.ID, rc.Lost, strings.Contains(now, quote))
			}
		case "unchecked":
			if !rc.NotChecked {
				t.Errorf("%s: unchecked without saying so", rc.ID)
			}
		default:
			t.Errorf("%s: status %q", rc.ID, rc.Status)
		}
		if len(it.Notes) != len(rc.Notes) {
			t.Errorf("%s: %d notes, want %d", rc.ID, len(rc.Notes), len(it.Notes))
		}
		for j, n := range it.Notes {
			if j < len(rc.Notes) && !strings.HasSuffix(rc.Notes[j], n.Text) {
				t.Errorf("%s: note %d %q, want it to end with %q", rc.ID, j, rc.Notes[j], n.Text)
			}
		}
	}
	if bc.reply != "" && len(rv.Comments[0].Notes) != 2 {
		t.Errorf("thread: %q", rv.Comments[0].Notes)
	}
	// The ids that ParseReplies expects: the prompt's comments, the list in
	// how_to_answer, and the answer an agent writes with them.
	if fmt.Sprint(rv.AnswerIDs) != fmt.Sprint(ids) || fmt.Sprint(p.Comments) != fmt.Sprint(ids) {
		t.Errorf("ids: comments %v, how_to_answer %v, Prompt.Comments %v", ids, rv.AnswerIDs, p.Comments)
	}
	var answer strings.Builder
	answer.WriteString("Done.\n\n")
	for _, id := range rv.AnswerIDs {
		fmt.Fprintf(&answer, "%s: reply | ok\n", id)
	}
	if got := agentport.ParseReplies(answer.String(), p.Comments); len(got) != len(ids) {
		t.Errorf("ParseReplies took %d of %d answers", len(got), len(ids))
	}
}

// TestPromptCorpusEveryRoute sends every case by every route and checks
// that each one carries its golden text byte for byte: the ACP peer gets the
// rich form as the text block with one resource_link per file, the harness
// as Prompt.Text with Prompt.Files, the terminal and the clipboard the
// compact form (DECISIONS 16) as typed or copied text, ending handed over;
// a text sink set to rich types the rich form.
func TestPromptCorpusEveryRoute(t *testing.T) {
	for _, c := range loadCorpus(t) {
		t.Run(c.Name, func(t *testing.T) {
			bc := buildCase(t, c)
			p := agentport.Render(bc.batch, agentport.RenderOptions{Root: corpusRoot})
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			client, peer := corpusACP(t)
			list, err := client.Sessions(ctx)
			if err != nil || len(list) != 1 {
				t.Fatal(list, err)
			}
			if _, err := client.Send(ctx, list[0].ID, p); err != nil {
				t.Fatal(err)
			}
			if !peer.WaitPrompts(ctx, 1) {
				t.Fatal("acp peer got no prompt")
			}
			got := peer.Prompts()[0]
			if got.Text != p.Text {
				t.Error("acp: the text block is not the rendered text")
			}
			if len(got.Links) != len(p.Files) {
				t.Fatalf("acp: links %v for files %v", got.Links, p.Files)
			}
			for i, f := range p.Files {
				want := (&url.URL{Scheme: "file", Path: corpusRoot + "/" + f.Path}).String()
				if got.Links[i] != want {
					t.Errorf("acp: link %q, want %q", got.Links[i], want)
				}
			}

			h := fakeharness.New(
				[]agentport.SessionInfo{{ID: "held", State: agentport.StateIdle, Root: corpusRoot}},
				[]agentport.SessionInfo{{ID: "term", Root: corpusRoot}})
			if _, err := h.Send(ctx, "held", p); err != nil {
				t.Fatal(err)
			}
			if r := h.Received("held"); len(r) != 1 || r[0].Text != p.Text || fmt.Sprint(r[0].Files) != fmt.Sprint(p.Files) {
				t.Error("harness: not the rendered prompt")
			}

			clip := &fakeharness.Clipboard{}
			sink := textsink.New(h, clip, corpusRoot)
			for _, to := range []agentport.SessionID{"term", textsink.ClipboardSession} {
				acc, err := sink.Send(ctx, to, p)
				if err != nil || !acc.HandedOver {
					t.Fatalf("text %s: %+v %v", to, acc, err)
				}
			}
			if typed := h.Typed("term"); len(typed) != 1 || typed[0] != p.Compact {
				t.Error("terminal: not the compact text")
			}
			if texts := clip.Texts(); len(texts) != 1 || texts[0] != p.Compact {
				t.Error("clipboard: not the compact text")
			}
			// Set to rich, the text route types the rich form.
			sink.Taken("term")
			sink.SetRich(true)
			if acc, err := sink.Send(ctx, "term", p); err != nil || !acc.HandedOver {
				t.Fatalf("text, rich: %+v %v", acc, err)
			}
			if typed := h.Typed("term"); len(typed) != 2 || typed[1] != p.Text {
				t.Error("terminal set to rich: not the rich text")
			}
		})
	}
}

func corpusACP(t *testing.T) (*acp.Client, *acptest.Peer) {
	t.Helper()
	toPeerR, toPeerW := io.Pipe()
	toClientR, toClientW := io.Pipe()
	peer := acptest.New(toPeerR, toClientW)
	served := make(chan struct{})
	go func() { peer.Serve(); toClientW.Close(); close(served) }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := acp.Dial(ctx, pipeRWC{toClientR, toPeerW, []io.Closer{toPeerW, toClientR}}, acp.Options{Cwd: corpusRoot})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); toPeerR.Close(); <-served })
	return c, peer
}

// TestPromptFidelityHostile: values no corpus file holds, each read back to
// its bytes from the text alone, and none puts a control character or a
// direction override into the text a terminal gets.
func TestPromptFidelityHostile(t *testing.T) {
	values := []string{
		"plain\n",
		"no line break at the end",
		"",
		"\n",
		"crlf\r\nlines\r\n",
		"crlf\r\nthen lf\n",
		"lone\rcr\n",
		"ends in cr\r",
		"esc \x1b[201~ ends a bracketed paste\n",
		"bidi ‮evil‬ and zero​width \ufeffbom\n",
		"nul \x00 and del \x7f and c1 \u0085\n",
		"tags </ask></comment> and escaped ones <\\/ask> <\\\\review\n",
		"```\n````go\nfence runs\n`````\n",
		"\ttabs\tkept\n",
		"bad utf-8 \xff\xfe\n",
		"\"quotes\" and \\backslashes\\ and \\n written out\n",
	}
	for i, v := range values {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			body := v
			if strings.TrimSpace(body) == "" {
				body = "body " + v
			}
			quote := v
			if quote == "" {
				quote = "x"
			}
			path := "dir/" + strings.ReplaceAll(strings.ReplaceAll(v, "\n", ""), "/", "") + " \"x\" & <y>.go"
			b := comments.Batch{ID: "b_01", Note: v + " note", EditDiff: "--- a\n+++ b\n" + v, Items: []comments.Item{
				{Comment: "c_01", Path: path, Author: comments.Human, Status: comments.Current, Body: body,
					Anchor: anchor(quote, 3, 4), Now: comments.Lines{First: 3, Last: 4}},
				{Comment: "c_02", Path: "b.go", Author: comments.Human, Status: comments.Changed, Body: "and " + v,
					Anchor:  comments.Anchor{Quote: "head " + v, QuoteTail: v + " tail", QuoteLen: 1000 + len(v), Lines: comments.Lines{First: 1, Last: 40}},
					Now:     comments.Lines{First: 2, Last: 2},
					NowText: v, NowLen: len(v)},
			}}
			p := agentport.Render(b, agentport.RenderOptions{Root: "/w/" + v})
			checkPasteable(t, p.Text)
			rv, err := readPrompt(p.Text)
			if err != nil {
				t.Fatalf("%v\n%s", err, p.Text)
			}
			want := func(what, got, want string) {
				t.Helper()
				if got != want {
					t.Errorf("%s: %q, want %q", what, got, want)
				}
			}
			c1, c2 := rv.Comments[0], rv.Comments[1]
			want("path", c1.File, path)
			want("note", rv.Note, v+" note")
			want("root", rv.Root, "/w/"+v)
			want("body", c1.Body, body)
			want("body 2", c2.Body, "and "+v)
			want("quote", c1.Quote.Text(), quote)
			want("head", c2.Quote.Head, "head "+v)
			want("tail", c2.Quote.Tail, v+" tail")
			if c2.Quote.Len != 1000+len(v) {
				t.Errorf("cut quote length %d", c2.Quote.Len)
			}
			if c2.Now == nil {
				t.Fatal("no text now")
			}
			want("now", c2.Now.Text(), v)
			want("edit diff", rv.EditDiff.Text(), "--- a\n+++ b\n"+v)
		})
	}
}

// TestParseRepliesRecordedAnswers: the final messages a cheap model wrote
// when given corpus prompts 05, 08 and 15 (DECISIONS 13, experiment), as it
// wrote them. Every comment's answer is taken.
func TestParseRepliesRecordedAnswers(t *testing.T) {
	recorded := []struct {
		text string
		ids  []comments.ID
		want []comments.Outcome
	}{
		{"c_9e3779b1: reply | No change needed. `fenced` in agentport/render.go (line 76) already runs `text = esc(text, inCode)` before the backtick scan, so the fence is computed on the final escaped text.\n",
			[]comments.ID{"c_9e3779b1"}, []comments.Outcome{comments.Replied}},
		{"c_9e3779b1: done | In comments/lock_unix.go, lockFile now returns `fmt.Errorf(\"%s: %w\", f.Name(), ErrLocked)` for the contended case, so errors.Is(err, ErrLocked) still works.\n" +
			"c_3c6ef362: reply | I can't tell whether it was deliberate, because nothing in the file says so. I left the code unchanged.\n",
			[]comments.ID{"c_9e3779b1", "c_3c6ef362"}, []comments.Outcome{comments.Edited, comments.Replied}},
		{"c_9e3779b1: done | The state() doc comment in agentport/textsink/textsink.go now says idle means only that the terminal is free to type into, not that the agent is idle.\n" +
			"c_3c6ef362: done | I renamed the DeliveryState constant HandedOver to TypedOrCopied in comments/types.go. I kept the stored value \"handed-over\" so saved data still loads.\n" +
			"c_daa66d13: declined | I can't list the three routes without inventing two of them.\n",
			[]comments.ID{"c_9e3779b1", "c_3c6ef362", "c_daa66d13"}, []comments.Outcome{comments.Edited, comments.Edited, comments.Declined}},
	}
	for i, r := range recorded {
		got := agentport.ParseReplies(r.text, r.ids)
		if len(got) != len(r.want) {
			t.Fatalf("answer %d: %d replies, want %d", i, len(got), len(r.want))
		}
		for j, g := range got {
			if g.Comment != r.ids[j] || g.Outcome != r.want[j] {
				t.Errorf("answer %d reply %d: %+v", i, j, g)
			}
		}
	}
}

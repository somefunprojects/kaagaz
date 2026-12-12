package testrig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/comments"
)

var ops = map[string]bool{"==": true, "!=": true, "~": true, "!~": true, ">=": true, "<=": true}

// expect PROBE [ARGS] OP VALUE
func (r *run) expect(args []string) error {
	opAt := -1
	for i, a := range args {
		if ops[a] {
			opAt = i
		}
	}
	if opAt < 1 || opAt != len(args)-2 {
		return usage("expect PROBE [ARGS] OP VALUE, OP one of == != ~ !~ >= <=")
	}
	op := args[opAt]
	val, err := r.text(args[opAt+1])
	if err != nil {
		return usageError{err}
	}
	if err := vacuous(op, val); err != nil {
		return err
	}
	got, err := r.probe(args[0], args[1:opAt])
	if err != nil {
		return err
	}
	ok := false
	switch op {
	case "==":
		ok = got == val
	case "!=":
		ok = got != val
	case "~":
		ok = strings.Contains(got, val)
	case "!~":
		ok = !strings.Contains(got, val)
	case ">=", "<=":
		g, err1 := strconv.ParseFloat(got, 64)
		v, err2 := strconv.ParseFloat(val, 64)
		if err1 != nil || err2 != nil {
			return fmt.Errorf("%s compares numbers; got %q, value %q", op, got, val)
		}
		ok = (op == ">=" && g >= v) || (op == "<=" && g <= v)
	}
	if !ok {
		return fmt.Errorf("want %s %s %q\n got %q", strings.Join(args[:opAt], " "), op, val, got)
	}
	return nil
}

func n(args []string, k int, u string) error {
	if len(args) != k {
		return usage("probe %s", u)
	}
	return nil
}

// probe returns the state a probe names, as text.
func (r *run) probe(name string, args []string) (string, error) {
	ed := r.target()
	switch name {
	case "text":
		return ed.Text(), nil
	case "line":
		if err := n(args, 1, "line N (from 1)"); err != nil {
			return "", err
		}
		i, err := strconv.Atoi(args[0])
		if err != nil {
			return "", usage("line N (from 1), not %q", args[0])
		}
		lines := strings.Split(ed.Text(), "\n")
		if i < 1 || i > len(lines) {
			return "", fmt.Errorf("line %d: the text has %d lines", i, len(lines))
		}
		return lines[i-1], nil
	case "selected":
		s := ed.Selections().Main()
		return ed.Text()[s.From():s.To()], nil
	case "sel":
		// every selection, "LINE:COL" or "ANCHOR-HEAD" from 1, columns in characters
		var parts []string
		text := ed.Text()
		at := func(off int) string {
			ls := strings.LastIndexByte(text[:off], '\n') + 1
			return fmt.Sprintf("%d:%d", strings.Count(text[:off], "\n")+1, len([]rune(text[ls:off]))+1)
		}
		for _, s := range ed.Selections().Ranges() {
			if s.Empty() {
				parts = append(parts, at(s.Head))
			} else {
				parts = append(parts, at(s.Anchor)+"-"+at(s.Head))
			}
		}
		return strings.Join(parts, " "), nil
	case "status":
		s, _ := ed.StatusText()
		return s, nil
	case "modified":
		return strconv.FormatBool(r.doc.Modified()), nil
	case "top":
		return strconv.Itoa(ed.TopLine() + 1), nil
	case "control-error":
		return r.ctlErr, nil
	case "modal":
		// what the close modal says, a line each (R95), "" with none
		if r.loop == nil {
			return "", errors.New("modal: only in a loop")
		}
		return r.loop.W.ModalText(), nil
	case "message":
		if r.loop != nil {
			return r.loop.W.Message(), nil
		}
		return ed.Message(), nil
	case "clipboard":
		return r.sf.Clipboard(), nil
	case "disk":
		if err := n(args, 1, "disk FILE"); err != nil {
			return "", err
		}
		root := r.dir
		if r.loop != nil {
			root = r.root()
		}
		p, err := inside(root, args[0])
		if err != nil {
			return "", err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return "<" + err.Error() + ">", nil
		}
		return string(data), nil
	case "row":
		if err := n(args, 1, "row R (from 0)"); err != nil {
			return "", err
		}
		i, err := strconv.Atoi(args[0])
		if err != nil || i < 0 || i >= r.sf.Grid().Rows {
			return "", fmt.Errorf("no row %s", args[0])
		}
		return r.sf.Grid().RowText(i), nil
	case "legend":
		if err := n(args, 1, "legend R (from 0)"); err != nil {
			return "", err
		}
		i, err := strconv.Atoi(args[0])
		if err != nil || i < 0 || i >= r.sf.Grid().Rows {
			return "", fmt.Errorf("no row %s", args[0])
		}
		d := r.dumpRegion(textsurface.Region{R0: i, R1: i, C0: 0, C1: r.sf.Grid().Cols - 1})
		_, leg, _ := strings.Cut(d, "-- legend --\n")
		if len(leg) > 3 {
			leg = strings.TrimSpace(leg[3:])
		}
		return leg, nil
	case "frame":
		return r.dump(), nil
	case "colour":
		// colour R:C: the colours of a cell of the last frame, whatever
		// the theme calls them: "RRGGBB on RRGGBB" (text on background;
		// "-" for a cell with no text, or no background painted)
		if err := n(args, 1, "colour R:C"); err != nil {
			return "", err
		}
		return r.cellColours(args[0])
	case "theme-issues":
		// the pairs of colours the theme's check reported when the theme
		// verb applied it, joined with " | "; "" for a theme that passes
		return r.issueNames(), nil
	}
	switch name {
	case "asked":
		// whether the last step's events asked for a frame
		return strconv.FormatBool(r.asked), nil
	case "button":
		// the line (from 1) of the comment button in the last frame, "sel"
		// after it for the button of a selection; "none" without one
		var l int
		var sel, ok bool
		if r.loop != nil {
			l, _, sel, ok = r.loop.W.CommentButton()
		} else {
			l, _, sel, ok = r.ed.CommentButton()
			l++
		}
		switch {
		case !ok:
			return "none", nil
		case sel:
			return strconv.Itoa(l) + " sel", nil
		}
		return strconv.Itoa(l), nil
	case "commented":
		// the editor target: the range its comment button last asked for
		if r.loop != nil {
			break
		}
		return r.commented, nil
	}
	if r.loop == nil {
		return "", fmt.Errorf("unknown probe %q (or one only a loop has)", name)
	}
	w := r.loop.W
	switch name {
	case "focus":
		return w.Focus(), nil
	case "caret-in":
		return w.CaretIn(), nil
	case "composing":
		return strconv.FormatBool(w.Composing()), nil
	case "composer":
		// the lines (from 1) the open comment box is on: "3" or "3-5"; "closed"
		f, l, ok := w.ComposerLines()
		switch {
		case !ok:
			return "closed", nil
		case f == l:
			return strconv.Itoa(f), nil
		}
		return fmt.Sprintf("%d-%d", f, l), nil
	case "hints":
		return strings.Join(w.Hints(), " | "), nil
	case "file":
		return w.Summary().File, nil
	case "summary":
		if err := n(args, 1, "summary FIELD (File Drafts Sent Comments Batches Reviewed Total Lapsed Complete)"); err != nil {
			return "", err
		}
		v := reflect.ValueOf(w.Summary()).FieldByName(args[0])
		if !v.IsValid() {
			return "", fmt.Errorf("Summary has no field %s", args[0])
		}
		return fmt.Sprint(v.Interface()), nil
	case "coverage":
		s, _ := w.Coverage()
		return s, nil
	case "agentline":
		s, _ := w.AgentLine()
		return s, nil
	case "question", "tray-note", "orphans", "agent-procs":
		return r.acpProbe(name)
	case "review":
		return w.ReviewText(), nil
	case "items":
		return strconv.Itoa(len(w.ReviewItems())), nil
	case "item-states":
		// "path:state" of every review item, in order
		var parts []string
		for _, it := range w.ReviewItems() {
			parts = append(parts, it.Path+":"+it.State)
		}
		return strings.Join(parts, " "), nil
	case "ranges":
		return strconv.Itoa(len(w.CommentRanges())), nil
	case "panics":
		k, _ := w.Panics()
		return strconv.Itoa(k), nil
	case "mark":
		// the state a comment's gutter mark shows, by its shape
		if err := n(args, 1, "mark BODY"); err != nil {
			return "", err
		}
		id, err := r.commentID(args[0])
		if err != nil {
			return "", err
		}
		return w.CommentMark(id), nil
	case "box", "box-text":
		// whether a comment's box is open, and what the open box shows
		if err := n(args, 1, name+" BODY"); err != nil {
			return "", err
		}
		id, err := r.commentID(args[0])
		if err != nil {
			return "", err
		}
		if name == "box-text" {
			return w.BoxText(id), nil
		}
		if w.BoxOpen(id) {
			return "open", nil
		}
		return "closed", nil
	case "tray-selected", "tinted":
		// bodies of the comment selected in the tray, or of those whose range is tinted
		ids := w.TintedComments()
		if name == "tray-selected" {
			ids = []comments.ID{w.TraySelected()}
		}
		var parts []string
		for _, id := range ids {
			if v, ok := r.loop.Book.Get(id); ok {
				parts = append(parts, v.Body)
			}
		}
		sort.Strings(parts)
		return strings.Join(parts, " | "), nil
	case "codeview":
		return strconv.FormatBool(w.CodeView()), nil
	case "code":
		return w.CodeDump(), nil
	case "comment":
		if err := n(args, 2, "comment BODY FIELD (state delivery outcome status tray count)"); err != nil {
			return "", err
		}
		return r.comment(args[0], args[1])
	case "mb", "mb-caret", "mb-stat", "mb-states", "doc", "file-state", "same-doc", "mb-button", "mb-marks", "mb-more":
		return r.mbProbe(name, args)
	}
	return "", fmt.Errorf("unknown probe %q", name)
}

// allComments is every comment: on a file's text, then on removed lines.
func (r *run) allComments() []comments.View {
	return append(r.loop.Book.List(""), r.loop.Book.ListBase("")...)
}

// commentID is the id of the one comment that says body.
func (r *run) commentID(body string) (comments.ID, error) {
	body, err := r.text(body) // "@x": a long body, or one a script line cannot hold
	if err != nil {
		return "", err
	}
	body = strings.TrimRight(body, "\n")
	var ids []comments.ID
	for _, v := range r.allComments() {
		if v.Body == body {
			ids = append(ids, v.ID)
		}
	}
	if len(ids) != 1 {
		return "", fmt.Errorf("%d comments say %q", len(ids), body)
	}
	return ids[0], nil
}

func (r *run) comment(body, field string) (string, error) {
	var vs []comments.View
	for _, v := range r.allComments() {
		if v.Body == body {
			vs = append(vs, v)
		}
	}
	if field == "count" {
		return strconv.Itoa(len(vs)), nil
	}
	if len(vs) != 1 {
		return fmt.Sprintf("<%d comments say %q>", len(vs), body), nil
	}
	v := vs[0]
	switch field {
	case "state":
		return fmt.Sprint(v.State), nil
	case "delivery":
		return fmt.Sprint(v.Delivery), nil
	case "outcome":
		return fmt.Sprint(v.Outcome), nil
	case "status":
		return fmt.Sprint(v.Status), nil
	case "tray":
		return r.loop.W.DeliveryOf(v.ID), nil
	case "quote":
		return v.Anchor.Quote, nil
	case "lines":
		// the lines (from 1) its range is on in the file's open document
		// now: "3" or "3-5"; "none" if it is not placed there
		f, l, ok := r.loop.W.CommentLines(v.ID)
		switch {
		case !ok:
			return "none", nil
		case f == l:
			return strconv.Itoa(f), nil
		}
		return fmt.Sprintf("%d-%d", f, l), nil
	}
	return "", fmt.Errorf("comment field %q (state delivery outcome status tray quote lines count)", field)
}

// frame-is NAME [rows A-B] [cols A-B]: the frame (or part) equals the
// golden file frames/SCENARIO/NAME.txt beside the scenario.
func (r *run) frameIs(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: frame-is NAME [rows A-B] [cols A-B]")
	}
	if err := r.settle(); err != nil {
		return fmt.Errorf("frame-is %s: %v", args[0], err)
	}
	g := r.sf.Grid()
	rg := g.All()
	for i := 1; i < len(args); i += 2 {
		if i+1 >= len(args) {
			return errors.New("usage: frame-is NAME [rows A-B] [cols A-B]")
		}
		a, b, ok := strings.Cut(args[i+1], "-")
		x, err1 := strconv.Atoi(a)
		y, err2 := strconv.Atoi(b)
		if !ok || err1 != nil || err2 != nil {
			return fmt.Errorf("bad range %q", args[i+1])
		}
		// a region outside the grid, or upside down, is empty: its golden
		// would hold the legend line alone and match every frame
		lim := g.Rows
		if args[i] == "cols" {
			lim = g.Cols
		}
		if x < 0 || y < x || y >= lim {
			return usage("frame-is: %s %s is not inside the grid (%s 0-%d)", args[i], args[i+1], args[i], lim-1)
		}
		switch args[i] {
		case "rows":
			rg.R0, rg.R1 = x, y
		case "cols":
			rg.C0, rg.C1 = x, y
		default:
			return usage("frame-is: %q is not rows or cols", args[i])
		}
	}
	got := r.dumpRegion(rg)
	for _, re := range r.redact {
		got = re.ReplaceAllStringFunc(got, func(m string) string { return strings.Repeat("*", utf8.RuneCountInString(m)) })
	}
	path, err := inside(filepath.Join(filepath.Dir(r.sc.Path), "frames", r.sc.Name), args[0]+".txt")
	if err != nil {
		return err
	}
	if r.o.Update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, []byte(got), 0o644)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%v (run with -update to write it)", err)
	}
	if want := string(data); want != got {
		return fmt.Errorf("frame %s differs (-want +got; -update rewrites it):\n%s", args[0], Diff(want, got))
	}
	return nil
}

// settleFrames bounds settle's frames without progress. A list's
// scrollbar ticks are placed a slice a frame after its heights move,
// settled within listTickSettle(L) frames (view/listlane.go:
// 2*(1+ceil(L/48)), L at most 2*marked+64), so 256 frames hold the ticks of
// some 6000 marked items once the heights are still. While the heights
// still move (the lines off the screen being laid out, items measured:
// ui.Workspace.LanesLeft falls) the frames are progress and not counted: a
// long wrapped list converges in as many frames as it takes.
const settleFrames = 256

// settle paints frames until no list the last frame painted has ticks
// left to place (ui.Workspace.LanesSettling), so a compared frame is never
// one caught while they are placed: how soon background work lands, and
// so how many frames ran since a height moved, depends on the machine's
// load. Only the lanes: a frame that asks for another for any other reason
// (a strip note cleared at the next frame) is compared as it is. Bounded by
// progress: it fails when settleFrames frames in a row leave the lists'
// work (LanesLeft) where it was. The "asked" probe keeps what the last
// step's events asked.
func (r *run) settle() error {
	if r.loop == nil {
		return nil // the editor target has no list
	}
	asked := r.asked
	defer func() { r.asked = asked }()
	// a file tab's change marks are made off the UI goroutine
	// (ui/changediff.go): as soon as the machine allows, so waited for
	for end := time.Now().Add(20 * time.Second); r.loop.W.MarksSettling(); {
		if time.Now().After(end) {
			return errors.New("a file tab's change marks were still being made after 20 s")
		}
		time.Sleep(time.Millisecond)
		r.frame()
	}
	left := r.loop.W.LanesLeft()
	for n := 0; r.loop.W.LanesSettling(); n++ {
		if n == settleFrames {
			return fmt.Errorf("a list's scrollbar ticks are still being placed after %d frames without progress (they settle within listTickSettle frames, view/listlane.go): they never settle", settleFrames)
		}
		r.frame()
		if now := r.loop.W.LanesLeft(); now < left {
			left, n = now, -1 // progress (below the least so far): the count starts again
		}
	}
	return nil
}

// Diff is a line diff of two frames, by position: a frame's rows stay
// where they are, so the n-th line of one is compared with the n-th of the
// other, except in the legend, compared as a set of lines.
func Diff(want, got string) string {
	wg, wl, _ := strings.Cut(want, "-- legend --\n")
	gg, gl, _ := strings.Cut(got, "-- legend --\n")
	var b strings.Builder
	w, g := strings.Split(wg, "\n"), strings.Split(gg, "\n")
	for i := 0; i < max(len(w), len(g)); i++ {
		var a, c string
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			c = g[i]
		}
		if a != c {
			fmt.Fprintf(&b, "row %02d\n-%s\n+%s\n", i, a, c)
		}
	}
	set := func(s string) map[string]bool {
		m := map[string]bool{}
		for _, l := range strings.Split(s, "\n") {
			if l != "" {
				m[l] = true
			}
		}
		return m
	}
	ws, gs := set(wl), set(gl)
	var lines []string
	for l := range ws {
		if !gs[l] {
			lines = append(lines, "-"+l)
		}
	}
	for l := range gs {
		if !ws[l] {
			lines = append(lines, "+"+l)
		}
	}
	sort.Slice(lines, func(i, j int) bool {
		return lines[i][1:] < lines[j][1:] || (lines[i][1:] == lines[j][1:] && lines[i] < lines[j])
	})
	if len(lines) > 0 {
		b.WriteString("legend\n" + strings.Join(lines, "\n") + "\n")
	}
	return b.String()
}

package testrig

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// The multibuffer's verbs and probes (note 06 plan, step 2; loop only).
//
//	generated DIR N LINES   (before loop) N files DIR/f000.go.. of LINES lines "fK line J"
//	mb-open SPEC...         excerpts PATH:L1-L2 of files in one scroll, in the review pane's place
//	mb-many E DIR N         E excerpts over the N generated files: excerpt i is lines
//	                        3(i/N)+1..3(i/N)+2 of file i mod N
//	mb-close                the review pane gets its place back
//	mb-goto NEEDLE          the multibuffer gets the keys; caret to NEEDLE in a live excerpt
//	mb-reveal N             item N (from 1; 0 the last, -1 the one before) to the top
//	mb-note NEEDLE          press the note row (of an excerpt) that holds NEEDLE ("⋯ N lines · unfold")
//	close FILE              close the person's tab of FILE
//	mb-button click         press and release the multibuffer's comment button (R47.7) as last painted
//	mb-button drag POS      press it, drag cell by cell to POS, release
//	mb-mark click BODY [N]  press the gutter mark of the comment that says BODY in excerpt N (default:
//	                        the first excerpt that shows it)
//	mb-head CELL [N]        press the cell that says CELL (↑ ↓ − zoom unzoom fold unfold) in the head of
//	                        excerpt N (default 1)
//	mb-head-double [N]      double-click the head of excerpt N (default 1), left of its cells: enters its file
//	mb-edge up|down [N]     press the expand control at the top (up) or bottom (down) of excerpt N
//	                        (default 1), in the gutter of its first (last) row (FASTLANE 2; it was an
//	                        edge row, "↓ 12 more lines", before piece 9)

// generated adds N files of LINES lines to the scenario's files.
func (r *run) generated(args []string) error {
	if err := want(3, args, "generated DIR N LINES (before loop)"); err != nil {
		return err
	}
	k, err1 := strconv.Atoi(args[1])
	lines, err2 := strconv.Atoi(args[2])
	if err1 != nil || err2 != nil || k < 1 || lines < 1 {
		return usage("generated DIR N LINES, two numbers from 1")
	}
	for i := range k {
		name := genName(args[0], i)
		var b strings.Builder
		for j := 1; j <= lines; j++ {
			fmt.Fprintf(&b, "f%03d line %d\n", i, j)
		}
		r.sc.Sections[name] = b.String()
		r.sc.Order = append(r.sc.Order, name)
	}
	return nil
}

func genName(dir string, i int) string { return fmt.Sprintf("%s/f%03d.go", dir, i) }

func (r *run) mbCmd(cmd string, args []string) error {
	if r.loop == nil {
		return fmt.Errorf("%s: only in a loop", cmd)
	}
	w := r.loop.W
	switch cmd {
	case "mb-open":
		if len(args) == 0 {
			return usage("mb-open PATH:L1-L2 ...")
		}
		if err := w.OpenMultibuffer(r.sf, args); err != nil {
			return err
		}
	case "mb-many":
		if err := want(3, args, "mb-many EXCERPTS DIR FILES"); err != nil {
			return err
		}
		e, err1 := strconv.Atoi(args[0])
		k, err2 := strconv.Atoi(args[2])
		if err1 != nil || err2 != nil || e < 1 || k < 1 {
			return usage("mb-many EXCERPTS DIR FILES, two numbers from 1")
		}
		specs := make([]string, e)
		for i := range e {
			at := 3*(i/k) + 1
			specs[i] = fmt.Sprintf("%s:%d-%d", genName(args[1], i%k), at, at+1)
		}
		if err := w.OpenMultibuffer(r.sf, specs); err != nil {
			return err
		}
	case "mb-close":
		if err := want(0, args, "mb-close"); err != nil {
			return err
		}
		w.CloseMultibuffer(r.sf)
	case "mb-goto":
		if err := want(1, args, "mb-goto NEEDLE"); err != nil {
			return err
		}
		needle, err := r.text(args[0])
		if err != nil {
			return err
		}
		// the files of a multibuffer are read in the background: one shown
		// already (what a "wait" before saw) says nothing of the others, so
		// the step waits for an excerpt that shows the needle
		var last error
		if err := r.waitUntil(func() bool { last = w.MultibufferGoTo(r.sf, needle); return last == nil }); err != nil {
			return fmt.Errorf("%v: %v", err, last)
		}
	case "mb-reveal":
		if err := want(1, args, "mb-reveal N (from 1; 0 the last)"); err != nil {
			return err
		}
		k, err := strconv.Atoi(args[0])
		if err != nil {
			return usage("mb-reveal N, a number")
		}
		if err := w.MultibufferReveal(k); err != nil {
			return err
		}
	case "mb-note":
		if err := want(1, args, "mb-note NEEDLE"); err != nil {
			return err
		}
		needle, err := r.text(args[0])
		if err != nil {
			return err
		}
		p, ok := w.MultibufferNotePoint(needle)
		if !ok {
			return fmt.Errorf("no note row showing %q is in view in the multibuffer", needle)
		}
		return r.pointer("click", []string{fmt.Sprintf("@%g,%g", p.X, p.Y)})
	case "mb-button":
		if len(args) < 1 || (args[0] != "click" && args[0] != "drag") || (args[0] == "click") != (len(args) == 1) || len(args) > 2 {
			return usage("mb-button click | mb-button drag POS")
		}
		_, _, p, _, ok := w.MultibufferCommentButton()
		if !ok {
			return errors.New("no comment button in the multibuffer in the last frame")
		}
		at := fmt.Sprintf("@%g,%g", p.X, p.Y)
		if args[0] == "click" {
			return r.pointer("click", []string{at})
		}
		return r.drag([]string{at, args[1]})
	case "mb-mark":
		if len(args) < 2 || len(args) > 3 || args[0] != "click" {
			return usage("mb-mark click BODY [EXCERPT]")
		}
		id, err := r.commentID(args[1])
		if err != nil {
			return err
		}
		k := 0
		if len(args) == 3 {
			if k, err = strconv.Atoi(args[2]); err != nil || k < 1 {
				return usage("mb-mark click BODY [EXCERPT], EXCERPT from 1")
			}
		}
		for _, m := range w.MultibufferMarks() {
			if m.ID == id && (k == 0 || m.Excerpt == k) {
				return r.pointer("click", []string{fmt.Sprintf("@%g,%g", m.At.X, m.At.Y)})
			}
		}
		return fmt.Errorf("no gutter mark of %q in view in excerpt %d of the multibuffer", args[1], k)
	case "mb-head-double":
		if len(args) > 1 {
			return usage("mb-head-double [EXCERPT]")
		}
		k := 1
		if len(args) == 1 {
			var err error
			if k, err = strconv.Atoi(args[0]); err != nil || k < 1 {
				return usage("mb-head-double [EXCERPT], EXCERPT from 1")
			}
		}
		p, ok := w.MultibufferHeadPoint(k)
		if !ok {
			return fmt.Errorf("no head of excerpt %d of the multibuffer in view", k)
		}
		if err := r.pointer("click", []string{fmt.Sprintf("@%g,%g", p.X, p.Y), "x2"}); err != nil {
			return err
		}
		return r.wait([]string{"idle"})
	case "mb-edge":
		if len(args) < 1 || len(args) > 2 || (args[0] != "up" && args[0] != "down") {
			return usage("mb-edge up|down [EXCERPT]")
		}
		k := 1
		if len(args) == 2 {
			var err error
			if k, err = strconv.Atoi(args[1]); err != nil || k < 1 {
				return usage("mb-edge up|down [EXCERPT], EXCERPT from 1")
			}
		}
		p, ok := w.MultibufferEdgePoint(k, args[0] == "down")
		if !ok {
			return fmt.Errorf("no %s edge row of excerpt %d of the multibuffer in view", args[0], k)
		}
		return r.pointer("click", []string{fmt.Sprintf("@%g,%g", p.X, p.Y)})
	case "mb-head":
		if len(args) < 1 || len(args) > 2 {
			return usage("mb-head CELL [EXCERPT]")
		}
		k := 1
		if len(args) == 2 {
			var err error
			if k, err = strconv.Atoi(args[1]); err != nil || k < 1 {
				return usage("mb-head CELL [EXCERPT], EXCERPT from 1")
			}
		}
		p, ok := w.MultibufferCellPoint(k, args[0])
		if !ok {
			return fmt.Errorf("no cell %q in the head of excerpt %d of the multibuffer in view", args[0], k)
		}
		return r.pointer("click", []string{fmt.Sprintf("@%g,%g", p.X, p.Y)})
	case "close":
		if err := want(1, args, "close FILE"); err != nil {
			return err
		}
		if err := w.CloseFile(r.sf, args[0]); err != nil {
			return err
		}
	}
	r.frame()
	return nil
}

// mbProbe answers the multibuffer's probes:
//
//	mb               the multibuffer's rows as text, like "code" ("" when none is shown)
//	mb-caret         where its caret is, "PATH:LINE" (line from 1 of the file), or "none"
//	mb-stat FIELD    made (editors made so far), editors (kept now), items, live, copies, files
//	doc FILE         the text of the workspace's open document of FILE, "<closed>" if none
//	file-state FILE  tab (the person's tab), held (by multibuffers only) or closed, and how many hold it,
//	                 once no file read is in flight
//	same-doc FILE    whether every excerpt of FILE edits the document the workspace has open for it
//	mb-button        the comment button in the last frame: "EXCERPT:LINE" (line from 1), " sel" after it for a
//	                 selection's; "none"
//	mb-marks         the gutter marks in the last frame, "EXCERPT:LINE BODY", joined with " | "
//	mb-more [N]      how many lines excerpt N's expand control (default 1) would show, "↑ A ↓ B", as
//	                 the last frame painted it (what its edge rows said before piece 9)
func (r *run) mbProbe(name string, args []string) (string, error) {
	w := r.loop.W
	switch name {
	case "mb":
		return w.MultibufferDump(), nil
	case "mb-more":
		k := 1
		if len(args) > 1 {
			return "", usage("mb-more [EXCERPT]")
		}
		if len(args) == 1 {
			var err error
			if k, err = strconv.Atoi(args[0]); err != nil || k < 1 {
				return "", usage("mb-more [EXCERPT], EXCERPT from 1")
			}
		}
		a, b, ok := w.MultibufferMore(k)
		if !ok {
			return "", fmt.Errorf("excerpt %d of the multibuffer not painted", k)
		}
		return fmt.Sprintf("↑ %d ↓ %d", a, b), nil
	case "mb-caret":
		if err := n(args, 0, "mb-caret"); err != nil {
			return "", err
		}
		return w.MultibufferCaret(), nil
	case "mb-stat":
		if err := n(args, 1, "mb-stat made|editors|items|live|copies|files"); err != nil {
			return "", err
		}
		m, l := w.Multibuffer(), w.MultibufferList()
		if m == nil {
			return "", errors.New("no multibuffer is open")
		}
		live, copies := m.Counts()
		switch args[0] {
		case "made":
			return strconv.Itoa(l.EditorsMade()), nil
		case "editors":
			return strconv.Itoa(l.EditorsLive()), nil
		case "items":
			return strconv.Itoa(m.Snapshot().Len()), nil
		case "live":
			return strconv.Itoa(live), nil
		case "copies":
			return strconv.Itoa(copies), nil
		case "files":
			return strconv.Itoa(len(m.Files())), nil
		}
		return "", usage("mb-stat made|editors|items|live|copies|files")
	case "mb-states":
		if err := n(args, 0, "mb-states"); err != nil {
			return "", err
		}
		m := w.Multibuffer()
		if m == nil {
			return "", errors.New("no multibuffer is open")
		}
		var out []string
		for _, s := range m.States() {
			out = append(out, s.String())
		}
		return strings.Join(out, " "), nil
	case "doc":
		if err := n(args, 1, "doc FILE"); err != nil {
			return "", err
		}
		d := w.DocumentOf(args[0])
		if d == nil {
			return "<closed>", nil
		}
		return d.Buf.Snapshot().Text().String(), nil
	case "file-state":
		if err := n(args, 1, "file-state FILE"); err != nil {
			return "", err
		}
		// a file still being read is neither held nor closed yet: the
		// reads a multibuffer started land in any order, so let them land
		// (a wait for one excerpt says nothing of the others)
		if err := r.waitUntil(func() bool { return !w.Loading() }); err != nil {
			return "", fmt.Errorf("file-state: files still loading: %v", err)
		}
		s, k := w.FileState(args[0])
		return fmt.Sprintf("%s %d", s, k), nil
	case "mb-button":
		if err := n(args, 0, "mb-button"); err != nil {
			return "", err
		}
		x, l, _, sel, ok := w.MultibufferCommentButton()
		switch {
		case !ok:
			return "none", nil
		case sel:
			return fmt.Sprintf("%d:%d sel", x, l), nil
		}
		return fmt.Sprintf("%d:%d", x, l), nil
	case "mb-marks":
		if err := n(args, 0, "mb-marks"); err != nil {
			return "", err
		}
		var out []string
		for _, m := range w.MultibufferMarks() {
			body := string(m.ID)
			if v, ok := r.loop.Book.Get(m.ID); ok {
				body = v.Body
			}
			out = append(out, fmt.Sprintf("%d:%d %s", m.Excerpt, m.Line, body))
		}
		return strings.Join(out, " | "), nil
	case "same-doc":
		if err := n(args, 1, "same-doc FILE"); err != nil {
			return "", err
		}
		m := w.Multibuffer()
		d := w.DocumentOf(args[0])
		if m == nil || d == nil {
			return "false", nil
		}
		snap, found := m.Snapshot(), false
		for i := 0; i < snap.Len(); i++ {
			it := snap.Item(i)
			if it.Text == nil || it.Text.Path != args[0] {
				continue
			}
			if it.Text.Doc != d {
				return "false", nil
			}
			found = true
		}
		return strconv.FormatBool(found), nil
	}
	return "", fmt.Errorf("unknown probe %q", name)
}

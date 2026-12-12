package ui

// R77 amended: an item's one plain reason, what is behind More, and the
// failures that always have a line in the pane.

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

var neverByDefault = regexp.MustCompile(`(?i)\batoms?\b|demoted|token stream|\(proved:|^why:|session base|worktree|hostile-proof`)

// itemView is the words of item 0's head and of its rows.
func itemView(w *Workspace) (amber, reason, rows, buttons []string) {
	snap := w.ReviewComposite()
	it0 := snap.Doc.Items[0]
	for i := range snap.Len() {
		x := snap.Item(i)
		it := snap.ItemOf(x.ID)
		if x.Head == nil || it == nil || it.Content != it0.Content {
			continue
		}
		for _, c := range x.Head.Cells {
			switch c.Role {
			case view.CellSuspicion:
				amber = append(amber, c.Text)
			case view.CellReason:
				reason = append(reason, c.Text)
			case view.CellButton:
				buttons = append(buttons, c.Action)
			}
		}
		if x.Head.Kind == view.HeadNotice {
			rows = append(rows, x.Head.Cells[0].Text)
		}
	}
	return
}

// Every kind of note line, and reasons of every source, in both views.
func TestR77EveryNoteLineInBothViews(t *testing.T) {
	rs := func(r ...reviewdoc.Reason) []reviewdoc.Reason { return r }
	amber := func(sig, ev string) reviewdoc.Reason {
		return reviewdoc.Reason{Signal: sig, Lane: reviewdoc.Decisions, Points: 70, Evidence: ev}
	}
	eol := reviewdoc.Reason{Signal: "line endings changed"}
	cases := map[string][]reviewdoc.Reason{
		"one plain":      rs(reviewdoc.Reason{Signal: "size", Points: 2, Evidence: "2 changed lines"}, reviewdoc.Reason{Signal: "content change, nothing suspicious found"}),
		"line endings":   rs(reviewdoc.Reason{Signal: "size", Points: 2, Evidence: "2 changed lines"}, eol),
		"one suspicion":  rs(amber(gounits.SigRemoved, "func (T) größe"), reviewdoc.Reason{Signal: "size", Points: 40, Evidence: "90 changed lines"}),
		"many of each":   rs(amber(gounits.SigRemoved, "func A"), amber(gounits.SigAPI, "func A removed"), amber(gounits.SigAPI, "func B removed"), amber("dependency manifest", "go.mod"), eol, reviewdoc.Reason{Signal: gounits.SigControl, Points: 30, Evidence: "if 1 → 2"}),
		"an unknown one": rs(amber("a rule not known yet: 3 atoms demoted", "token stream"), reviewdoc.Reason{Signal: "another, not demoted"}),
		"careless":       rs(amber(reviewdoc.SignalUntracked, "the index does not hold größe-文.go")),
	}
	for name, reasons := range cases {
		for _, width := range []float32{1280, 320} {
			t.Run(name+"/"+strconv.Itoa(int(width)), func(t *testing.T) {
				r := newR77(t, nil)
				r.write("größe-文.txt", "one\n")
				r.reload()
				r.w.setFocus(r.s.h, paneRight)
				r.s.size.X = width
				r.showDoc(func(d *reviewdoc.Doc) {
					it := *d.Items[0]
					it.Reasons = reasons
					it.Tags = []string{reviewdoc.TagDocs, reviewdoc.TagTest}
					it.Decls = []string{"func größe", "type 文"}
					it.Header.Note = "a note of the change set"
					it.Unmarkable = "the file could not be read, so its content is unknown"
					it.State = reviewdoc.Unmarkable
					at := time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)
					it.Lapsed = []reviewdoc.Mark{{Title: "größe-文.txt", At: at}, {Title: "größe-文.txt", At: at.Add(time.Minute)}} // R115: was a second mark with Unread
					it.Excerpts = slices.Clone(it.Excerpts)
					it.Excerpts[0].Detail = "a fact"
					old := d.Items[0]
					d.Items = slices.Clone(d.Items)
					d.Items[0] = &it
					for i, row := range d.Rows {
						if ir, ok := row.(*reviewdoc.ItemRow); ok && ir.Item == old {
							d.Rows[i] = &reviewdoc.ItemRow{Item: &it}
						}
					}
				})
				if err := r.w.ReviewComposite().Doc.Covered(); err != nil {
					t.Fatalf("the plain view is not proved: %v", err)
				}
				it := r.w.rv.shown.Items[0]
				am, one, rows, buttons := itemView(r.w)
				if len(one) > 1 {
					t.Errorf("%d reasons: %q", len(one), one)
				}
				for _, x := range it.Reasons {
					if x.Lane == reviewdoc.Decisions && !slices.Contains(am, x.Plain()) {
						t.Errorf("suspicion %q is folded away: %q", x.Signal, am)
					}
				}
				for _, l := range slices.Concat(am, one) {
					if len(l) > 34 || neverByDefault.MatchString(l) {
						t.Errorf("not plain and short: %q", l)
					}
				}
				for _, l := range rows {
					if neverByDefault.MatchString(l) {
						t.Errorf("in the default view: %q", l)
					}
					if len([]rune(l)) > 140 {
						t.Errorf("a note of %d runes: %q", len([]rune(l)), l)
					}
				}
				for _, want := range []string{"tags: ", "note: ", "cannot be marked: ", "changed since tick ", ", a fact"} { // the detail in plain words (no raw form)
					if !strings.Contains(strings.Join(rows, "\n"), want) {
						t.Errorf("no %q by default: %q", want, rows)
					}
				}
				for _, act := range []string{reviewcomp.ActMarkTag + reviewdoc.TagDocs, reviewcomp.ActMarkTag + reviewdoc.TagTest} {
					if !slices.Contains(buttons, act) {
						t.Errorf("no %q button by default", act)
					}
				}
				r.toggle() // (R115: the rows a mark required are no longer counted)
				if err := r.w.ReviewComposite().Doc.Covered(); err != nil {
					t.Fatalf("after More not proved: %v", err)
				}
				am2, one2, full, _ := itemView(r.w)
				if !slices.Equal(am, am2) || !slices.Equal(one, one2) {
					t.Errorf("More changed the head: %q %q, was %q %q", am2, one2, am, one)
				}
				for _, l := range it.Lines() {
					if l.Kind == reviewdoc.LineReason && !slices.Contains(full, strings.TrimSpace(l.Text)) {
						t.Errorf("not behind More: %q", l.Text)
					}
				}
				for _, l := range rows {
					if !slices.Contains(full, l) {
						t.Errorf("More lost %q", l)
					}
				}
			})
		}
	}
}

// A mark is of what is shown by default, whichever view it is made in.
func TestR77MarkBeforeAndAfterMore(t *testing.T) {
	for _, when := range []string{"default", "after More, unpainted", "seen in More, then Less"} {
		t.Run(when, func(t *testing.T) {
			r := threeItems(t, -1) // every default row painted
			want := reviewdoc.Reviewed
			switch when {
			case "after More, unpainted":
				r.w.codeAction(r.s.h, 0, reviewcomp.ActClaim)
				r.s.size.Y = 300 // the why lines of the last item are out of view
				r.s.frame()
			case "seen in More, then Less":
				r.w.codeAction(r.s.h, 0, reviewcomp.ActClaim)
				r.frames()
				r.w.codeAction(r.s.h, 0, reviewcomp.ActClaim)
				r.frames()
			}
			c := r.content(2) // (R115: the unseen-rows premise is gone)
			head, _ := r.w.ReviewComposite().Head(c)
			r.w.codeAction(r.s.h, head, reviewcomp.ActMark)
			if it, _ := r.w.rv.shown.Item(c); it.State != want {
				t.Fatalf("marked %v", it.State)
			}
		})
	}
}

// A reload and an agent's edit with More open keep every reason there.
func TestR77ReloadAndAgentEditWithMoreOpen(t *testing.T) {
	r := threeItems(t, -1)
	r.w.codeAction(r.s.h, 0, reviewcomp.ActClaim)
	r.frames()
	rewriteSample(t, r.w, "// Center", "// Centre")
	r.reload()
	r.s.settle()
	all := heads(r.w)
	if err := r.w.ReviewComposite().Doc.Covered(); err != nil || !r.w.rv.long {
		t.Fatalf("long %v: %v", r.w.rv.long, err)
	}
	for _, it := range r.w.rv.shown.Items {
		for _, l := range it.Lines() {
			if l.Kind == reviewdoc.LineReason && !slices.Contains(all, strings.TrimSpace(l.Text)) {
				t.Errorf("not behind More: %q", l.Text)
			}
		}
	}
}

// A failed reload and a changed tree have a line in the pane as long as
// they hold, wherever it is scrolled, at every size.
func TestR77FailuresHoldInThePane(t *testing.T) {
	for _, items := range []int{0, 5} {
		for _, long := range []bool{false, true} {
			for _, width := range []float32{320, 800, 1280} {
				for _, size := range []float32{14, 18} {
					for _, kind := range []string{"not reloaded", "changed since", "both"} {
						name := strings.Join([]string{strconv.Itoa(items), strconv.FormatBool(long), strconv.Itoa(int(width)), strconv.Itoa(int(size)), kind}, "/")
						t.Run(name, func(t *testing.T) {
							r := newR77(t, nil)
							if items > 0 {
								r.change(items)
								r.reload()
								r.w.codeAction(r.s.h, 0, reviewcomp.ActDismiss)
								r.s.settle()
							}
							th := r.w.Theme()
							th.Code.Size, th.Interface.Size = size, 0
							r.w.SetTheme(th)
							r.s.size.X, r.s.size.Y = width, 500
							r.w.setFocus(r.s.h, paneRight)
							r.s.settle()
							if long {
								r.w.codeAction(r.s.h, 0, reviewcomp.ActClaim)
								r.s.frame()
							}
							var want []string
							if kind != "changed since" {
								r.w.mu.Lock()
								r.w.rvRes = &rvResult{err: errors.New("the disk is gone")}
								r.w.mu.Unlock()
								r.s.frame()
								r.s.settle()
								want = append(want, "not reloaded")
							}
							if kind != "not reloaded" {
								r.write("late.txt", "late\n")
								r.w.lookAtTree()
								r.s.until("the look", func() bool { return r.w.rv.moved != "" })
								r.s.frame()
								want = append(want, "changed since")
							}
							snap := r.w.ReviewComposite()
							r.w.ReviewList().ScrollToItem(snap.Item(snap.Len() - 1).ID)
							r.w.msgAt = time.Now().Add(-msgFor - time.Hour)
							r.s.frame()
							var c inkCanvas
							c.frame(r.s)
							for _, w := range want {
								amber := false
								for _, run := range c.runs {
									amber = amber || strings.Contains(run.text, w) && run.col == r.w.th.NeedsYou
								}
								if !amber {
									t.Errorf("no amber %q in the pane", w)
								}
							}
							if lines, _ := above(r.w); slices.Contains(lines, "No changes yet.") {
								t.Errorf("No changes yet. over %v", want)
							}
							if long {
								all := strings.Join(heads(r.w), "\n")
								if !strings.Contains(all, "WITHDRAWN") || strings.Contains(all, "No changes against") {
									t.Errorf("More claims over %v:\n%s", want, all)
								}
							}
							if len(r.w.laneSegs()) != 0 {
								t.Errorf("lanes stand in the sentence's place")
							}
							if r.w.ReviewComposite().Doc.Covered() != nil {
								t.Errorf("not proved: %v", r.w.ReviewComposite().Doc.Covered())
							}
						})
					}
				}
			}
		}
	}
}

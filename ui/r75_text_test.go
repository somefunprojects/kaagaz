package ui

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/wire"
)

// R75, R81: no text of a review says proved or complete, failed or not;
// a failed check is said in its one line.

var saysProof = regexp.MustCompile(`(?i)\b(proved|provably|complete|verified)\b`)

func claimsProof(line string) bool { return saysProof.MatchString(line) }

func (r *proofRig) dtText() string {
	r.t.Helper()
	ctl := NewControl(r.w, wire.NewHub(nil))
	done := make(chan error, 1)
	var text string
	go func() {
		v, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		text = v.Text
		done <- err
	}()
	r.s.until("dt review text", func() bool {
		select {
		case err := <-done:
			if err != nil {
				r.t.Fatal(err)
			}
			return true
		default:
			return false
		}
	})
	return text
}

// readers is every reader of the claim: the pane as text, the header, the
// strip and key line and whatever else a frame paints, and every row of the
// list, painted or not.
func (r *proofRig) readers(when string) {
	r.t.Helper()
	text := r.dtText()
	if strings.Count(text, claim.NotCovered+"\n") != 1 {
		r.t.Errorf("%s: the text does not say, once, that the check failed:\n%s", when, text)
	}
	all := strings.Split(text, "\n")
	cov, _ := r.w.Coverage()
	all = append(all, cov)
	snap := r.w.ReviewComposite()
	for i := range snap.Len() {
		if h := snap.Item(i).Head; h != nil {
			all = append(all, headWords(h))
		}
	}
	r.s.c.keep = true
	r.s.frame()
	all = append(all, strings.Join(r.s.c.texts, " "))
	for _, l := range all {
		if claimsProof(l) {
			d := l
			at := saysProof.FindStringIndex(d)
			r.t.Errorf("%s: says it is proved: %q", when, d[max(0, at[0]-120):min(len(d), at[1]+60)])
		}
	}
	if err := r.w.rv.linesMatch(); err != "" {
		r.t.Errorf("%s: %s", when, err)
	}
}

// linesMatch says where the text's lines are no longer at their offsets.
func (rv *reviewPane) linesMatch() string {
	for i, l := range rv.lines {
		if l.Line.Text == "" {
			continue
		}
		if l.Start+len(l.Line.Text) > len(rv.text) || rv.text[l.Start:l.Start+len(l.Line.Text)] != l.Line.Text {
			return "line " + l.Line.Text + " is not at its offset"
		}
		if i+1 < len(rv.lines) && rv.lines[i+1].Start < l.Start {
			return "the lines are out of order"
		}
	}
	return ""
}

func (r *proofRig) toggleLong() {
	r.w.codeAction(r.s.h, 0, reviewcomp.ActClaim)
	r.frames()
}

func TestR75EveryReaderOfAFailedDocument(t *testing.T) {
	sources := []struct {
		name      string
		src       changeset.Source
		keep      string // in the long form; the short says keepShort (editor speak, 2026-12-01)
		keepShort string
	}{
		{"repository", changeset.SourceRepository, "base: commit", "base "}, // "commit=" in the long form
		{"none", 0, "no source stated", "base "},
	}
	for _, src := range sources {
		for _, kind := range []int32{faultDoc, faultBoth} {
			for _, long := range []bool{false, true} {
				name := src.name + "/" + faultNames[kind] + "/short"
				if long {
					name = src.name + "/" + faultNames[kind] + "/long"
				}
				t.Run(name, func(t *testing.T) {
					r := newProofRig(t)
					if long {
						r.toggleLong()
					}
					// every document built has the source
					sess := r.w.rv.sess
					setSource := func() {
						for _, row := range sess.Doc().Rows {
							if b, ok := row.(*reviewdoc.BaseRow); ok {
								b.Base.Source = src.src
							}
						}
					}
					check := func(when string) {
						t.Helper()
						setSource()
						r.w.rv.code.doc = nil
						r.w.refreshReview()
						r.frames()
						r.readers(when)
						if txt := r.w.ReviewText(); !strings.Contains(txt, src.keep) && !strings.Contains(txt, src.keepShort) {
							t.Errorf("%s: the base's source is not named (%q)", when, src.keep)
						}
					}
					r.mark(0)
					r.loadWith(kind)
					check("reload")
					r.w.setFocus(r.s.h, paneRight)
					r.w.Run(r.s.h, CmdFoldReviewed)
					check("fold")
					r.w.Run(r.s.h, CmdFoldReviewed)
					check("folded again")
					r.w.rv.moved = "changed"
					check("withdrawn (R61)")
					if !strings.Contains(r.w.ReviewText(), claim.Withdrawn) {
						t.Error("WITHDRAWN is lost (R61)")
					}
					r.w.rv.moved = ""
					r.toggleLong()
					check("the other form")
					r.toggleLong()
					for _, x := range []float32{360, 640, 2400} {
						r.s.size.X = x
						check("at another width")
					}
				})
			}
		}
	}
}

func TestR75AFailedDocumentFromTheFirstLoadAndByAMark(t *testing.T) {
	for _, kind := range []int32{faultDoc, faultBoth} {
		for _, long := range []bool{false, true} {
			name := faultNames[kind] + "/short"
			if long {
				name = faultNames[kind] + "/long"
			}
			t.Run(name+"/first load", func(t *testing.T) {
				r := newProofRig(t)
				load := r.w.rv.load
				if err := r.l.Close(); err != nil {
					t.Fatal(err)
				}
				l, err := OpenLoop(r.o)
				if err != nil {
					t.Fatal(err)
				}
				r.l, r.w = l, l.W
				r.w.rv.long = long
				r.f.kind.Store(kind)
				r.f.install(t, r.w, load)
				r.s = newSurface(t, l.W)
				r.s.until("the first load", func() bool { return r.w.rv.shown != nil && !r.w.Busy() })
				r.readers("first load")
			})
			t.Run(name+"/mark", func(t *testing.T) {
				r := newProofRig(t)
				if long {
					r.toggleLong()
				}
				r.f.kind.Store(kind)
				r.pressMark(0)
				// no frame yet
				for _, l := range strings.Split(r.w.ReviewText(), "\n") {
					if claimsProof(l) {
						t.Errorf("before the frame: %q", l)
					}
				}
				r.readers("after the mark")
			})
		}
	}
}

// A build that passes again takes the warning away and brings the claim's
// words back (R23, R25, R81).
func TestR75HealingBringsTheClaimBack(t *testing.T) {
	for _, long := range []bool{false, true} {
		for _, kind := range []int32{faultDoc, faultBoth} {
			r := newProofRig(t)
			if long {
				r.toggleLong()
			}
			norm := func() string {
				var keep []string
				for _, l := range strings.Split(r.w.ReviewText(), "\n") {
					if strings.HasPrefix(l, "base ") || strings.HasPrefix(l, "base: ") { // short, long
						keep = append(keep, l)
					}
				}
				return strings.Join(keep, "\n")
			}
			was := norm()
			if !strings.Contains(was, "session start") && !strings.Contains(was, "commit=") {
				t.Fatalf("premise: no claim: %q", was)
			}
			r.loadWith(kind)
			r.painted(true, "failed")
			r.loadWith(faultNone)
			r.painted(false, "healed")
			if got := norm(); got != was {
				t.Errorf("healed:\n%s\nwant\n%s", got, was)
			}
		}
	}
}

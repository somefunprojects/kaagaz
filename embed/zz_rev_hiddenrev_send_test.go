package embed

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
)

// Front's ruling (2026-11-26): a draft is never refused because of the
// editor's loading state. Send loads the draft's file itself, with no tab
// open on it and the review never shown, and delivers. Before the hidden
// review stopped loading, it held every changed file open and these sends
// went; now nothing else holds the file.

// One Editor: a draft on a file, the file's tab closed, the review never

// shown. Send delivers it, on its line.

func TestZZRevHiddenrevDraftWithTabClosedSends(t *testing.T) {
	root, head := h11Repo(t)
	p := ev12New(t, root, head, "")
	p.comment12(ev12File, 10, "on a tab I close")
	p.settle()
	if p.ed.State().Drafts != 1 {
		t.Fatalf("drafts %d, want 1", p.ed.State().Drafts)
	}
	if err := p.ed.Run(CmdTabClose); err != nil {
		t.Fatal(err)
	}
	p.settle()
	if st := p.ed.State(); st.Path == ev12Path {
		t.Fatalf("the draft's tab is still the file shown: %+v", st)
	}
	p.send()
	p.wantOne(ev12At(ev12File, 10, "on a tab I close"))
}

// Two Editors over one Book (h11's close/sleep hand-over): b inherits a's

// draft on a file b has no tab of, and b's review is not shown. Send delivers

// it (h11 opened the file first to dodge this; the ruling says it must not

// need to).

func TestZZRevHiddenrevInheritedDraftNoTabSends(t *testing.T) {
	for _, how := range []string{"close", "sleep"} {
		t.Run(how, func(t *testing.T) {
			deadbWatchdog(t, 60*time.Second, "inherited draft send after "+how)
			root, head := h11Repo(t)
			book := h11DiskBook(t, root)
			keep := ev12With(func(o *Options) { o.Book = book })
			a := ev12New(t, root, head, "", keep)
			a.comment12(ev12File, 10, "a draft a leaves")
			switch how {
			case "close":
				a.ed.Close()
			case "sleep":
				if err := a.ed.Sleep(); err != nil {
					t.Fatal(err)
				}
			}
			b := ev12New(t, root, head, "", keep)
			b.state("b has a's draft", func(st State) bool { return st.Drafts == 1 })
			b.send()
			b.state("b's batch handed over", func(st State) bool {
				return st.Batches == 1 && st.Last.Delivery == comments.HandedOver
			})
			b.wantOne(ev12At(ev12File, 10, "a draft a leaves"))
		})
	}
}

// A comment on a removed line (its place is the review's base text, attached

// to the Book only when the review builds its composite: attachBases) left

// as a draft by a; b's review is never shown. Send delivers it, on its

// removed line, with its quote.

package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// fab2Rig is a review of n modified text files, every item ticked by the
// section's box, and one file past the 64-file cap and one inside it.
func fab2Rig(t *testing.T, n int) (r *fabRig, past, inside string, sec reviewdoc.Section) {
	t.Helper()
	files := map[string]string{"n.txt": "one\n"}
	for i := 0; i < n; i++ {
		files[fmt.Sprintf("f%02d.txt", i)] = fmt.Sprintf("one %d\ntwo\nthree\n", i)
	}
	r = fabNew(t, "feat", files)
	for i := 0; i < n; i++ {
		r.write(fmt.Sprintf("f%02d.txt", i), fmt.Sprintf("one %d\nTWO\nthree\n", i))
	}
	r.open("n.txt")
	w := r.l.W
	snap := w.rv.code.src.Current()
	var pastIt *reviewdoc.Item
	for _, it := range w.rv.shown.Items {
		if snap.IsPastCap(it.Content) {
			pastIt = it
		} else if inside == "" {
			inside = it.NewPath
		}
	}
	if pastIt == nil || inside == "" {
		t.Fatalf("premise: %d files gave no file past the cap, or none inside it", n)
	}
	past, sec = pastIt.NewPath, pastIt.Section()
	ff3PressSectionBox(t, w, r.s, sec)
	r.s.settle()
	if got := r.cov(); !strings.Contains(got, fmt.Sprintf("%d reviewed · 0 open", n)) || sectionBoxOf(t, w, sec) != view.MarkDone {
		t.Fatalf("premise: the section's box did not tick every item: %q box=%v", got, sectionBoxOf(t, w, sec))
	}
	return r, past, inside, sec
}

func (r *fabRig) fab2State(p string, sec reviewdoc.Section) string {
	w := r.l.W
	ticked := false
	for _, it := range r.items(p) {
		ticked = ticked || w.reviewedNow(it)
	}
	return fmt.Sprintf("header %q, section box ticked=%v, %s ticked=%v, strip %q", r.cov(), sectionBoxOf(r.t, w, sec) == view.MarkDone, p, ticked, w.Message())
}

// Lead 1 of the handoff, as a finding for the front to rule on (R61 allows
// the review not to reload itself; R115 says a tick lapses when the text
// changes, and Done is never said over a change not shown).
//
// The person: opens the review of an 80-file change, ticks the Code
// section's box ("80 reviewed · 0 open"), and keeps reading in the editor.
// An agent still at work writes one of the 16 files past the 64-file cap
// again. Inside the cap the same write is brought in by the file's watch
// (measured here: 2.2 s, the tick lapses, "79 reviewed · 1 open · 1 lapsed").
// Past the cap there is no live document and so no watch: nothing changes on
// the screen, for as long as he stays in the editor and no file inside the
// cap or open in a tab changes.
//
// What corrects it (each run in this test, in this order, after the wait):
//   - the keyboard returning to the editor, or to the review's pane (R61's
//     look): the header gains "changed since loaded: <key> reloads" and the
//     strip names the file; the item and the section's box stay ticked;
//   - the reload key: the tick lapses, "79 reviewed · 1 open · 1 lapsed".
//
// Not in this test, run as a probe: a host's FileChanged for that path
// (Workspace.CheckDisk) reloads the review at once and the tick lapses; a
// write to any file with a live document reloads it too, and that load
// brings the past-cap write in with it.
func TestZZFabTicks2PastCapAgentWriteKeepsTickAndDone(t *testing.T) {
	r, past, _, sec := fab2Rig(t, 80)
	defer r.close()
	w := r.l.W
	done := "80 reviewed · 0 open"

	r.write(past, "agent wrote again\n")
	// frames for 4 s: twice what the same write takes to arrive inside the cap
	for start := time.Now(); time.Since(start) < 4*time.Second; {
		r.s.frame()
		time.Sleep(10 * time.Millisecond)
	}
	r.s.settle()
	ticked := func() bool {
		for _, it := range r.items(past) {
			if w.reviewedNow(it) {
				return true
			}
		}
		return false
	}
	if ticked() && r.cov() == done {
		t.Errorf("4 s after an agent wrote %s again (a ticked file past the cap), nothing says so: %s", past, r.fab2State(past, sec))
	}

	// the keyboard leaves the editor and comes back (R61's fifth moment)
	w.Event(r.s.h, port.FocusEvent{Focused: false})
	r.s.frame()
	w.Event(r.s.h, port.FocusEvent{Focused: true})
	r.s.settle()
	t.Logf("after the keyboard came back: %s", r.fab2State(past, sec))
	if !strings.Contains(r.cov(), "changed since loaded") {
		t.Errorf("the look at the keyboard's return did not withdraw the claim: %s", r.fab2State(past, sec))
	}

	// the reload key
	r.reload()
	t.Logf("after the reload key: %s", r.fab2State(past, sec))
	if ticked() || sectionBoxOf(t, w, sec) == view.MarkDone || r.cov() == done {
		t.Errorf("the reload key did not lapse the tick: %s", r.fab2State(past, sec))
	}
}

// The same inside the cap, in a three-file review: only a write to a file
// the review holds live brings a reload. An agent that deletes a ticked
// file, moves it, or adds a new file, and writes nothing else, changes
// nothing on the screen: "2 reviewed · 0 open" stands, the deleted or moved
// file's item stays ticked, the new file has no row. Each subtest then runs
// the two correctors as above (the keyboard's return says "changed since
// loaded" and keeps the ticks; the reload key brings the change in).
//
// A host's FileChanged (Workspace.CheckDisk) brings in the delete, and the
// move when told the old name (run as a probe, TestZZFabProbeCheckDiskForms).
// Told of the new file, or of a move's new name, it does nothing: a path
// neither open nor in the review is ignored (ui/hooks.go CheckDisk), so the
// review reads done over a file the host reported (new_file_host_told). The
// same for a tracked file that had no change when the review loaded and so
// has no row yet (other_file_host_told): the agent's first write to it,
// reported by the host, is ignored.
func TestZZFabTicks2DeleteMoveOrNewFileKeepsDone(t *testing.T) {
	for _, how := range []string{"rm", "git_mv", "new_file", "new_file_host_told", "other_file_host_told"} {
		t.Run(how, func(t *testing.T) {
			r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "n2.txt": "two\n", "d.txt": "d1\nd2\nd3\n", "k.txt": "k1\nk2\n"})
			r.write("d.txt", "d1\nD2\nd3\n")
			r.write("k.txt", "k1\nK2\n")
			r.open("n.txt")
			defer r.close()
			w := r.l.W
			if n := r.tickAll(); n != 2 || r.cov() != "2 reviewed · 0 open" {
				t.Fatalf("premise: ticked %d, header %q", n, r.cov())
			}
			switch how {
			case "rm":
				if err := os.Remove(filepath.Join(r.root, "d.txt")); err != nil {
					t.Fatal(err)
				}
			case "git_mv":
				r.git("mv", "d.txt", "moved.txt")
			case "new_file":
				r.write("brandnew.txt", "new\n")
			case "new_file_host_told":
				// the host says so (embed's Editor.FileChanged is this call):
				// a path neither open nor in the review is ignored
				r.write("brandnew.txt", "new\n")
				w.CheckDisk("brandnew.txt")
			case "other_file_host_told":
				// a tracked file that had no change when the review loaded
				r.write("n2.txt", "two, by the agent\n")
				w.CheckDisk("n2.txt")
			}
			for start := time.Now(); time.Since(start) < 4*time.Second; {
				r.s.frame()
				time.Sleep(10 * time.Millisecond)
			}
			r.s.settle()
			state := func() string {
				ticked := false
				for _, it := range r.items("d.txt") {
					ticked = ticked || w.reviewedNow(it)
				}
				return fmt.Sprintf("header %q, d.txt ticked=%v, rows for brandnew.txt=%d moved.txt=%d n2.txt=%d, strip %q", r.cov(), ticked, len(r.items("brandnew.txt")), len(r.items("moved.txt")), len(r.items("n2.txt")), w.Message())
			}
			if r.cov() == "2 reviewed · 0 open" {
				t.Errorf("4 s after the agent's %s, nothing says so and the review reads done: %s; against the disk: %v", how, state(), r.oracle())
			}
			// what a script reading the review as text is told meanwhile
			for _, ln := range strings.Split(w.ReviewText(), "\n") {
				if strings.Contains(ln, "reviewed") || strings.Contains(ln, "nothing to review") || strings.Contains(ln, "changed since") {
					t.Logf("review text, before any look: %q", ln)
				}
			}
			w.Event(r.s.h, port.FocusEvent{Focused: false})
			r.s.frame()
			w.Event(r.s.h, port.FocusEvent{Focused: true})
			r.s.settle()
			t.Logf("after the keyboard came back: %s", state())
			if !strings.Contains(r.cov(), "changed since loaded") {
				t.Errorf("the look at the keyboard's return did not withdraw the claim: %s", state())
			}
			r.reload()
			t.Logf("after the reload key: %s", state())
			if bad := r.oracle(); len(bad) > 0 || r.cov() == "2 reviewed · 0 open" {
				t.Errorf("the reload key did not bring the change in: %s %v", state(), bad)
			}
		})
	}
}

// The same in the Generated section, which the review hides until the
// person shows it (defaultHidden): a hidden section's files are not held
// live, so nothing watches them. KNOWN-LIMITS has the hidden section's
// drift as a known bug ("a changed or unsaved item there is not seen as
// changed", of a tab's edits); it does not say that an agent's later write
// to a hidden file, with no tab, brings no reload at all.
//
// The person: reviews a change of one text file and one generated Go file,
// ticks the text file, and ticks the Generated section's box without
// showing it ("2 reviewed · 0 open · 1 file hidden"). The agent then
// regenerates the file.
func TestZZFabTicks2HiddenGeneratedWriteKeepsDone(t *testing.T) {
	gen := func(v string) string {
		return "// Code generated by gen. DO NOT EDIT.\n\npackage a\n\nconst V = \"" + v + "\"\n"
	}
	r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "k.txt": "k1\nk2\n", "zz_gen.go": gen("v0")})
	r.write("k.txt", "k1\nK2\n")
	r.write("zz_gen.go", gen("v1"))
	r.open("n.txt")
	defer r.close()
	w := r.l.W
	its := r.items("zz_gen.go")
	if len(its) != 1 || its[0].Section() != reviewdoc.SectionGenerated || !w.rv.hide.Has(reviewdoc.SectionGenerated) {
		t.Fatalf("premise: zz_gen.go is not one item of a hidden Generated section: %s", r.summary())
	}
	r.s.frame()
	w.markItem(r.items("k.txt")[0])
	r.s.settle()
	ff3PressSectionBox(t, w, r.s, reviewdoc.SectionGenerated)
	r.s.settle()
	done := r.cov()
	if !strings.HasPrefix(done, "2 reviewed · 0 open") {
		t.Fatalf("premise: header %q, strip %q", done, w.Message())
	}
	t.Logf("ticked: header %q, strip %q", done, w.Message())

	r.write("zz_gen.go", gen("v2"))
	for start := time.Now(); time.Since(start) < 4*time.Second; {
		r.s.frame()
		time.Sleep(10 * time.Millisecond)
	}
	r.s.settle()
	ticked := func() bool {
		for _, it := range r.items("zz_gen.go") {
			if w.reviewedNow(it) {
				return true
			}
		}
		return false
	}
	if ticked() && r.cov() == done {
		t.Errorf("4 s after the agent regenerated zz_gen.go (ticked, in the hidden Generated section), nothing says so: header %q, zz_gen.go ticked=%v, strip %q", r.cov(), ticked(), w.Message())
	}
	r.reload()
	t.Logf("after the reload key: header %q, zz_gen.go ticked=%v", r.cov(), ticked())
	if ticked() {
		t.Errorf("the reload key did not lapse the tick: header %q", r.cov())
	}
}

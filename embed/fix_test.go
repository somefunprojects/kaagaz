package embed

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// Every open file's unsaved edits are visible, and Close saves them.
func TestUnsavedCoversEveryFileAndCloseSavesThem(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// kept\n")
	r.open("b.go", Lines{})
	s := r.state("b.go shown, a.go dirty", func(s State) bool { return s.Path == "b.go" && s.Dirty && s.Unsaved == 1 })
	if got := r.ed.Unsaved(); !slices.Equal(got, []string{"a.go"}) {
		t.Fatalf("Unsaved %v (state %+v)", got, s)
	}
	rep := r.saveAllClose() // R95: SaveAll, then Close
	data, _ := os.ReadFile(filepath.Join(r.ed.root, "a.go"))
	if !strings.Contains(string(data), "// kept") {
		t.Fatalf("SaveAll+Close did not save a.go: %q", data)
	}
	if len(rep.unsaved) != 0 || rep.err != nil {
		t.Fatalf("after Close: Unsaved %v, Err %v", rep.unsaved, rep.err)
	}
}

// Turn moves a Queued batch through its turn.
func TestTurnReportsProgress(t *testing.T) {
	for _, c := range []struct {
		end  Turn
		want comments.DeliveryState
	}{{TurnDone, comments.Done}, {TurnFailed, comments.Failed}, {TurnLost, comments.Uncertain}} {
		r := newRig(t, Options{Root: localRoot(t)})
		r.h.answer = func(int, Batch) (Reach, error) { return Queued, nil }
		r.open("a.go", Lines{})
		r.comment("a.go", Lines{4, 4}, "why")
		r.ed.Send()
		s := r.state("queued", func(s State) bool { return s.Last.Delivery == comments.Queued })
		r.ed.Turn(s.Last.ID, TurnStarted, "")
		r.state("delivered", func(s State) bool { return s.Last.Delivery == comments.Delivered })
		r.ed.Turn(s.Last.ID, c.end, "the agent said so")
		r.state(string(c.want), func(s State) bool { return s.Last.Delivery == c.want })
		r.ed.Ready() // the turn already ended: nothing more happens to it
		time.Sleep(100 * time.Millisecond)
		if got := r.ed.State().Last.Delivery; got != c.want {
			t.Fatalf("after Ready: %s, want %s", got, c.want)
		}
	}
}

// Paths under Root are taken in every spelling of it.
func TestPathsInAnySpellingOfRoot(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	os.MkdirAll(filepath.Join(real, "sub"), 0o755)
	os.WriteFile(filepath.Join(real, "sub", "a.go"), []byte(sample), 0o644)
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	sublink := filepath.Join(base, "sublink")
	os.Symlink(filepath.Join(real, "sub"), sublink)
	r := newRig(t, Options{Root: link})
	for _, p := range []string{
		filepath.Join(link, "sub", "a.go"),
		filepath.Join(r.ed.root, "sub", "a.go"),
		filepath.Join(sublink, "a.go"),
		filepath.Join(sublink, "new.go"), // not there yet
		"sub/a.go",
	} {
		got, err := r.ed.rel(p)
		if err != nil || !strings.HasPrefix(got, "sub/") {
			t.Errorf("rel(%s) = %q, %v", p, got, err)
		}
	}
	for _, p := range []string{base, filepath.Join(base, "other.go"), "../x.go", link} {
		if got, err := r.ed.rel(p); err == nil {
			t.Errorf("rel(%s) = %q: outside the workspace taken", p, got)
		}
	}
}

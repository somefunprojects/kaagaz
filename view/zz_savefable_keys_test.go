package view

// Independent save review (R42 ladder step 2). Finding 2.

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// sfAllLines is a plain process that rewrites every line of the file, whole,
// again and again (a formatter, a search-and-replace), each time by a
// rename, so no half-written file is ever there.
const sfAllLines = `BEGIN {
	for (v = 1; v <= n; v++) {
		out = f ".agent"
		printf "" > out
		for (i = 0; i < N; i++) printf "%s%03d\n", (v % 2 ? "bbbbbbbb" : "aaaaaaaa"), i > out
		close(out)
		system("mv " out " " f)
	}
}`

// A keystroke that loses the race to a merge is dropped.
//
// The editor brings itself to the buffer's head (Editor.Exec: sync), then
// builds the edit and applies it at that revision (Editor.commit, not
// head-only). A merge of a change on disk that commits between the two is
// an agent's edit the keystroke is rebased over; where the agent's edit
// covers the caret the keystroke conflicts and commit drops it: "your edit
// met a change made at the same moment; nothing was applied". The merge
// retries when the person is first (applyExact); the keystroke does not
// retry when the agent is first, so this race the agent wins (R39: "the
// person's buffer wins every race").
//
// Loss: the one keystroke (or paste, or input-method commit) in flight,
// with a message in the strip. Statistical: the window is the few
// microseconds between sync and Apply, so the test types until it happens,
// up to SAVEFABLE_KEYS_S seconds (default 20).
func TestZZSavefableKeystrokeRacingAMergeIsDropped(t *testing.T) {
	sfSettle(t, 0, 2*time.Second)
	const N = 200
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	var b strings.Builder
	for i := range N {
		fmt.Fprintf(&b, "aaaaaaaa%03d\n", i)
	}
	writeAside(t, path, b.String())
	x := newHarnessDoc(t, func(o buffer.Options) *Document {
		d, err := OpenDocument(context.Background(), filestore.Local{Poll: time.Millisecond}, path, o)
		if err != nil {
			t.Fatal(err)
		}
		return d
	})
	d := x.doc
	defer d.Close()
	cmd := exec.Command("awk", "-v", "n=100000000", "-v", "N="+strconv.Itoa(N), "-v", "f="+path, sfAllLines)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid // ours: killed below, by this PID
	defer func() {
		if proc, err := os.FindProcess(pid); err == nil {
			proc.Kill()
		}
		cmd.Wait()
	}()
	r := rand.New(rand.NewSource(1))
	typed, merges, last := 0, 0, d.MergeNote()
	for end := time.Now().Add(time.Duration(sfEnv("SAVEFABLE_KEYS_S", 20)) * time.Second); time.Now().Before(end); {
		x.ed.sync()
		text := x.ed.text
		line := r.Intn(text.LineCount() - 1)
		x.setSel(0, selection.Caret(text.LineStart(line)+4))
		typed++
		res := x.doArgs("edit.insert", Args{Text: "K"})
		if msg := x.ed.Message(); res != Done || msg != "" {
			t.Fatalf("keystroke %d (after about %d merges) was not applied: result %v, the strip says %q", typed, merges, res, msg)
		}
		// take it back, so that the line is the file's again and the next
		// change on disk is brought in there
		x.do("edit.undo")
		if n := d.MergeNote(); n != last {
			last = n
			merges++
		}
		time.Sleep(time.Duration(r.Intn(300)) * time.Microsecond)
	}
	t.Logf("%d keystrokes, about %d merges: none refused", typed, merges)
}

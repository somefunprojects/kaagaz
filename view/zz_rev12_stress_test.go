package view

// Review 12 (cheap round, R42 ladder) of save-fix11: typed text under a
// plain process that rewrites every line of the file again and again.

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

// Every token the person types (an insert at a caret, or typed over a
// selection inside a line the agent rewrites) is in the buffer at the end.
// Nothing is saved, so no agent write can legitimately remove it.
func TestZZRev12TypedTokensSurviveABlindRewriter(t *testing.T) {
	seeds := sfEnv("REV12_SEEDS", 3)
	for seed := 1; seed <= seeds; seed++ {
		t.Run(strconv.Itoa(seed), func(t *testing.T) { rev12Tokens(t, int64(seed)) })
	}
}

func rev12Tokens(t *testing.T, seed int64) {
	sfSettle(t, 0, 2*time.Second)
	const N = 120
	path := filepath.Join(t.TempDir(), "f.txt")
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
	pid := cmd.Process.Pid
	defer func() {
		if p, err := os.FindProcess(pid); err == nil {
			p.Kill()
		}
		cmd.Wait()
	}()
	r := rand.New(rand.NewSource(seed))
	var tokens []string
	refused := 0
	for end := time.Now().Add(time.Duration(sfEnv("REV12_S", 4)) * time.Second); time.Now().Before(end); {
		x.ed.sync()
		text := x.ed.text
		line := r.Intn(text.LineCount() - 1)
		ls := text.LineStart(line)
		tok := fmt.Sprintf("<%d.%d>", seed, len(tokens))
		le := text.LineEnd(line)
		if c := text.Slice(ls, le).String(); r.Intn(2) == 0 && len(c) > 2 && (c[0] == 'a' || c[0] == 'b') && (c[1] == 'a' || c[1] == 'b') {
			x.setSel(0, selection.Range{Anchor: ls, Head: ls + 2}) // over the agent's text only
		} else {
			x.setSel(0, selection.Caret(le)) // at the end: never inside an earlier token
		}
		res := x.doArgs("edit.insert", Args{Text: tok})
		if msg := x.ed.Message(); res != Done || msg != "" {
			refused++
			t.Errorf("token %s refused: %v %q", tok, res, msg)
			continue
		}
		tokens = append(tokens, tok)
		time.Sleep(time.Duration(r.Intn(400)) * time.Microsecond)
	}
	p, _ := os.FindProcess(pid)
	p.Kill()
	cmd.Wait()
	time.Sleep(100 * time.Millisecond)
	d.WaitSave()
	got := r39Text(d)
	lost := 0
	for _, tok := range tokens {
		if !strings.Contains(got, tok) {
			lost++
			if lost < 5 {
				t.Errorf("typed %s is not in the buffer", tok)
			}
		}
	}
	t.Logf("seed %d: %d tokens, %d lost, %d refused", seed, len(tokens), lost, refused)
}

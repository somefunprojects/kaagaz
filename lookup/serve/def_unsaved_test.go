package serve

// TestZZCalibDefIndexHitInUnsavedFile and what it needs, from 29d9eba
// (lookup/serve/zz_calib_definition_test.go), unchanged but for SetDef's
// argument (R68: it takes a ui.DefRequest, as Editor gives it) and the last
// assertion (R74: the answer is refused; still no wrong name is selected).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

type calibWin struct {
	t    *testing.T
	l    *ui.Loop
	sf   *textsurface.Surface
	top  string
	text map[string]string
}

func calibWindow(t *testing.T, sub, open string, files map[string]string) *calibWin {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, s := range files {
		p := filepath.Join(top, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	font := port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}
	root := filepath.Join(top, sub)
	l, err := ui.OpenLoop(ui.LoopOptions{Root: root, StateDir: t.TempDir(), Open: filepath.Join(root, open), Font: font, ManualAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	c := &calibWin{t: t, l: l, top: top, text: files}
	c.sf = textsurface.New(l.W, textsurface.Options{Cols: 120, Rows: 20, CellW: 8, CellH: 21})
	c.sf.Frame(time.Now())
	return c
}

func (c *calibWin) caret(off int) {
	c.l.W.FileEditor().SelectRange(c.sf, off, off)
	c.sf.Frame(time.Now())
}

// define presses cmd-B with the caret at off and returns the strip's line.
func (c *calibWin) define(off int) string {
	c.t.Helper()
	c.caret(off)
	k, _ := ui.ParseKey("F12")
	c.sf.Send(k)
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		c.sf.Frame(time.Now())
		if m := c.l.W.Message(); !strings.HasPrefix(m, "finding the definition") && !strings.HasPrefix(m, "opening ") && m != "" {
			return m
		}
	}
	c.t.Fatalf("no answer: %q", c.l.W.Message())
	return ""
}

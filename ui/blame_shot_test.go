package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// TestBlameShot renders a file tab with the faint git blame line offscreen
// (no window) when KGZ_BLAME_SHOT names the PNG path to write.
func TestBlameShot(t *testing.T) {
	out := os.Getenv("KGZ_BLAME_SHOT")
	if out == "" {
		t.Skip("KGZ_BLAME_SHOT not set")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitBlameExec(t, dir, nil, "init", "-q", "-b", "main")
	gitBlameExec(t, dir, nil, "config", "user.name", "A. Author")
	gitBlameExec(t, dir, nil, "config", "user.email", "a@example.com")

	src := `package gate

import "time"

// Retry runs fn until it succeeds or the budget runs out.
func Retry(attempts int, fn func() error) error {
	var err error
	for i := range attempts {
		if err = fn(); err == nil {
			return nil
		}
		time.Sleep(time.Duration(i+1) * 10 * time.Millisecond)
	}
	return err
}
`
	if err := os.WriteFile(filepath.Join(dir, "retry.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	threeDaysAgo := now.Add(-3 * 24 * time.Hour).Format(time.RFC3339)
	gitBlameExec(t, dir, nil, "add", "retry.go")
	gitBlameExec(t, dir, []string{
		"GIT_AUTHOR_NAME=A. Author",
		"GIT_AUTHOR_DATE=" + threeDaysAgo,
		"GIT_COMMITTER_DATE=" + threeDaysAgo,
	}, "commit", "-q", "-m", "fix the gate's retry")

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	w, err := New(Config{
		Root: dir, Base: "HEAD", Store: filestore.Local{Poll: time.Hour},
		Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: agent,
		Layout: LayoutFile, SolidCaret: true,
	}, "retry.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 960, Height: 420, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()

	// Put caret on line 8 (`if err = fn(); err == nil {`) and also make an unsaved edit below so change marks show too.
	snap := w.cur.doc.Buf.Snapshot()
	end := snap.Text().Len()
	cs, err := change.New(end, change.Replace{Start: end, End: end, Text: "\n// local note\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.cur.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	o.Frame(now)
	snap = w.cur.doc.Buf.Snapshot()
	pos := snap.Text().LineStart(8) + 2
	w.FileEditor().SelectRange(nopHost{}, pos, pos)
	o.Frame(now)
	rested := now.Add(blameRest + 100*time.Millisecond)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		o.Frame(rested)
		if !w.Busy() && w.blame.text != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if w.blame.text == "" {
		t.Fatalf("blame text never populated")
	}
	for range 5 {
		o.Frame(rested)
	}
	img, _, err := o.Render()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

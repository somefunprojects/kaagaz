package ui

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// A folded file's PNG (offscreen, no window), when KGZ_FOLDFILE_SHOTS
// names a folder: a review of three files, the middle one of 40 changed
// functions folded to its head row between the two open ones.
func TestFoldFileShots(t *testing.T) {
	dir := os.Getenv("KGZ_FOLDFILE_SHOTS")
	if dir == "" {
		t.Skip("KGZ_FOLDFILE_SHOTS not set")
	}
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		cmd := testgit.Command(repo, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	write := func(name, text string) {
		p := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	funcs := func(n, v int) string {
		var b strings.Builder
		b.WriteString("package store\n\n")
		for i := range n {
			fmt.Fprintf(&b, "func Get%d() int {\n\treturn %d\n}\n\n", i, v)
		}
		return b.String()
	}
	write("api/handler.go", "package api\n\nfunc Handle() string {\n\treturn \"one\"\n}\n")
	write("store/store.go", funcs(40, 1))
	write("web/page.go", "package web\n\nfunc Title() string {\n\treturn \"old\"\n}\n")
	git("add", ".")
	git("commit", "-qm", "one")
	head, err := testgit.Command(repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	write("api/handler.go", "package api\n\nfunc Handle() string {\n\treturn \"two\"\n}\n")
	write("store/store.go", funcs(40, 2))
	write("web/page.go", "package web\n\nfunc Title() string {\n\treturn \"new\"\n}\n")
	w := emptyWorkspace(t, nil, func(c *Config) {
		c.Root, c.Store = repo, filestore.Local{Poll: 300 * time.Millisecond}
		c.Base, c.BaseRef = strings.TrimSpace(string(head)), "HEAD"
	})
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 900, Height: 640, Scale: 2, SystemFonts: true})
	if err != nil {
		t.Skip("no offscreen surface:", err)
	}
	defer o.Release()
	pump := func(until func() bool) {
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			o.Frame(time.Now())
			if until() {
				break
			}
		}
		for range 5 {
			o.Frame(time.Now())
		}
	}
	h := nopHost{}
	w.Run(h, CmdReviewPane)
	laidOut := func() bool {
		cov, _ := w.Coverage()
		return w.reviewShown() && w.rv.shown != nil && len(w.rv.shown.Items) >= 40 && !w.codeBuilding() &&
			!strings.Contains(cov, "laying out") && !strings.Contains(strings.Join(w.ReviewList().Dump(), "\n"), "loading")
	}
	pump(laidOut)
	var fh view.ItemID
	snap := w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		if x := snap.Item(i); x.Head != nil && x.Head.Kind == view.HeadFile && snap.ItemOf(x.ID).Header.Title == "store/store.go" {
			fh = x.ID
		}
	}
	w.codeAction(h, fh, reviewcomp.ActFoldFile)
	pump(laidOut)
	w.ReviewList().ScrollToItem(w.ReviewComposite().ItemHeads()[0])
	pump(laidOut)
	img, _, err := o.Render()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "foldfile-folded-among-open.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

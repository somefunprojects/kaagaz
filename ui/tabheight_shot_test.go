package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/giosurface"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Tab strip + top review headings PNG (offscreen, no window), when
// KGZ_TABHEIGHT_SHOT names an output PNG path.
func TestTabHeightShot(t *testing.T) {
	out := os.Getenv("KGZ_TABHEIGHT_SHOT")
	if out == "" {
		t.Skip("KGZ_TABHEIGHT_SHOT not set")
	}
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		cmd := testgit.Command(repo, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, b)
		}
	}
	git("init", "-q")
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("diff.go", "package diff\n\n// Sum is the total of xs.\nfunc Sum(xs []int) int {\n\tt := 0\n\tfor i := 0; i < len(xs); i++ {\n\t\tt += xs[i]\n\t}\n\treturn t\n}\n\n"+
		"// Max is the larger of a and b.\nfunc Max(a, b int) int {\n\tif a > b {\n\t\treturn a\n\t}\n\treturn b\n}\n")
	write("util.go", "package diff\n\nfunc Helper() int { return 1 }\n")
	git("add", ".")
	git("commit", "-qm", "one")
	head, err := testgit.Command(repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	write("diff.go", "package diff\n\n// Sum is the total of xs.\nfunc Sum(xs []int) int {\n\tt := 0\n\tfor _, x := range xs {\n\t\tt += x\n\t}\n\treturn t\n}\n\n"+
		"// Max is the larger of a and b.\nfunc Max(a, b int) int {\n\treturn max(a, b)\n}\n")
	write("util.go", "package diff\n\nfunc Helper() int { return 2 }\n")
	w := emptyWorkspace(t, nil, func(c *Config) {
		c.Root, c.Store, c.Layout = repo, filestore.Local{Poll: 300 * time.Millisecond}, LayoutFile
		c.Base, c.BaseRef = strings.TrimSpace(string(head)), "HEAD"
	})
	o, err := giosurface.NewOffscreen(w, giosurface.OffscreenOptions{Width: 900, Height: 480, Scale: 2, SystemFonts: true})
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
	o.Frame(time.Now())
	h := nopHost{}
	if err := w.Open(h, "diff.go", nil); err != nil {
		t.Fatal(err)
	}
	pump(func() bool { return len(w.strip()) == 1 })
	if err := w.Open(h, "util.go", nil); err != nil {
		t.Fatal(err)
	}
	pump(func() bool { return len(w.strip()) == 2 })
	w.Run(h, CmdReviewPane)
	pump(func() bool {
		cov, _ := w.Coverage()
		return w.reviewShown() && w.rv.shown != nil && len(w.rv.shown.Items) >= 2 && !w.codeBuilding() &&
			!strings.Contains(cov, "laying out") && !strings.Contains(strings.Join(w.ReviewList().Dump(), "\n"), "loading")
	})
	if sl := w.lay.strips[w.kside]; sl.tabs.Dy() <= 0 || len(sl.tabsOf) < 3 {
		t.Fatalf("expected tab strip with 3 tabs, got rect=%v tabs=%d", sl.tabs, len(sl.tabsOf))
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

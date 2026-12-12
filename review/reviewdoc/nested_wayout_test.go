package reviewdoc

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

// The way out the header names ("N not examined: nested repository; ignore
// or remove", R117 nested fallback): with the nested repository ignored, by
// .gitignore or by .git/info/exclude, it is no row, nothing is not examined,
// and the review is done once the other items are ticked.
func TestNestedWayOutIgnoreReachesDone(t *testing.T) {
	for _, tc := range []struct{ name, file, rule string }{
		{".gitignore", ".gitignore", "nested/\n"},
		{"info/exclude", ".git/info/exclude", "nested/\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, base := zzHidRepo(t, map[string]string{"a.go": "package a\n"}, nil)
			zzHidGit(t, dir, "init", "-q", "nested")
			zzHidWrite(t, dir, "nested/n.txt", "n\n")
			zzHidWrite(t, dir, "a.go", "package a\n\nvar X = 1\n")
			zzHidWrite(t, dir, tc.file, tc.rule)
			s, err := Open(NewMemStore(), build(t, gounits.Split(zzNestLoad(t, dir, base))), Options{})
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range s.Doc().Items {
				if strings.HasPrefix(it.NewPath, "nested/") {
					t.Errorf("ignored nested repository is a row: %q (%s)", it.NewPath, it.Unmarkable)
				}
			}
			zzNestMarkAll(t, s)
			if p := s.Doc().Progress(); p.NotExamined != 0 || !p.Done() {
				t.Errorf("Progress %s (done %v): want nothing not examined and the review done", p, p.Done())
			}
		})
	}
}

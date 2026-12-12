package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// Ignored paths are one line, and cost nothing (R104), in the window: a
// 10,000-file ignored folder and loose ignored files give no item and one
// line at the end of the review text; a reload counts again; an ignored
// file opened, edited and saved in the editor is an ordinary file there and
// still not in the review.

var ignoredLineRE = regexp.MustCompile(`ignored paths? (is|are) not shown`)

func ignoredLines(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if ignoredLineRE.MatchString(l) {
			out = append(out, l)
		}
	}
	return out
}

func TestIgnoredOneLineInTheWindow(t *testing.T) {
	r := newR77(t, func(r *r77Rig) {
		r.write(".gitignore", "zzbuild/\n*.zzlog\n")
		for i := range 10000 {
			r.write(fmt.Sprintf("zzbuild/d%02d/o%05d.o", i%50, i), "obj\n")
		}
		for _, p := range []string{"a.zzlog", "sub/b.zzlog", "sub/c.zzlog"} {
			r.write(p, "log\n")
		}
		r.change(1)
	})
	r.reload()
	text := r.w.ReviewText()
	if strings.Contains(text, "zzbuild/d") || strings.Contains(text, "o00001.o") || strings.Contains(text, "b.zzlog") {
		t.Errorf("the review text lists ignored files:\n%.2000s", text)
	}
	for _, it := range r.w.ReviewItems() {
		if strings.Contains(it.Path, "zzbuild") || strings.HasSuffix(it.Path, ".zzlog") {
			t.Errorf("an item for the ignored %s", it.Path)
		}
	}
	lines := ignoredLines(text)
	if len(lines) != 1 || !strings.Contains(lines[0], "4 ignored paths are not shown") ||
		!strings.Contains(lines[0], "zzbuild/ (folder)") || !strings.Contains(lines[0], "3 other files") ||
		!strings.Contains(lines[0], "(ignored folders not counted)") || !regexp.MustCompile(`as of \d\d:\d\d`).MatchString(lines[0]) {
		t.Fatalf("want one ignored line naming zzbuild/ and 3 other files, as of a time; got %q", lines)
	}
	if n := len(strings.Split(text, "\n")); n > 200 {
		t.Errorf("the review text has %d lines for one real change", n)
	}

	// a reload counts again: one more loose file, and 2,000 more files in
	// the folder (counted as the folder: the count of paths does not move
	// for them, and the line says folders are not counted)
	r.write("d.zzlog", "log\n")
	for i := range 2000 {
		r.write(fmt.Sprintf("zzbuild/more/m%04d.o", i), "obj\n")
	}
	if l := ignoredLines(r.w.ReviewText()); len(l) != 1 || !strings.Contains(l[0], "4 ignored paths") {
		t.Fatalf("the line changed before a load: %q", l)
	}
	r.reload()
	if l := ignoredLines(r.w.ReviewText()); len(l) != 1 || !strings.Contains(l[0], "5 ignored paths are not shown") || !strings.Contains(l[0], "4 other files") {
		t.Fatalf("after the reload: %q", l)
	}

	// an ignored file opened, edited and saved in the editor is an ordinary
	// file there, and still not in the review
	if err := r.w.Open(r.s.h, "a.zzlog", nil); err != nil {
		t.Fatal(err)
	}
	r.s.settle()
	r.s.typeText("edited ")
	r.s.key("cmd-S")
	r.s.until("the save", func() bool { return !r.w.Document().Modified() && !r.w.Busy() })
	if b, _ := os.ReadFile(filepath.Join(r.o.Root, "a.zzlog")); !strings.Contains(string(b), "edited") {
		t.Fatalf("the ignored file was not saved: %q", b)
	}
	r.s.key("cmd-Z")
	r.s.key("cmd-Z") // R94: show, then undo
	if strings.Contains(r.w.Document().Buf.Snapshot().Text().String(), "edited") {
		t.Errorf("undo did not work in an ignored file")
	}
	// a comment on the ignored file, as on any file
	d := &Driver{W: r.w, H: r.s.h}
	addComment(t, r.s, d, "log", "why is this logged")
	if n := len(r.w.commentsBy("why is this logged")); n != 1 {
		t.Errorf("the comment on the ignored file: %d", n)
	}
	r.reload()
	for _, it := range r.w.ReviewItems() {
		if strings.HasSuffix(it.Path, ".zzlog") {
			t.Errorf("the edited ignored file is an item: %+v", it)
		}
	}
	if l := ignoredLines(r.w.ReviewText()); len(l) != 1 {
		t.Errorf("after editing an ignored file: %q", l)
	}
}

// TestIgnoredLineOpensToItsGroups: behind More the row is its one line;
// opened, it lists its groups, one line each, and builds no item.
func TestIgnoredLineOpensToItsGroups(t *testing.T) {
	row := &reviewdoc.IgnoredRow{Count: 3, Groups: reviewdoc.IgnoredGroups(nil)}
	if got := reviewcomp.ShownLines(row, true); len(got) != 1 {
		t.Fatalf("behind More: %q", got)
	}
	row = &reviewdoc.IgnoredRow{Count: 6}
	for i := range 6 {
		row.Groups = append(row.Groups, claim.IgnoredGroup{Name: fmt.Sprintf("g%d/", i), Whole: true})
	}
	closed, open := reviewcomp.ShownLines(row, true), reviewcomp.ShownLines(row, false)
	if len(closed) != 1 || !strings.Contains(closed[0], "and 2 more") {
		t.Errorf("closed: %q", closed)
	}
	if len(open) != 7 || open[6] != "g5/ (folder)" {
		t.Errorf("opened: %q", open)
	}
}

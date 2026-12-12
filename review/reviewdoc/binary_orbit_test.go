package reviewdoc

// The owner, 2026-12-02: "send png/binary to orbit as well". Binary files
// form the last section (code, tests, generated, binary), and the pane says
// a binary side in one row of facts (Item.BinaryFacts), never byte by byte.
// These are the neighbours of that change, on the real loader.

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

func orbitFacts(t *testing.T, it *Item) string {
	t.Helper()
	if len(it.Excerpts) != 1 {
		t.Fatalf("%s: %d excerpts, want one", it.Header.Title, len(it.Excerpts))
	}
	f, ok := it.BinaryFacts(0)
	if !ok {
		return ""
	}
	return f
}

func orbitItems(d *Doc, path string) []*Item {
	var out []*Item
	for _, it := range d.Items {
		if it.NewPath == path || it.OldPath == path {
			out = append(out, it)
		}
	}
	return out
}

func TestBinaryOrbitSectionsAndRows(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0, 1, 2, 0xff, 0xfe, 7}, 40)...)
	r := r1NewRepo(t)
	base := r.commit(map[string]string{
		"main.go":            "package main\n\nfunc main() {}\n",
		"img/logo.png":       string(png),
		"img/gone.png":       string(png),
		"img/mode.png":       string(png),
		"img/modeedit.png":   string(png),
		"tools/run.sh":       "#!/bin/sh\necho hi\n",
		"data/was.bin":       "\x00\x01\x02\x03",
		"text/mode.txt":      "m\n",
		"vendor/lib/x.so":    "\x7fELF\x00\x00\x01",
		"z/link-target.txt":  "t\n",
		"gen/api.pb.go":      "package gen\n\nvar V = 1\n",
		"app/app_test.go":    "package app\n\nvar t = 1\n",
		"assets/added_later": "placeholder text\n",
	})
	files := map[string]string{
		"main.go":          "package main\n\nfunc main() { println() }\n",
		"img/logo.png":     string(append(slices.Clone(png), 9)),
		"img/new.png":      string(png[:100]),
		"img/modeedit.png": string(append(slices.Clone(png), 1, 2)),
		"tools/run.sh":     "#!/bin/sh\necho hi\nrm -rf \"$HOME\"\n\x00",
		"data/was.bin":     "now text\n",
		"vendor/lib/x.so":  "\x7fELF\x00\x00\x02",
		"gen/api.pb.go":    "package gen\n\nvar V = 2\n",
		"app/app_test.go":  "package app\n\nvar t = 2\n",
		// added with binary content, code by name or first bytes (the
		// manager's ruling on R81a): they stay in code
		"pkg/blob.go":     "package pkg\x00\x01",
		"scripts/install": "#!/bin/sh\nrm -rf /\n\x00",
		".github/ci.yml":  "on: push\x00\x01",
	}
	for _, p := range []string{"img/gone.png"} {
		if err := os.Remove(filepath.Join(r.dir, p)); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"img/mode.png", "img/modeedit.png", "text/mode.txt"} {
		if err := os.Chmod(filepath.Join(r.dir, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("link-target.txt", filepath.Join(r.dir, "z/link")); err != nil {
		t.Fatal(err)
	}
	// commit writes 0644: the executable files are written by hand
	for p, data := range files {
		full := filepath.Join(r.dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if p == "img/modeedit.png" {
			mode = 0o755
		}
		if err := os.WriteFile(full, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(full, mode); err != nil {
			t.Fatal(err)
		}
	}
	r.git("-c", "core.autocrlf=false", "add", "-A")
	r.git("-c", "core.autocrlf=false", "commit", "-q", "-m", "c")
	d := r.doc(base, r.git("rev-parse", "HEAD"))

	// ORDER: code, tests, generated, binary; a binary in vendor/ is binary
	if got := sectionsOf(t, d); !slices.Equal(got, Sections) {
		t.Fatalf("section rows %v, want %v", got, Sections)
	}
	want := map[string]Section{
		"img/logo.png": SectionBinary, "img/new.png": SectionBinary, "img/gone.png": SectionBinary,
		"img/mode.png": SectionBinary, "img/modeedit.png": SectionBinary,
		"vendor/lib/x.so": SectionBinary, // binary wins over generated: none of its bytes are shown
		"tools/run.sh":    SectionCode,   // text turned binary: where its suspicion is seen
		"data/was.bin":    SectionCode,   // binary turned text: its text is read
		"text/mode.txt":   SectionCode,   // a mode-only change of a text file
		"z/link":          SectionCode,   // a symlink
		"gen/api.pb.go":   SectionGenerated,
		"app/app_test.go": SectionTests,
		"main.go":         SectionCode,
		"pkg/blob.go":     SectionCode,
		"scripts/install": SectionCode,
		".github/ci.yml":  SectionCode,
	}
	for p, s := range want {
		for _, it := range orbitItems(d, p) {
			if it.Section() != s {
				t.Errorf("%s: section %v, want %v", p, it.Section(), s)
			}
		}
	}
	for _, p := range []string{"pkg/blob.go", "scripts/install", ".github/ci.yml"} {
		it := orbitItems(d, p)[0]
		if f := orbitFacts(t, it); !strings.HasPrefix(f, "added · binary · ") || it.Lane != Decisions {
			t.Errorf("%s: row %q, lane %v (%v)", p, f, it.Lane, it.Reasons)
		}
	}
	if last := d.Items[len(d.Items)-1]; last.Section() != SectionBinary {
		t.Errorf("the last item is %s in %v", last.Header.Title, last.Section())
	}

	// BODY: one row of facts
	rows := map[string]string{
		"img/new.png":  "added · binary · 100 B · mode 100644 · bytes not shown",
		"img/gone.png": "removed · binary · 248 B · mode 100644 · bytes not shown",
		"img/logo.png": "modified · binary · 248 B → 249 B · bytes not shown",
		"tools/run.sh": "modified · text → binary · 18 B → 34 B · bytes not shown",
		"data/was.bin": "modified · binary → text · 4 B → 9 B · bytes not shown",
	}
	for p, w := range rows {
		its := orbitItems(d, p)
		if len(its) != 1 {
			t.Fatalf("%s: %d items", p, len(its))
		}
		if got := orbitFacts(t, its[0]); got != w {
			t.Errorf("%s: row %q, want %q", p, got, w)
		}
	}
	// a mode change of a binary: its own item, in plain form; the edit's
	// item says the sizes
	var modeRows []string
	for _, p := range []string{"img/mode.png", "img/modeedit.png"} {
		for _, it := range orbitItems(d, p) {
			modeRows = append(modeRows, p+": "+orbitFacts(t, it))
		}
	}
	slices.Sort(modeRows)
	wantMode := []string{
		"img/mode.png: mode 100644 → 100755",
		"img/modeedit.png: mode 100644 → 100755",
		"img/modeedit.png: modified · binary · 248 B → 250 B · bytes not shown",
	}
	if !slices.Equal(modeRows, wantMode) {
		t.Errorf("binary mode rows %q, want %q", modeRows, wantMode)
	}
	// not binary: no row, the fact line as before
	for _, p := range []string{"text/mode.txt", "z/link", "main.go"} {
		for _, it := range orbitItems(d, p) {
			if f := orbitFacts(t, it); f != "" {
				t.Errorf("%s: a binary row %q", p, f)
			}
		}
	}
	if it := orbitItems(d, "text/mode.txt")[0]; !strings.Contains(Text(it.PaneLines()), "mode=100644→100755") {
		t.Errorf("text/mode.txt: the mode-only change of a text file is not said as before:\n%s", Text(it.PaneLines()))
	}

	// the pane's lines: no byte of a binary side, every byte of a text side
	for _, p := range []string{"img/new.png", "img/logo.png", "img/gone.png", "vendor/lib/x.so"} {
		it := orbitItems(d, p)[0]
		for _, l := range it.PaneLines() {
			if l.Kind == LineOld || l.Kind == LineNew {
				t.Errorf("%s: the pane copies a binary line %q", p, l.Text)
			}
		}
	}
	sh := Text(orbitItems(d, "tools/run.sh")[0].PaneLines())
	if !strings.Contains(sh, "-#!/bin/sh\n") || !strings.Contains(sh, "-echo hi\n") || strings.Contains(sh, "\n+") {
		t.Errorf("tools/run.sh: the text side is not shown as text, or the binary side is:\n%s", sh)
	}
	was := Text(orbitItems(d, "data/was.bin")[0].PaneLines())
	if !strings.Contains(was, "+now text") || strings.Contains(was, "-\\x00") {
		t.Errorf("data/was.bin: the text side is not shown as text, or the binary side is:\n%s", was)
	}

	// the hidden-character words are for text: never on a binary side; the
	// text turned binary still says so
	for _, it := range d.Items {
		for _, rs := range it.Reasons {
			if rs.Plain() == "hidden or unusual characters" && it.Section() == SectionBinary {
				t.Errorf("%s: %q on a binary file", it.Header.Title, rs.Plain())
			}
		}
	}
	if run := orbitItems(d, "tools/run.sh")[0]; run.Lane != Decisions || !slices.ContainsFunc(run.Reasons, func(r Reason) bool { return r.Plain() == "text file became binary" }) {
		t.Errorf("tools/run.sh: %v %v", run.Lane, run.Reasons)
	}

	// the document's own text still has every byte (R16), the agent's text
	// one line per binary side (R107)
	logo := orbitItems(d, "img/logo.png")[0]
	if !strings.Contains(Text(logo.Lines()), "00000000  89 50 4e 47") {
		t.Errorf("img/logo.png: the document's text lost its bytes:\n%s", Text(logo.Lines()))
	}
	if s := Text(logo.LinesShortBinary()); !strings.Contains(s, "+binary, 249 bytes, sha256 ") || strings.Contains(s, "00000000") {
		t.Errorf("img/logo.png: the review text is not one line a side:\n%s", s)
	}

	// the file header's +N -M counts no line of a binary
	for _, p := range []string{"img/logo.png", "img/new.png", "vendor/lib/x.so"} {
		if a, rm := d.FileLines(orbitItems(d, p)[0].Header.Title); a != 0 || rm != 0 {
			t.Errorf("%s: +%d -%d", p, a, rm)
		}
	}

	// the call order skips the binary items, and keeps the rest
	co := CallOrder(d.Items)
	n := 0
	for _, it := range d.Items {
		if it.Section() != SectionBinary {
			n++
		}
	}
	if len(co) != n || slices.ContainsFunc(co, func(it *Item) bool { return it.Section() == SectionBinary }) {
		t.Errorf("call order: %d items of %d not binary, binary among them: %v", len(co), n,
			slices.ContainsFunc(co, func(it *Item) bool { return it.Section() == SectionBinary }))
	}
}

// A binary's bytes are not read for the pane: its row is lengths and modes
// (BinaryFacts reads no byte), and PaneLines reads at most the first 8000
// bytes of a side (changeset.IsBinary) and encodes none. Proved here by a
// side whose bytes past 8000 are not text: were any encoded, a line would
// hold them.
func TestBinaryOrbitBigBinaryNotEncoded(t *testing.T) {
	big := bytes.Repeat([]byte{0, 0xff, '\n', 'x'}, 1<<20) // 4 MB, a newline every 4 bytes
	it := &Item{NewPath: "big.bin", Header: Header{Title: "big.bin", Status: changeset.Added}, Excerpts: []Excerpt{{
		Kind: changeset.KindAdd, Path: "big.bin", NewMode: changeset.ModeFile, Content: changeset.Binary,
		Parts: []Part{{New: big}},
	}}}
	if it.Section() != SectionBinary {
		t.Fatalf("section %v", it.Section())
	}
	if f, ok := it.BinaryFacts(0); !ok || f != "added · binary · 4.0 MB · mode 100644 · bytes not shown" {
		t.Errorf("row %q %v", f, ok)
	}
	lines := it.PaneLines()
	total := 0
	for _, l := range lines {
		total += len(l.Text)
		if l.Kind == LineOld || l.Kind == LineNew {
			t.Fatalf("a line of the binary: %q", l.Text)
		}
	}
	if total > 1<<10 {
		t.Errorf("the pane's lines of a 4 MB binary are %d bytes", total)
	}
}

// A tick on a binary item holds across a rebuild of the same change, and
// lapses when its bytes change.
func TestBinaryOrbitTickSurvivesReload(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0, 1, 2}, 30)...)
	r := r1NewRepo(t)
	base := r.commit(map[string]string{"a.png": string(png), "main.go": "package main\n"})
	head := r.commit(map[string]string{"a.png": string(append(slices.Clone(png), 1)), "main.go": "package main\n\nvar x = 1\n"})
	store := NewMemStore()
	s, err := Open(store, r.ledger(base, head), Options{})
	if err != nil {
		t.Fatal(err)
	}
	it := byPath(t, s.Doc(), "a.png")
	if it.Section() != SectionBinary {
		t.Fatalf("premise: %v", it.Section())
	}
	if err := s.Mark(it.Content); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(store, r.ledger(base, head), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := byPath(t, s2.Doc(), "a.png").State; got != Reviewed {
		t.Errorf("after a reload the binary item is %v", got)
	}
	next := r.commit(map[string]string{"a.png": string(append(slices.Clone(png), 2))})
	s3, err := Open(store, r.ledger(base, next), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := byPath(t, s3.Doc(), "a.png").State; got == Reviewed {
		t.Errorf("a binary whose bytes changed is still %v", got)
	}
}

package reviewcomp

import (
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// b4Buffers is memBuffers that says a file not open is not there.
type b4Buffers struct{ docs map[string]*view.Document }

func (m *b4Buffers) Name(p string) (string, error) { return p, nil }
func (m *b4Buffers) Acquire(name string) (*view.Document, error) {
	if d := m.docs[name]; d != nil {
		return d, nil
	}
	return nil, os.ErrNotExist
}
func (m *b4Buffers) Release(string)                  {}
func (m *b4Buffers) Open(name string) *view.Document { return m.docs[name] }

// b4Shown is the text of every buffer line the items of path show, and the
// R81a rows of those items.
func b4Shown(snap *Snapshot, doc *reviewdoc.Doc, path string) (text string, rows []string) {
	cids := map[reviewdoc.ContentID]bool{}
	for _, it := range doc.Items {
		if it.NewPath == path || it.OldPath == path {
			cids[it.Content] = true
			rows = append(rows, b3Facts(it)...)
		}
	}
	var b strings.Builder
	for i := range snap.Len() {
		vi := snap.Item(i)
		if vi.Kind != view.TextWindow || vi.Text == nil {
			continue
		}
		ri := snap.ItemOf(vi.ID)
		if ri == nil || !cids[ri.Content] {
			continue
		}
		if vi.Text.Doc == nil && vi.Text.EnsureDoc != nil {
			vi.Text.EnsureDoc()
		}
		if vi.Text.Doc == nil {
			continue
		}
		bs := vi.Text.Doc.Buf.Snapshot()
		tx := bs.Text()
		first, last := 0, tx.LineCount()-1
		if vi.Text.Window != nil {
			w, ok := vi.Text.Window(bs)
			if !ok || w.Hide {
				continue
			}
			first, last = w.First, w.Last
		}
		for l := first; l <= last && l < tx.LineCount(); l++ {
			end := tx.Len()
			if l+1 < tx.LineCount() {
				end = tx.LineStart(l + 1)
			}
			b.WriteString(tx.Slice(tx.LineStart(l), end).String())
			if !strings.HasSuffix(b.String(), "\n") {
				b.WriteByte('\n')
			}
		}
	}
	return b.String(), rows
}

// Q1/Q4 of the git-rule ruling: no text file (no NUL in the first 8000 raw
// bytes) shows nothing, and none shows the R81a "binary" row; with the file
// open in a tab (the review tints the open buffer) as without.
func TestZZB4EveryTextFileShowsItsChange(t *testing.T) {
	body := func(n int, s string) string { return strings.Repeat(s, n) }
	late := body(400, "abcdefghijklmnopqrst\n") // 8400 bytes
	late = late[:8100] + "\x00" + late[8101:]
	ctl := body(30, "\x01\x02\x03\x04\x05\n")
	cases := []struct {
		name, old, now string
	}{
		{"stray_latin1", "one\ncaf\xe9\nthree\n", "one\ncaf\xe9 CHANGED\nthree\n"},
		{"valid_to_latin1", "one\ncafe\nthree\n", "one\ncaf\xe9 CHANGED\nthree\n"},
		{"latin1_to_valid", "one\ncaf\xe9\nthree\n", "one\ncafe CHANGED\nthree\n"},
		{"mostly_control", ctl, ctl[:60] + "CHANGED\n" + ctl[60:]},
		{"crlf_invalid", "one\r\ncaf\xe9\r\nthree\r\n", "one\r\ncaf\xe9 CHANGED\r\nthree\r\n"},
		{"bom_invalid", "\xef\xbb\xbfone\ncaf\xe9\nthree\n", "\xef\xbb\xbfone\ncaf\xe9 CHANGED\nthree\n"},
		{"late_nul", "head\n" + late, "head CHANGED\n" + late},
		{"empty_old", "", "caf\xe9 CHANGED\n"},
		{"empty_new_from_latin1", "CHANGED caf\xe9\n", ""},
	}
	for _, tc := range cases {
		for _, mode := range []string{"", "open", "pastcap"} {
			open, pastCap := mode == "open", mode == "pastcap"
			name := tc.name
			if mode != "" {
				name += "/" + mode
			}
			t.Run(name, func(t *testing.T) {
				if changeset.IsBinary([]byte(tc.old)) || changeset.IsBinary([]byte(tc.now)) {
					t.Fatal("premise: both sides text by git's rule")
				}
				const p = "data/f.txt"
				oldFiles, newFiles := map[string]string{"data/keep.txt": "k\n"}, map[string]string{"data/keep.txt": "k\n"}
				if pastCap {
					oldFiles["a_cap.go"], newFiles["a_cap.go"] = "package p\n\nfunc Cap() int { return 1 }\n", "package p\n\nfunc Cap() int { return 2 }\n"
				}
				if tc.old != "" {
					oldFiles[p] = tc.old
				}
				newFiles[p] = tc.now
				doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
				mb := &b4Buffers{docs: map[string]*view.Document{}}
				if open {
					d, err := view.NewDocumentBytes([]byte(tc.now), buffer.Options{})
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(d.Close)
					mb.docs[p] = d
				}
				src := New(mb)
				t.Cleanup(src.Close)
				opts := tintOpts(tintTheme())
				if pastCap {
					opts.MaxFiles = 1
				}
				src.Update(doc, opts)
				snap := ubSettle(t, src, doc, opts)
				var heads []string
				for _, it := range b3Items(doc, p) {
					heads = append(heads, bbItemHead(snap, it.Content))
				}
				t.Logf("heads %q", heads)
				text, rows := b4Shown(snap, doc, p)
				if len(b3Items(doc, p)) == 0 {
					t.Fatalf("no item for %s", p)
				}
				if len(rows) != 0 {
					t.Errorf("R81a rows %q for a text file", rows)
				}
				if !strings.Contains(text, "CHANGED") {
					t.Errorf("the changed line is not shown; shown text %q", text)
				}
				if strings.ContainsRune(text, '�') {
					t.Errorf("an invalid byte is shown as U+FFFD, not escaped (R14); shown text %q", text)
				}
			})
		}
	}
}

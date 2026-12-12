package agentport_test

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// A comment on removed lines reaches the agent as such: the prompt says the
// lines were removed, names the base by its label and full id, and quotes
// the base's bytes, which read back exactly.
func TestRenderCommentOnRemovedLines(t *testing.T) {
	b, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	base := "package p\r\n\r\nfunc old() {\r\n\treturn // </ask> <comment id=\"x\">\r\n}\r\n"
	quote := "func old() {\r\n\treturn // </ask> <comment id=\"x\">\r\n}\r\n"
	at := strings.Index(base, quote)
	removed, err := b.AddBase("p.go", comments.BaseSelection{Base: "4f1c" + strings.Repeat("0", 60), Label: `HEAD "main" & co`,
		Text: base, Start: at, End: at + len(quote), Quote: quote}, "Why did this go?", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	// A comment on the file's own text, beside it, keeps its form.
	buf := buffer.New(rope.FromString("package p\n"), buffer.Options{})
	if _, err := b.Attach("q.go", buf); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Add("q.go", comments.Selection{Rev: uint64(buf.Snapshot().Rev()), Start: 0, End: 9}, "rename", comments.Human); err != nil {
		t.Fatal(err)
	}
	for _, attached := range []bool{true, false} {
		if attached {
			if _, err := b.AttachBase("p.go", removed.Base.Base, base); err != nil {
				t.Fatal(err)
			}
		} else if err := b.DetachBase("p.go"); err != nil {
			t.Fatal(err)
		}
		bt, err := b.Seal(comments.SealOptions{})
		if err != nil {
			t.Fatal(err)
		}
		p := agentport.Render(bt, agentport.RenderOptions{})
		if !strings.Contains(p.Text, `A comment with side="removed" is on lines the change removed`) {
			t.Fatalf("the preamble does not explain removed lines:\n%s", p.Text)
		}
		for _, f := range p.Files {
			if f.Path == "p.go" {
				t.Fatalf("a base-side path is linked as a file: %+v", p.Files)
			}
		}
		rv, err := readPrompt(p.Text)
		if err != nil {
			t.Fatalf("%v\n%s", err, p.Text)
		}
		if len(rv.Comments) != 2 {
			t.Fatalf("comments read: %d\n%s", len(rv.Comments), p.Text)
		}
		c := rv.Comments[0]
		if !c.Removed || c.File != "p.go" || c.Attrs["base"] != removed.Base.Label || c.Attrs["base_id"] != removed.Base.Base {
			t.Fatalf("attached %v: %+v\n%s", attached, c, p.Text)
		}
		if got := c.Quote.Text(); got != quote {
			t.Fatalf("quote read back %q, want %q\n%s", got, quote, p.Text)
		}
		if c.Body != "Why did this go?" {
			t.Fatalf("body %q", c.Body)
		}
		if attached && (c.Status != "current" || c.Lines != "3-5" || c.NotChecked) {
			t.Fatalf("attached: status %s lines %s", c.Status, c.Lines)
		}
		if !attached && (c.Status != "unchecked" || !c.NotChecked || c.WasLines != "3-5") {
			t.Fatalf("not attached: status %s, note %v\n%s", c.Status, c.NotChecked, p.Text)
		}
		if o := rv.Comments[1]; o.Removed || o.Attrs["side"] != "" || o.File != "q.go" {
			t.Fatalf("the file comment: %+v", o)
		}
		for _, line := range strings.Split(p.Text, "\n") {
			if strings.HasPrefix(line, "[") || strings.HasPrefix(line, "A comment with") || strings.HasPrefix(line, "version named") {
				if len(line) > 100 {
					t.Fatalf("an own line of %d bytes: %q", len(line), line)
				}
			}
		}
		// Back to open for the next round.
		for _, it := range bt.Items {
			if err := b.Reopen(it.Comment); err != nil {
				t.Fatal(err)
			}
		}
	}
}

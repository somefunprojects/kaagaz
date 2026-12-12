package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

// Review round 2 of "send never answers a standing question" (rv/sendnc-r2).

// sendnc2Files are ordinary files whose bytes are text (or, the last, a
// tab opened on bytes that are not text): each sends as before.
var sendnc2Files = []struct {
	name  string
	data  []byte
	quote string
	line  int
}{
	{"bom.txt", []byte("\xef\xbb\xbfalpha\nbeta\n"), "beta", 2},
	{"utf16.txt", []byte("\xff\xfea\x00l\x00p\x00h\x00a\x00\n\x00b\x00e\x00t\x00a\x00\n\x00"), "beta", 2},
	{"crlf.txt", []byte("alpha\r\nbeta\r\n"), "beta", 2},
	{"fffd.txt", []byte("alpha \xef\xbf\xbd\nbeta\n"), "beta", 2},
	{"nul.txt", []byte("\x00\x01alpha\x7f\nbeta\x00\n"), "beta", 2},
	{"bad.txt", []byte("alpha \xff\xfe\nbeta\n"), "beta", 2},
}

func sendnc2Write(t *testing.T, x *sendNC, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(x.root, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func sendnc2Open(t *testing.T, x *sendNC, name string) {
	t.Helper()
	if err := x.l.W.Open(x.s.h, name, nil); err != nil {
		t.Fatal(err)
	}
	x.s.settle()
	if x.l.W.DocumentOf(name) == nil {
		t.Fatalf("premise: %s not open", name)
	}
}

// Q1: a draft in an open tab on each kind of file is sent as current, the
// strip as before.
func TestZZSendnc2XOrdinaryBytesOpenTab(t *testing.T) {
	for _, f := range sendnc2Files {
		t.Run(f.name, func(t *testing.T) {
			x := newSendNC(t)
			sendnc2Write(t, x, f.name, f.data)
			sendnc2Open(t, x, f.name)
			x.comment(t, f.name, f.quote, "on it")
			x.l.W.Run(x.s.h, CmdSend)
			x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
			x.s.settle()
			if msg, want := x.l.W.Message(), "Sent batch 1 (1 comment(s)) to the terminal"; msg != want {
				t.Errorf("strip %q, want %q", msg, want)
			}
			if it := x.p.prompts()[0].Items; len(it) != 1 || it[0].Status != comments.Current || it[0].Anchor.Lines.First != f.line {
				t.Errorf("the agent got %+v, want one current item on line %d", it, f.line)
			}
		})
	}
}

// Q1 with the batch held (agent busy) and the tab closed before the
// hand-over: AtSend reads the file with no tab. A file opened on bytes that
// are not text sends as before (as a text file does).
func TestZZSendnc2XOrdinaryBytesHeldThenClosed(t *testing.T) {
	for _, f := range sendnc2Files {
		t.Run(f.name, func(t *testing.T) {
			x := newSendNC(t)
			sendnc2Write(t, x, f.name, f.data)
			sendnc2Open(t, x, f.name)
			x.comment(t, f.name, f.quote, "on it")
			x.p.busy = true
			x.l.W.Run(x.s.h, CmdSend)
			x.s.until("held", func() bool {
				bs := x.l.Book.Batches()
				return len(bs) == 1 && bs[0].Delivery == comments.Held
			})
			x.s.settle()
			if err := x.l.W.closeTabNow(x.s.h, x.l.W.tabs[f.name], true); err != nil {
				t.Fatal(err)
			}
			x.s.settle()
			x.p.ready()
			x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
			x.s.settle()
			if it := x.p.prompts()[0].Items; len(it) != 1 || it[0].Status == comments.ChangedSince {
				t.Errorf("%s, untouched on disk, went as %+v: the agent is told it changed", f.name, it)
			}
		})
	}
}

// Q2: drafts in two refused files (deleted; non-text) and one sendable:
// only a.txt's goes, both files are named, both drafts are kept.
func TestZZSendnc2XTwoRefusedFilesWithDrafts(t *testing.T) {
	x := newSendNC(t)
	bd := x.edit(t, "b.txt")
	cd := x.edit(t, "c.txt")
	x.comment(t, "a.txt", "alpha", "on a")
	inB := x.comment(t, "b.txt", "two", "on b")
	inC := x.comment(t, "c.txt", "four", "on c")
	if err := os.Remove(filepath.Join(x.root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	sendnc2Write(t, x, "c.txt", []byte("mine three\nfour\n\xff"))
	x.asked(t, bd, "deleted")
	x.asked(t, cd, "replaced with non-text content")

	x.l.W.Run(x.s.h, CmdSend)
	x.s.until("the hand-over", func() bool { return len(x.p.prompts()) == 1 })
	x.s.settle()

	x.gone(t, "b.txt")
	msg := x.l.W.Message()
	for _, want := range []string{"and 1 more", "b.txt not saved: deleted on disk", "c.txt not saved: replaced with non-text content", "sent batch 1 (1 comment(s))"} {
		if !strings.Contains(msg, want) {
			t.Errorf("strip %q lacks %q", msg, want)
		}
	}
	pr := x.p.prompts()[0]
	if len(pr.Items) != 1 || pr.Items[0].Path != "a.txt" {
		t.Errorf("the agent got %+v, want a.txt's only", pr.Items)
	}
	for _, s := range []string{pr.Text, pr.Compact} {
		if strings.Contains(s, "b.txt") || strings.Contains(s, "c.txt") {
			t.Errorf("the agent was told of a refused file: %q", s)
		}
	}
	for _, f := range pr.Files {
		if strings.Contains(f.Path, "b.txt") || strings.Contains(f.Path, "c.txt") {
			t.Errorf("the agent was handed a refused file: %+v", pr.Files)
		}
	}
	if !x.drafted(inB) || !x.drafted(inC) {
		t.Errorf("drafts kept: b %v, c %v", x.drafted(inB), x.drafted(inC))
	}
}

// Q2: an unmodified tab whose file is made non-text with the commented line
// intact. Nothing of the person's is unsaved; the comment's line still
// reads as written. What the agent is told must not be false.
func TestZZSendnc2XUnmodifiedTabFileTurnsNonText(t *testing.T) {
	x := newSendNC(t)
	inA := x.comment(t, "a.txt", "alpha", "on a")
	sendnc2Write(t, x, "a.txt", []byte("alpha\nbeta\n\xff"))
	ad := x.l.W.DocumentOf("a.txt")
	x.s.until("the change seen", func() bool { _, why := ad.Status(); return ad.Buf.Snapshot().BadBytes() || why != "" })
	x.s.settle()
	x.l.W.Run(x.s.h, CmdSend)
	x.s.settle()
	x.s.settle()
	msg := x.l.W.Message()
	t.Logf("strip %q, prompts %d, drafted %v, badbytes %v", msg, len(x.p.prompts()), x.drafted(inA), ad.Buf.Snapshot().BadBytes())
	if n := len(x.p.prompts()); n == 1 {
		if it := x.p.prompts()[0].Items; len(it) == 1 && it[0].Status == comments.Current {
			t.Logf("sent as current on a file now not text (tab took the file's bytes): %+v", it[0].Anchor)
		}
	}
	if strings.Contains(msg, "not saved") {
		t.Errorf("strip %q names a.txt not saved, yet nothing of the person's is unsaved", msg)
	}
}

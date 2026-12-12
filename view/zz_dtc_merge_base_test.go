package view

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Reviewer (save-entry-race review 2): merge's base pick decides on one
// snapshot and commits on another. When no revision is known to hold the
// file's text (the saved revision does not encode to seen's hash) and the
// buffer is not modified, merge takes the buffer's text as the base:
//
//	case !d.Modified():               // snapshot A, under d.mu
//		base = d.Buf.Snapshot()...    // snapshot B, no lock
//
// Typing takes no d.mu. A keystroke between A and B goes into the base:
// the three-way merge then reads the file's lack of it as the agent
// deleting it, and the keystroke is dropped, silently (no question, the
// tab clean). No seam sits there; the order is forced by holding d.mu
// while merge opens the new text (buffer.Open, slow on a large file) and
// typing once merge next waits on d.mu (inside Modified, after A).
//
// Premise forced: seen's hash is not the saved revision's encoding (the
// state the branch exists for; with filestore.Local no path to it was
// found, so this is rated SMALL).
func TestZZDtcMergeBaseNotModifiedTwoSnapshots(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	var b strings.Builder
	b.WriteString("one\n")
	long := strings.Repeat("x", 4096)
	for range 2000 {
		b.WriteString(long + "\n")
	}
	body := b.String()
	writeAside(t, p, body)
	s := &seStore{}
	d, err := OpenDocument(context.Background(), s, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	d.locked(func() { d.seen.Hash[0] ^= 1 }) // no revision known to hold the file's text
	if d.Modified() {
		t.Fatal("premise: the tab is modified")
	}
	writeAside(t, p, body+"agent\n") // an agent appends a line

	typed := make(chan string, 1)
	go func() {
		var msg string
		defer func() { typed <- msg }()
		if !waitStack("text/buffer.Open(", 10*time.Second, ").merge(") {
			msg = "premise: merge never opened the file's text"
			return
		}
		d.mu.Lock()
		unlocked := false
		defer func() {
			if !unlocked {
				d.mu.Unlock()
			}
		}()
		if !waitStack(").merge(", 10*time.Second, "sync.(*Mutex)") {
			msg = "premise: merge did not wait on d.mu after opening the text"
			return
		}
		cur := d.Buf.Snapshot()
		cs, err := change.New(cur.Text().Len(), change.Replace{Start: 0, End: 0, Text: "y"})
		if err == nil {
			_, err = d.Buf.Apply(buffer.Tx{Actor: Human, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew, HeadOnly: true})
		}
		if err != nil {
			msg = "typing: " + err.Error()
		}
		unlocked = true
		d.mu.Unlock()
	}()
	d.merge(context.Background(), Agent)
	if msg := <-typed; msg != "" {
		t.Fatal(msg)
	}
	// Fixed, the keystroke stays: brought in beside the agent's line, or
	// the change is asked about (no base known for edited text).
	if got := r39Text(d); !strings.HasPrefix(got, "yone\n") {
		st, why := d.Status()
		t.Fatalf(`the keystroke "y", typed while merge decided "not modified", was dropped by the merge (text starts %q; agent line in %v; modified %v; state %d %q)`, got[:8], strings.HasSuffix(got, "agent\n"), d.Modified(), st, why)
	}
}

// waitStack polls every goroutine's stack until one holds frame and also,
// or the time is up.
func waitStack(frame string, within time.Duration, also string) bool {
	buf := make([]byte, 1<<20)
	for end := time.Now().Add(within); time.Now().Before(end); {
		n := runtime.Stack(buf, true)
		for _, g := range strings.Split(string(buf[:n]), "\n\n") {
			if strings.Contains(g, frame) && strings.Contains(g, also) {
				return true
			}
		}
		time.Sleep(50 * time.Microsecond)
	}
	return false
}

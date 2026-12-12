package wire

import (
	"errors"
	"strings"
	"testing"
)

func TestHelloBaseLabelInformationalAndMismatch(t *testing.T) {
	wsEd := Workspace{ID: "ws-1", Worktree: "wt-1", Base: "abc123", BaseLabel: "merge base with main"}
	each(t, func(t *testing.T, tr transport) {
		fe, oe := wsEditor(wsEd)
		// First attach with empty Base accepts Base and receives BaseLabel.
		c, err := tr.pair(t, fe, oe, Options{Peer: "kgz", Workspace: Workspace{ID: "ws-1"}})
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Workspace(); got != wsEd {
			t.Fatalf("Client.Workspace() = %+v, want %+v", got, wsEd)
		}
		c.Close()

		// BaseLabel is informational only: a differing BaseLabel never triggers mismatch.
		c2, err := tr.pair(t, fe, oe, Options{
			Peer:      "host",
			Workspace: Workspace{ID: "ws-1", Worktree: "wt-1", Base: "abc123", BaseLabel: "different label"},
		})
		if err != nil {
			t.Fatalf("differing BaseLabel refused: %v", err)
		}
		if got := c2.Workspace().BaseLabel; got != "merge base with main" {
			t.Fatalf("BaseLabel = %q, want %q", got, "merge base with main")
		}
		c2.Close()

		// Unresolved editor (Base empty, BaseLabel "not resolved yet"):
		// accepted when host leaves Base empty, refused when host expects a Base.
		unres := Workspace{ID: "ws-1", Worktree: "wt-1", BaseLabel: "not resolved yet"}
		fu, ou := wsEditor(unres)
		c3, err := tr.pair(t, fu, ou, Options{Peer: "kgz", Workspace: Workspace{ID: "ws-1"}})
		if err != nil {
			t.Fatalf("empty host Base against unresolved editor: %v", err)
		}
		if got := c3.Workspace(); got.Base != "" || got.BaseLabel != "not resolved yet" {
			t.Fatalf("unresolved HELLO = %+v", got)
		}
		c3.Close()

		_, err = tr.pair(t, fu, ou, Options{Peer: "host", Workspace: Workspace{ID: "ws-1", Base: "abc123"}})
		if !errors.Is(err, ErrWorkspace) || !strings.Contains(err.Error(), "base manifest not stated by the editor") || !strings.Contains(err.Error(), "base_label=not resolved yet") {
			t.Fatalf("host expecting Base against unresolved editor: got %v", err)
		}
	})

	// Workspace.String escapes untrusted BaseLabel.
	dirty := Workspace{ID: "ws-1", BaseLabel: "lbl\x1b]0;evil\x07\u202e"}
	if s := dirty.String(); strings.ContainsAny(s, "\x1b\x07\u202e") || !strings.Contains(s, "base_label=") {
		t.Fatalf("Workspace.String() leaked control chars or omitted base_label: %+q", s)
	}
}

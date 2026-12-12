package embed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A send finds the untabbed file gone (or unreadable) and keeps the draft,
// saying why. The person puts the file back (fixes permissions) and sends
// again: the draft goes. The editor must not remember its own failed read
// and refuse the second send ("file not open") for its loading state.
func TestRev2HiddenRevResendAfterFileRestored(t *testing.T) {
	for _, how := range []string{"deleted then restored", "unreadable then fixed"} {
		t.Run(how, func(t *testing.T) {
			root := localRoot(t)
			r := newRig(t, Options{Root: root})
			r.open("a.go", Lines{})
			r.comment("b.go", Lines{From: 3, To: 3}, "about B")
			revHiddenCloseB(t, r)
			p := filepath.Join(root, "b.go")
			data, _ := os.ReadFile(p)
			if how == "deleted then restored" {
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Chmod(p, 0); err != nil {
					t.Fatal(err)
				}
				if _, err := os.ReadFile(p); err == nil {
					t.Skip("running as a user that reads mode 000 files")
				}
			}
			if err := r.ed.Run(CmdSend); err != nil {
				t.Fatal(err)
			}
			st := r.state("the refusal", func(s State) bool { return strings.Contains(s.Note, "not sent") })
			if st.Drafts != 1 {
				t.Fatalf("first send: note %q, drafts %d", st.Note, st.Drafts)
			}
			t.Logf("first send: %q", st.Note)
			if how == "deleted then restored" {
				if err := os.WriteFile(p, data, 0o644); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Chmod(p, 0o644); err != nil {
				t.Fatal(err)
			}
			r.settle()
			if err := r.ed.Run(CmdSend); err != nil {
				t.Fatal(err)
			}
			st = r.state("the second send's end", func(s State) bool {
				return s.Batches == 1 || strings.Contains(s.Note, "not sent") && !strings.Contains(s.Note, "deleted") && !strings.Contains(s.Note, "unreadable")
			})
			if st.Batches != 1 {
				t.Fatalf("the file is back, the second send refused: %q (drafts %d)", st.Note, st.Drafts)
			}
		})
	}
}

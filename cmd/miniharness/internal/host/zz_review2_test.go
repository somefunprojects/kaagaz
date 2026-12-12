package host

// Adversarial review 2 (d-rev2-embed) of the fix 80860ea.

import (
	"testing"
)

// With bracketed paste off the batch goes to the clipboard and the
// Terminal waits for the person to take it. But any enter counts as taken:
// the person runs "ls" before pasting, Taken fires, the host calls Ready,
// the editor hands over the next batch, and Clipboard overwrites batch 1,
// which was never pasted, while the Book records it handed over and taken.
// The person's own paste passes through UserInput, so the Terminal can
// tell a paste of the batch from an unrelated command.
func TestZZReview2UnrelatedEnterTakesClipboardBatch(t *testing.T) {
	term := &fakeTerm{}
	var clip []string
	h := &Terminal{Clipboard: func(s string) { clip = append(clip, s) }}
	h.SetTerminal(term) // the program never turned bracketed paste on
	if err := h.Type("a.go:3 \"why?\"\n"); err != nil {
		t.Fatal(err)
	}
	if len(clip) != 1 || !h.Waiting() {
		t.Fatalf("clipboard %q, waiting %v: want the batch on the clipboard, waiting", clip, h.Waiting())
	}
	h.UserInput([]byte("ls\r")) // an unrelated command, nothing pasted
	if !h.Waiting() {
		t.Fatalf("an unrelated enter counted as the clipboard batch taken: the next batch will overwrite it on the clipboard")
	}
}

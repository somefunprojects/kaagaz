package host

import (
	"testing"
	"time"
)

// AtPrompt without bracketed paste: only once the shell in front wrote and
// went quiet; never while a job of its own is in front.
func TestAtPromptWithoutPasteMode(t *testing.T) {
	tty := &Terminal{}
	shell := true
	tty.SetForeground(func() (int, bool, bool) { return 7, shell, true })
	if tty.AtPrompt() {
		t.Fatal("at a prompt before the shell wrote anything")
	}
	tty.Output([]byte("$ "))
	if tty.AtPrompt() {
		t.Fatal("at a prompt while the shell may still be writing")
	}
	time.Sleep(PromptQuiet + 50*time.Millisecond)
	if !tty.AtPrompt() {
		t.Fatal("a quiet shell in front, after its prompt, not seen at its prompt")
	}
	shell = false
	if tty.AtPrompt() {
		t.Fatal("a job in front taken for the shell's prompt")
	}
	tty.Output([]byte("\x1b[?2004h"))
	if !tty.AtPrompt() {
		t.Fatal("bracketed paste on, not at a prompt")
	}
}

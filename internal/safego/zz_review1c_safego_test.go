package safego_test

import (
	"bytes"
	"log"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// Class: escaping (R14) on the log path. A recovered panic is logged to the
// terminal; its value often carries untrusted text (an agent's key, a file
// name). The report must not hand the terminal raw control or
// direction-changing characters: here an OSC that retitles the terminal and
// a right-to-left override.
func TestZZReview1cPanicLogDoesNotPassRawControlsToTheTerminal(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := log.Writer()
	log.SetOutput(writerFunc(func(p []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return buf.Write(p) }))
	defer log.SetOutput(prev)
	safego.Run("agent event", nil, func() { panic("unknown key \x1b]0;owned\x07 from agent ‮exe.txt") })
	mu.Lock()
	out := buf.String()
	mu.Unlock()
	if !strings.Contains(out, "unknown key") {
		t.Fatalf("the panic was not logged: %q", out)
	}
	for _, bad := range []string{"\x1b", "\x07", "‮"} {
		if strings.Contains(out, bad) {
			t.Errorf("the log line holds %+q raw: %+q", bad, out)
		}
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

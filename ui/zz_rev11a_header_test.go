package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// rev11a (note 14 step 3): the side column (LayoutFile, the embed's
// default) shows one pane at a time. With the review asked for (cmd-2) the
// file pane, and with it its header, is gone; the agent's state was on the
// key strip's right before step 3 and is now only in the file pane's
// header, so in the side column with the review up nothing shows what the
// agent is doing.
func TestZZRev11aSideColumnReviewShowsTheAgent(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "aaa\n"}, "a.go", func(c *Config) { c.Layout = LayoutFile })
	s.size = port.Point{X: 360, Y: 700}
	s.settle()
	agent, _ := w.AgentLine()
	if agent == "" {
		t.Fatal("no agent line to look for")
	}
	s.c.keep = true
	s.frame()
	if !painted(s.c.texts, agent) {
		t.Fatalf("file pane: agent line %q not painted in %q", agent, s.c.texts)
	}
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'R', Mods: port.ModCmd | port.ModAlt})
	s.frame()
	if !visible(w.reviewRect()) || visible(w.fileRect()) {
		t.Fatalf("cmd-2 did not show the review alone: file %v review %v", w.fileRect(), w.reviewRect())
	}
	if !painted(s.c.texts, agent) {
		t.Errorf("review up in the side column: the agent's state %q is painted nowhere; painted %q", agent, s.c.texts)
	}
}

// painted reports whether want, or a shorter form of it that keeps its
// first word, was painted.
func painted(texts []string, want string) bool {
	first, _, _ := strings.Cut(want, " ")
	for _, t := range texts {
		if strings.Contains(t, want) || strings.HasPrefix(t, first) {
			return true
		}
	}
	return false
}

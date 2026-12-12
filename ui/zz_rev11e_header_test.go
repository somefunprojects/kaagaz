package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// rev11e (fix11a): the agent's state is meant to be in every layout
// (frame.go paintHint: "the agent's state is in every layout"). The key
// line carries it only when the file header is gone (fileTitle 0 wide).
// A file pane dragged narrow (the divider allows down to minPane) keeps a
// header too narrow for the name and a "+N", and fix11a's room check then
// drops every counter, the "+N" too (view/header.go placeCounters): the
// agent's state is painted nowhere, not even as a "+1" to look for. The
// same width hides a disk conflict's counter (the key line drops "save":
// "cmd-S is keep yours above", above where nothing says so).
func TestZZRev11eNarrowFilePaneShowsTheAgent(t *testing.T) {
	w, _, s := newMemWorkspace(t, map[string]string{"main_window.go": "aaa\n"}, "main_window.go", nil)
	s.size = port.Point{X: 900, Y: 700}
	w.split = 0.12 // the divider dragged left: the file pane ~108 px
	s.settle()
	agent, _ := w.AgentLine()
	if agent == "" {
		t.Fatal("no agent line to look for")
	}
	s.c.keep = true
	s.frame()
	if !visible(w.fileRect()) || w.fileTitleRect().Dx() <= 0 {
		t.Fatalf("file pane not shown with its header: %v %v", w.fileRect(), w.fileTitleRect())
	}
	if !painted(s.c.texts, agent) && !painted(s.c.texts, "+1") && !painted(s.c.texts, "+2") {
		t.Errorf("file pane %v px wide: the agent's state %q is painted nowhere, no \"+N\" either; painted %q", w.fileTitleRect().Dx(), agent, s.c.texts)
	}
}

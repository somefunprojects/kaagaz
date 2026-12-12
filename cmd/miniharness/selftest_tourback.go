package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/synth"
	"github.com/somefunprojects/kaagaz/embed"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// tourBack is the owner's steps of 2026-11-29 through the real window:
// README.md open, the terminal with the keyboard, kgz tour (the request
// kgz sends, on the terminal's socket), a click into the editor, the caret
// put on the stop with arrows, cmd-alt-shift-enter (mb.enter: the file
// whole), ctrl-minus (nav.back): the tour again, at the stop.
// MINIHARNESS_SELFTEST_ONLY=tourback runs it alone.
func (s *selfTest) tourBack() {
	ed := s.pane.Editor()
	var arch strings.Builder
	arch.WriteString("# Architecture\n\n")
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&arch, "arch line %d\n\n", i)
	}
	for p, text := range map[string]string{
		"README.md":                    "# Readme\n\nhello\n",
		"notes/design/ARCHITECTURE.md": arch.String(),
	} {
		f := filepath.Join(s.root, p)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil || os.WriteFile(f, []byte(text), 0o644) != nil {
			s.check("tourback files", false, "%v", err)
			return
		}
	}
	if err := ed.Open("README.md", embed.Lines{}); err != nil {
		s.check("tourback open", false, "%v", err)
		return
	}
	ok := waitFor(5*time.Second, func() bool { return ed.State().Path == "README.md" })
	s.check("tourback README open", ok, "path %q", ed.State().Path)
	s.clickOn(s.term)
	waitFor(2*time.Second, func() bool { v, _ := s.focus(); return !v })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rw, err := sock.Dial(ctx, s.ctl.Socket)
	if err != nil {
		s.check("tourback dial", false, "%v", err)
		return
	}
	c, err := wire.NewClient(ctx, rw, wire.Options{Peer: "kgz tour", Workspace: wire.Workspace{ID: s.ctl.Workspace}})
	if err != nil {
		rw.Close()
		s.check("tourback hello", false, "%v", err)
		return
	}
	defer c.Close()
	info, err := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowTour, Title: "T", From: wire.Origin{Program: "kgz"}, Tour: []wire.TourPart{
		{Lines: []string{"Words."}},
		{Text: "There.", Stop: &wire.Ref{Path: "notes/design/ARCHITECTURE.md", Lines: &wire.LineRange{From: 20, To: 24}}},
	}})
	s.check("tourback shown", err == nil, "background %v err %v; note %q pane %q", info.Background, err, ed.State().Note, ed.State().Pane)
	if err != nil {
		return
	}
	time.Sleep(300 * time.Millisecond)
	s.clickOn(s.pane)
	ok = waitFor(2*time.Second, func() bool { v, _ := s.focus(); return v })
	st := ed.State()
	fmt.Printf("NOTE tourback after click: focused %v pane %q path %q note %q\n", ok, st.Pane, st.Path, st.Note)
	const arch0 = "notes/design/ARCHITECTURE.md"
	entered := false
	for i := 0; i < 20 && !entered; i++ {
		s.key("\r", codeReturn, synth.Command|synth.Option|synth.Shift)
		entered = waitFor(400*time.Millisecond, func() bool { return ed.State().Path == arch0 })
		if !entered {
			s.key(string(rune(0xF701)), codeDown, arrowMods)
			time.Sleep(50 * time.Millisecond)
		}
	}
	st = ed.State()
	s.check("tourback mb.enter", entered, "pane %q path %q note %q", st.Pane, st.Path, st.Note)
	if !entered {
		return
	}
	time.Sleep(300 * time.Millisecond)
	s.key("-", 27, synth.Control)
	time.Sleep(500 * time.Millisecond)
	st = ed.State()
	s.check("tourback nav.back", st.Pane == "results" && !strings.Contains(st.Note, "no earlier"), "pane %q path %q note %q", st.Pane, st.Path, st.Note)
	// a second press: the place left when the tour was shown (what two
	// presses, or a key delivered twice, would land on)
	s.key("-", 27, synth.Control)
	time.Sleep(500 * time.Millisecond)
	st = ed.State()
	fmt.Printf("NOTE tourback second back: pane %q path %q note %q\n", st.Pane, st.Path, st.Note)
}

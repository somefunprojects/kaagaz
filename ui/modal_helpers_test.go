package ui

// The close modal's answers as tests drive them (R95; the R85b prompt's
// helpers of the same names, kept for the tests that close through it).

// typePrompt types text as the keyboard does, into whatever has the keys
// (nothing, while the modal is up), and lets a frame take it.
func (s *surface) typePrompt(text string) {
	s.t.Helper()
	s.typeText(text)
	s.settle()
}

// savePrompt is the modal's Save all (cmd-S); discardPrompt a click on its
// Discard all.
func (s *surface) savePrompt() {
	s.t.Helper()
	s.key("cmd-S")
	s.settle()
}

func (s *surface) discardPrompt() {
	s.t.Helper()
	s.frame()
	p, ok := s.w.ModalButton(1)
	if !ok {
		s.t.Fatalf("no Discard all to click: modal %q", s.w.ModalText())
	}
	s.click(p, 1)
	s.settle()
}

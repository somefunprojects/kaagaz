package ui

// From a person's open (quick open's enter, a crumb's file) until it ends
// (shown, a tab only, failed, cancelled: its request leaves the pending
// ones), or another file takes the screen meanwhile (a host's open shown,
// a tab clicked: shown, otherShown), what would be typed into the file
// left is not: it is dropped,
// with one line. Its request is the only state, so the drop ends with the
// open, however that ends; nothing is held or played later.
type opening struct {
	p    *place
	name string
}

// dropping reports whether input bound for the file left is dropped now
// (the keys are the file pane's and a person's open is still pending),
// saying so unless verb ("typed", "pasted") is "".
func (w *Workspace) dropping(verb string) bool {
	o := w.dropFor
	if o == nil || w.target() != paneLeft {
		return false
	}
	pending := !w.ended(o.p)
	if !pending {
		w.dropFor = nil
	} else if verb != "" {
		w.say("not %s: %s is still opening%s", verb, o.name, escHint)
	}
	return pending
}

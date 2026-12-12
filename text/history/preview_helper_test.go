package history

// previewGroup reports what UndoGroup(id) would do now, without doing it:
// the computation PreviewTop does for the top of a stack, for any group.
func previewGroup(h *History, id GroupID) (Preview, error) {
	h.mu.Lock()
	g, err := h.undoable(id)
	h.mu.Unlock()
	if err != nil {
		return Preview{}, err
	}
	w := h.inverse(g)
	return Preview{Base: w.rev, Changes: w.inv, Conflicts: report(w.entries, w.pend, w.snap)}, nil
}

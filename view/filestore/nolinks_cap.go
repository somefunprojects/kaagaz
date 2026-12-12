package filestore

// NoLinkReader is a Store's capability: Read under NoLinks resolves the
// name by path with no link followed anywhere (Local.resolveNoLinks). A
// store without it would ignore NoLinks, so the editor never reopens a
// folder or answers over a file through one (R109 amendment).
type NoLinkReader interface {
	ReadsWithoutLinks() bool
}

// ReadsWithoutLinks reports whether s promises NoLinks.
func ReadsWithoutLinks(s Store) bool {
	c, ok := s.(NoLinkReader)
	return ok && c.ReadsWithoutLinks()
}

// ReadsWithoutLinks: Local honours NoLinks.
func (Local) ReadsWithoutLinks() bool { return true }

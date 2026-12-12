//go:build !darwin && !linux

package embed

// stateKey is StateDir's path here: no folder identity to key by.
func stateKey(dir string) string { return dir }

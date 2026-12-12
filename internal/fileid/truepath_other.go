//go:build !darwin

package fileid

func (w *walker) truePath(string) (string, bool, error) { return "", false, nil }

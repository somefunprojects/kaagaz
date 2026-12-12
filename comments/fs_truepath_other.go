//go:build !darwin

package comments

func truePath(string) (string, bool) { return "", false }

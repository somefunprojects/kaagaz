package goplsclient

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// PathToURI converts an absolute filesystem path into a canonical file:// URI.
func PathToURI(absPath string) (string, error) {
	if !filepath.IsAbs(absPath) {
		return "", fmt.Errorf("goplsclient: path %q is not absolute", absPath)
	}
	clean := filepath.Clean(absPath)
	slash := filepath.ToSlash(clean)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return (&url.URL{Scheme: "file", Path: slash}).String(), nil
}

// URIToPath converts a file:// URI into a cleaned absolute filesystem path.
func URIToPath(rawURI string) (string, error) {
	u, err := url.Parse(rawURI)
	if err != nil {
		return "", fmt.Errorf("goplsclient: invalid URI %q: %w", rawURI, err)
	}
	if u.Scheme != "file" {
		return "", fmt.Errorf("goplsclient: URI %q has unsupported scheme %q", rawURI, u.Scheme)
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", fmt.Errorf("goplsclient: URI %q has unsupported host %q", rawURI, u.Host)
	}
	p := u.Path
	if p == "" {
		return "", fmt.Errorf("goplsclient: URI %q has empty path", rawURI)
	}
	if len(p) >= 3 && p[0] == '/' && ((p[1] >= 'A' && p[1] <= 'Z') || (p[1] >= 'a' && p[1] <= 'z')) && p[2] == ':' {
		p = p[1:]
	}
	local := filepath.FromSlash(p)
	if !filepath.IsAbs(local) {
		return "", fmt.Errorf("goplsclient: URI %q resolved to non-absolute path %q", rawURI, local)
	}
	return filepath.Clean(local), nil
}

func normalizeFolders(paths []string) ([]lspWorkspaceFolder, []string, error) {
	out := make([]lspWorkspaceFolder, 0, len(paths))
	cleanDirs := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		clean, uri, err := cleanPathAndURI(p)
		if err != nil {
			return nil, nil, err
		}
		if _, dup := seen[uri]; dup {
			continue
		}
		seen[uri] = struct{}{}
		name := filepath.Base(clean)
		if name == "" {
			name = clean
		}
		out = append(out, lspWorkspaceFolder{URI: uri, Name: name})
		cleanDirs = append(cleanDirs, clean)
	}
	return out, cleanDirs, nil
}

func cleanPathAndURI(path string) (string, string, error) {
	if !filepath.IsAbs(path) {
		return "", "", fmt.Errorf("goplsclient: path %q is not absolute", path)
	}
	clean := filepath.Clean(path)
	uri, err := PathToURI(clean)
	if err != nil {
		return "", "", err
	}
	return clean, uri, nil
}

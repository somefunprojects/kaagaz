package embed

import "runtime/debug"

// Version is the kaagaz commit this binary embeds: kaagaz's vcs.revision
// (with "+dirty" when modified) when kaagaz is the main module, else its
// module version as a dependency (a pseudo-version names the commit).
// "unknown" under any replace or go.work, or with no build info: never a guess.
func Version() string {
	bi, _ := debug.ReadBuildInfo()
	return version(bi)
}

const modulePath = "github.com/somefunprojects/kaagaz"

func version(bi *debug.BuildInfo) string {
	if bi == nil {
		return "unknown"
	}
	if bi.Main.Path == modulePath {
		var rev, modified string
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				modified = s.Value
			}
		}
		switch {
		case rev != "" && modified == "false":
			return rev
		case rev != "" && modified == "true":
			return rev + "+dirty"
		}
		return "unknown" // no revision, or not known clean or dirty
	}
	for _, m := range bi.Deps {
		if m.Path == modulePath && m.Replace == nil && m.Version != "" && m.Version != "(devel)" { // replaced or a go.work module: no version names it
			return m.Version
		}
	}
	return "unknown"
}

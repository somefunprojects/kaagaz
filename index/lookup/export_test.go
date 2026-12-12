package lookup

// Test hooks for the external test package (fakels imports lookup).

func SetGoEnv(s Service, goroot, gomodcache string) {
	s.(*service).env = goEnv{goroot: goroot, gomodcache: gomodcache}
}

func External(s Service, p string) bool { _, ok := s.(*service).external(p); return ok }

var RealRoot = realRoot

// Where is where p is from under these roots (goEnv.where).
func Where(goroot, modcache, version, p string) string {
	return goEnv{goroot: goroot, gomodcache: modcache, version: version}.where(p)
}

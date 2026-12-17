# kaagaz_path: one PATH for scripts/check and scripts/fulltier whoever calls them (front, 2026-12-17: Go's test cache
# keys on PATH, and an agent's or an ssh caller each had its own). The rm guard first: the caller's
# ~/.claude/rm-guard/<hash> entry, else that folder's only subfolder holding an rm (two or more: none, never a guess).
kaagaz_path() {
	local d g="" n=0 IFS=:
	for d in $PATH; do case $d in */.claude/rm-guard/?*) while [ "${d%/}" != "$d" ]; do d=${d%/}; done; [ ! -x "$d/rm" ] || { g=$d && break; } ;; esac; done # any home's spelling, slashes off, a live rm
	[ -n "$g" ] || { for d in "${HOME%/}"/.claude/rm-guard/*/; do [ -x "${d}rm" ] && g=${d%/} n=$((n + 1)); done; [ "$n" = 1 ] || g=""; }
	echo "${g:+$g:}${GOROOT:-/usr/local/go}/bin:${HOME%/}/go/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
}

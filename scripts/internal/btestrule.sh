# What scripts/btest accepts, in one place: scripts/btest runs by it and scripts/bprobe refuses
# what it accepts (front, 2026-12-09: a narrow single-package count-1 run goes through btest,
# never bprobe; bprobe is only for what btest refuses).
btest_pkg_ok() { case "$1" in *...* | -*) return 1 ;; esac; }
# A RUN starting with '/' has no top-level part: it is broad (go test -list "" would run the tests).
btest_run_ok() { case "$1" in '' | . | '.*' | Test | '^Test' | '^Test.*' | '^.*' | '^.$' | -* | /*) return 1 ;; esac; }
btest_max() { echo "${BTEST_MAX:-20}"; }
# btest_count PKG RUN: sets btest_n to the top-level tests go test -list finds (it matches top-level
# names only, so RUN is cut at its first '/'). Fails when go test -list fails, as for a package that
# won't build. The list runs in the background so a caller's INT/TERM/HUP trap can call
# btest_list_stop, which kills it by its PID.
btest_list_pid="" btest_list_out="" btest_n=0
btest_count() {
	local rc=0
	btest_list_out=$(mktemp "${TMPDIR:-/tmp}/btest-list.XXXXXX") || return 1
	go test -list "${2%%/*}" "$1" >"$btest_list_out" 2>/dev/null </dev/null &
	btest_list_pid=$!
	wait "$btest_list_pid" || rc=$?
	btest_list_pid=""
	[ "$rc" = 0 ] && btest_n=$(grep -c '^Test' "$btest_list_out") || btest_n=0
	btest_u=$(grep '^Test' "$btest_list_out" | sort -u | wc -l) # distinct names (x and x_test may both list one)
	rm -f "$btest_list_out"
	return "$rc"
}
btest_list_stop() {
	[ -z "$btest_list_pid" ] || kill "$btest_list_pid" 2>/dev/null || :
	[ -z "$btest_list_out" ] || rm -f "$btest_list_out"
}
# btest_noflags [flags...]: only -short, -count=1 or -count 1, which btest runs with anyway.
btest_noflags() {
	while [ $# -gt 0 ]; do
		case "$1" in
		-short | -count=1) shift ;;
		-count) [ "${2:-}" = 1 ] || return 1; shift 2 ;;
		*) return 1 ;;
		esac
	done
}
# btest_accepts PKG RUN [flags...]: btest would take this run; a -list that fails is not accepted.
btest_accepts() {
	local pkg=$1 run=$2
	shift 2
	btest_noflags "$@" && btest_pkg_ok "$pkg" && btest_run_ok "$run" || return 1
	btest_count "$pkg" "$run" || return 1
	[ "$btest_n" -le "$(btest_max)" ]
}

# scripts/internal/absent.sh: the scripts a public tree leaves out, and the loud skip of what needs
# one of them when it is absent. Sourced (bash) by scripts/scans, scripts/land and the self-tests
# that use one.
#
# Kept out of the public tree (owner's decision 1 on the public-prep page, 2026-12-09): how this
# team of agents lands and counts its work. Only these may be "absent", only when the file is not
# there at all, and only where editor does not have it either (the local editor branch, else
# origin's; the public tree has neither): a listed script that is present but not executable, one a
# branch of editor deleted, or any other missing file, is not absent, and whatever needs it runs
# and fails as before.
#
# Who skips what, in one place each:
#   a private script's own self-tests    absent_self "$0" NAME at their top
#   a case of a public script's test     absent_skip WHO WHAT NAME, absent_cp, absent_commit
#   reviewer tests (never edited)        listed in scripts/public-private-tests.txt, the only list;
#                                        scans skips them by name, and the export drops them
# Every skip is one line on stderr starting "absent: ", said once: scans forwards such lines from
# the tests it runs, so none is lost in a step's captured output. Never a silent pass.
ABSENT_PRIVATE="nextrows scorecard tidy landrate fulltier linux-sweep tprobe"
ABSENT_ROOT=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
ABSENT_LIST=scripts/public-private-tests.txt

# absent_editor: the ref editor is known by here, refs/heads/editor or else refs/remotes/origin/editor
# (printed); false when there is neither (the public tree).
absent_editor() {
	local r
	for r in refs/heads/editor refs/remotes/origin/editor; do
		if git -C "$ABSENT_ROOT" rev-parse -q --verify "$r^{commit}" >/dev/null 2>&1; then
			echo "$r"
			return 0
		fi
	done
	return 1
}

# absent_kept PATH: PATH (from the tree's top) is not in this tree, and editor has none either.
absent_kept() {
	local r
	[ ! -e "$ABSENT_ROOT/$1" ] && [ ! -L "$ABSENT_ROOT/$1" ] || return 1
	r=$(absent_editor) || return 0
	! git -C "$ABSENT_ROOT" cat-file -e "$r:$1" 2>/dev/null
}

# absent NAME: true when NAME is one of ABSENT_PRIVATE and scripts/NAME is kept out (absent_kept).
absent() {
	case $1 in '' | *[[:space:]/]*) return 1 ;; esac
	case " $ABSENT_PRIVATE " in *" $1 "*) ;; *) return 1 ;; esac
	absent_kept "scripts/$1"
}

# absent_say WHO NAME WHAT: the line a skip prints, to stderr.
absent_say() {
	echo "absent: $1: scripts/$2 is kept out of this tree: skipping $3" >&2
}

# absent_skip WHO WHAT NAME...: true (and says so) when one of the NAMEs is absent; WHO names the
# test, WHAT the case skipped.
absent_skip() {
	local who=$1 what=$2 n
	shift 2
	for n in "$@"; do
		if absent "$n"; then absent_say "$who" "$n" "$what"; return 0; fi
	done
	return 1
}

# absent_self TEST NAME...: the top of a private script's own self-test ($0 passed): when one of
# the NAMEs (its subject) is absent, say so and exit 0 before any case runs; otherwise return.
absent_self() {
	local who=${1##*/}
	shift
	absent_skip "$who" "all its cases" "$@" || return 0
	exit 0
}

# absent_commit WHO SHA WHAT: true (and says so) when commit SHA is not in this tree's repository
# and the repository cannot be expected to have it: no editor here (a public tree is one commit,
# without the history some cases compare with), or a shallow clone; WHAT is skipped. Where editor
# is here and the clone is whole, a missing commit is said and false: the case runs and fails.
absent_commit() {
	local why
	git -C "$ABSENT_ROOT" cat-file -e "$2^{commit}" 2>/dev/null && return 1
	if [ "$(git -C "$ABSENT_ROOT" rev-parse --is-shallow-repository 2>/dev/null)" = true ]; then
		why="a shallow clone"
	elif ! absent_editor >/dev/null; then
		why="no editor here, no history"
	else
		echo "$1: commit $2 is not in this repository, though editor is here and the clone is whole: running $3" >&2
		return 1
	fi
	echo "absent: $1: commit $2 is not in this repository ($why): skipping $3" >&2
}

# absent_cp WHO DEST SCRIPT...: copy scripts/SCRIPT from this tree into DEST for each SCRIPT; an
# absent one is left out, said each time (a test's throwaway repos run scripts/land, which runs
# nextrows only when it is there; scans shows each such line once). Anything else missing fails
# the copy.
absent_cp() {
	local who=$1 dest=$2 n
	shift 2
	for n in "$@"; do
		if absent "$n"; then
			echo "absent: $who: scripts/$n is kept out of this tree: its throwaway repos run without it" >&2
			continue
		fi
		cp "$ABSENT_ROOT/scripts/$n" "$dest/" || return 1
	done
}

# absent_listed: the paths scripts/public-private-tests.txt names, one per line (exact paths; comment
# and blank lines, and a line naming the list itself, left out); nothing when the list is not here.
absent_listed() {
	[ -f "$ABSENT_ROOT/$ABSENT_LIST" ] || return 0
	grep -v '^[[:space:]]*#' "$ABSENT_ROOT/$ABSENT_LIST" | grep -v '^[[:space:]]*$' | grep -vxF "$ABSENT_LIST" || :
}

# absent_uses FILE: the private scripts FILE may run, one per line. Conservative (an over-match
# only puts a test on the list): a line that is not a comment and names one as a word of its own,
# whether a path's last part, quoted, in a list or a brace (scripts/nextrows, "$S/nextrows",
# for s in land nextrows, {land,nextrows}); tidy, a common word, only as /tidy. A copy of the
# whole scripts directory brings them all, and counts as soon as the file names one.
absent_uses() {
	local n re
	for n in $ABSENT_PRIVATE; do
		case $n in
		tidy) re='/tidy([^-_.a-zA-Z0-9]|$)' ;;
		*) re="(^|[^-_.a-zA-Z0-9\$])$n([^-_.a-zA-Z0-9]|\$)" ;;
		esac
		grep -v '^[[:space:]]*#' "$1" 2>/dev/null | grep -qE "$re" && echo "$n"
	done
	return 0
}

# absent_for TEST: for a test on the list that is here, the first private script it runs that is
# absent (printed); false for any other test.
absent_for() {
	local f="scripts/${1##*/}" n
	absent_listed | grep -qxF "$f" || return 1
	[ -f "$ABSENT_ROOT/$f" ] || return 1
	for n in $(absent_uses "$ABSENT_ROOT/$f"); do
		if absent "$n"; then echo "$n"; return 0; fi
	done
	return 1
}

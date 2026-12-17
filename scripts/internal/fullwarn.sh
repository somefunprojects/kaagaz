# Sourced by scripts/land: the warning that the full test tier has not passed lately.
#
#   fullwarn_line BRANCH_REF [NOW_EPOCH]
#
# Prints one line, or nothing when the last full PASS is recent. Never fails the caller (always
# returns 0). The record is the "results" file scripts/fulltier appends to, one line per run:
#
#     FULL PASS|FAIL <sha> <iso date> <log path> [(N known skipped: <names>; alone: ...)]
#
# A PASS with known reds skipped (scripts/fulltier-known.txt) is a PASS here; the warning names them.
# in $KAAGAZ_FULLTIER_DIR (default ~/Library/Caches/kaagaz/fulltier), outside every working tree.
# "Stale" is either: the last PASS is more than FULLWARN_MAX_DAYS (2) days old, or more than
# FULLWARN_MAX_LANDINGS (40; about a day and a half of landings at 2026-12-14's pace) landings back on BRANCH_REF (a landing is a commit whose subject
# starts "CHECK ", the count scripts/nowcheck uses). A sha that is no longer an ancestor of
# BRANCH_REF cannot be counted; the date test alone applies. Dates are read with BSD date
# (this machine is a Mac; nothing else lands here).
fullwarn_line() {
	local ref=$1 now=${2:-$(date +%s)} dir res line sha when epoch age_days back="" why="" d k
	local max_days=${FULLWARN_MAX_DAYS:-2} max_land=${FULLWARN_MAX_LANDINGS:-40}
	dir=${KAAGAZ_FULLTIER_DIR:-$HOME/Library/Caches/kaagaz/fulltier}
	res=$dir/results
	line=$(grep '^FULL PASS ' "$res" 2>/dev/null | tail -n 1)
	if [ -z "$line" ]; then
		echo "land: WARNING: the full test tier (scripts/fulltier) has never passed on this machine: ping the front once"
		return 0
	fi
	set -- $line
	sha=$3 when=$4
	epoch=$(date -j -f %Y-%m-%dT%H:%M:%S%z "$when" +%s 2>/dev/null) || epoch=
	if [ -n "$epoch" ]; then
		age=$((now - epoch)) # compared in seconds: 2 days and 1 hour is more than 2 days
		[ "$age" -gt $((max_days * 86400)) ] && why="$((age / 86400)) days $((age % 86400 / 3600)) h old (limit $max_days days)"
	fi
	if git rev-parse -q --verify "$sha^{commit}" >/dev/null 2>&1 && git merge-base --is-ancestor "$sha" "$ref" 2>/dev/null; then
		back=$(git log --format=%s "$sha..$ref" 2>/dev/null | grep -c '^CHECK ')
		[ "$back" -gt "$max_land" ] && why="${why:+$why, }$back landings back (limit $max_land)"
	fi
	[ -z "$why" ] && return 0
	d=${when%%T*}
	k=$(printf '%s' "$line" | sed -n 's/.*(\([0-9]* known skipped: [^;]*\);.*/ (\1)/p') # a PASS with known reds skipped counts; named
	echo "land: WARNING: the last full test tier PASS is $why: $d at $sha$k. Look at $dir/results; ping the front once"
	return 0
}
# dailywarn_line: one WARNING while today (from 04:00) has no green daily self-test pass (scripts/scans'
# stamp), with the last daily run's line (scripts/fulltier's daily mode; front 2026-12-16: machinery owns them).
dailywarn_line() {
	local s gd r=${KAAGAZ_FULLTIER_DIR:-$HOME/Library/Caches/kaagaz/fulltier}/daily-results
	case $(date +%H) in 0[0-3]) return 0 ;; esac
	gd=$(git rev-parse --git-common-dir 2>/dev/null) && s=$(cat "$gd/kaagaz-scans-all.stamp" 2>/dev/null); [ "$s" != "$(date +%Y-%m-%d)" ] || return 0
	echo "land: WARNING: no green daily self-test pass today (last ${s:-never}; $(tail -n 1 "$r" 2>/dev/null || echo 'no daily run yet')); machinery owns it, it blocks no land"
}
